package fix

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/workers"
)

// ship merges a tested change and deploys it, for an app with auto-update
// on. It merges only the commit the tests passed on. Anything that stops it
// leaves the pull request open and the card waiting in Needs you, saying
// why. An update takes minutes, so the app and the agent's settings are read
// again before each step that cannot be undone: what the owner turns off
// meanwhile stays off, and a deploy goes to the Fly.io app linked then. auto
// says Auto-update started the run on its own.
func (s *Service) ship(ctx context.Context, w *github.Writer, card model.Card, wsID int64, auto bool, runID int64, pr github.PullRequest, head string, passed *bool, left []string) {
	hold := func(why string) {
		s.Log.Info("auto-update held", "card", card.ID, "pr", pr.URL, "why", why)
		s.Store.NoteRun(context.WithoutCancel(ctx), runID, why)
		s.Store.MoveCardIf(context.WithoutCancel(ctx), card.ID, model.ColumnInReview, model.ColumnNeedsYou)
		s.notify(card.ID)
	}
	switch {
	case passed == nil:
		hold("Not merged: there were no tests to run, and auto-update merges only tested changes.")
		return
	case !*passed:
		hold("Not merged: the tests failed after the change.")
		return
	case len(left) > 0:
		hold("Not merged: the pull request lacks the change to " + strings.Join(left, ", ") + ", which the tests ran with. Change it by hand, or grant the GitHub App the Workflows permission.")
		return
	}
	if _, why := s.stopped(ctx, wsID, auto); why != "" {
		hold("Not merged: " + why + ".")
		return
	}
	if err := w.MarkReady(ctx, pr.NodeID); err != nil {
		hold("Not merged: " + explain(err))
		return
	}
	if _, why := s.stopped(ctx, wsID, auto); why != "" {
		hold("Not merged: " + why + ".")
		return
	}
	sha, err := w.Merge(ctx, pr.Number, head, "")
	if errors.Is(err, github.ErrNotMergeable) {
		hold("Not merged: GitHub would not merge it, because of branch protection, a required review or a conflict.")
		return
	}
	if err != nil {
		hold("Not merged: " + explain(err))
		return
	}
	s.Store.SetMerged(ctx, runID, sha, "Merged after the tests passed.")
	s.Store.MoveCardIf(ctx, card.ID, model.ColumnInReview, model.ColumnDone)
	s.Store.MoveSiblingsDone(ctx, card)
	s.Log.Info("auto-update merged", "card", card.ID, "pr", pr.URL, "sha", sha)
	s.notify(card.ID)
	ws, why := s.stopped(ctx, wsID, auto)
	if ws.FlyApp == "" || !s.canDeploy() || !s.options().DeployAfterMerge {
		return
	}
	if why != "" {
		s.Store.NoteRun(context.WithoutCancel(ctx), runID, "Merged after the tests passed. Not deployed: "+why+".")
		s.notify(card.ID)
		return
	}
	s.deploy(ctx, ws, card.ID, model.DeployKindUpdate)
}

// stopped says why an update may no longer merge or deploy, or "" when it
// may, from the app and the agent's settings as they are now. A paused agent
// holds only the updates it started on its own; a person's still run.
func (s *Service) stopped(ctx context.Context, wsID int64, auto bool) (model.Workspace, string) {
	ws, err := s.Store.Workspace(context.WithoutCancel(ctx), wsID)
	switch {
	case err != nil:
		return ws, "the app could not be read again"
	case !ws.AutoUpdate || !ws.Watching:
		return ws, "Auto-update was turned off while the update ran"
	case ws.ReportOnly:
		return ws, "the repo is no longer marked as yours"
	case auto && s.options().Paused:
		return ws, "the agent was paused while the update ran"
	}
	return ws, ""
}

func (s *Service) canDeploy() bool { return s.Deployer != nil && s.Fly != nil && s.Fly.Ready() }

// ErrCannotDeploy means a deploy was asked for that cannot run.
var ErrCannotDeploy = errors.New("cannot deploy")

// DeployNow deploys an app's default branch to its Fly.io app in the
// background.
func (s *Service) DeployNow(ws model.Workspace) error {
	switch {
	case ws.ReportOnly:
		return fmt.Errorf("%w: the repo is not yours", ErrCannotDeploy)
	case ws.FlyApp == "":
		return fmt.Errorf("%w: the app is not linked to a Fly.io app", ErrCannotDeploy)
	case !s.canDeploy():
		return fmt.Errorf("%w: add a Fly.io token in Settings first", ErrCannotDeploy)
	}
	if !s.claimDeploy(ws.ID) {
		return fmt.Errorf("%w: a deploy of this app is already running", ErrCannotDeploy)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.releaseDeploy(ws.ID)
		s.deployOwned(s.ctx, ws, 0, model.DeployKindManual)
	}()
	return nil
}

func (s *Service) claimDeploy(wsID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deploying[wsID] {
		return false
	}
	s.deploying[wsID] = true
	return true
}

func (s *Service) releaseDeploy(wsID int64) {
	s.mu.Lock()
	delete(s.deploying, wsID)
	s.mu.Unlock()
}

// deploy runs a deploy within a run that already holds the app.
func (s *Service) deploy(ctx context.Context, ws model.Workspace, cardID int64, kind model.DeployKind) {
	if !s.claimDeploy(ws.ID) {
		return
	}
	defer s.releaseDeploy(ws.ID)
	s.deployOwned(ctx, ws, cardID, kind)
}

// deployOwned checks again that the repo is the user's, then releases its
// default branch to its Fly.io app.
func (s *Service) deployOwned(ctx context.Context, ws model.Workspace, cardID int64, kind model.DeployKind) {
	d, err := s.Store.StartDeploy(ctx, ws.ID, cardID, kind, ws.FlyApp, "Checking that the repo is yours")
	if err != nil {
		s.Log.Warn("deploy not started", "app", ws.FullName(), "err", err)
		return
	}
	s.notifyApp(ws.ID)
	step := func(msg string) {
		s.Store.DeployStep(context.WithoutCancel(ctx), d.ID, msg, "")
		s.notifyApp(ws.ID)
	}
	finish := func(end store.DeployEnd) {
		s.Store.FinishDeploy(context.WithoutCancel(ctx), d.ID, end)
		s.Log.Info("deploy finished", "app", ws.FullName(), "fly", ws.FlyApp, "failed", end.Failed, "url", end.URL, "err", end.Error)
		s.notifyApp(ws.ID)
	}
	if _, err := s.GitHub.ForOwnedRepo(ctx, ws.Owner, ws.Repo, nil, s.HTTP); err != nil {
		finish(store.DeployEnd{Failed: true, Step: "Checking that the repo is yours", Error: explain(err)})
		return
	}
	step("Fetching the latest code")
	snap, err := s.Fetch.Fetch(ctx, ws.Owner, ws.Repo)
	if err != nil {
		finish(store.DeployEnd{Failed: true, Step: "Fetching the latest code", Error: explain(err)})
		return
	}
	config := ws.FlyConfig
	if config != "" {
		if _, err := os.Stat(filepath.Join(snap.Dir, filepath.FromSlash(config))); err != nil {
			config = "" // not on the default branch yet: use the app's own configuration
		}
	}
	if kind == model.DeployKindUpdate {
		// Getting here took time: an update is released only while
		// Auto-update is still on, and only to the app still linked.
		now, err := s.Store.Workspace(context.WithoutCancel(ctx), ws.ID)
		if err != nil || !now.AutoUpdate || !now.Watching || now.ReportOnly || now.FlyApp != ws.FlyApp {
			finish(store.DeployEnd{Failed: true, Step: "Deploying", SHA: snap.SHA,
				Error: "Not deployed: Auto-update was turned off, or the app was linked to another Fly.io app, while the deploy was prepared."})
			return
		}
	}
	res, err := s.Deployer.Deploy(ctx, workers.DeployRequest{ID: strconv.FormatInt(d.ID, 10), Dir: snap.Dir, App: ws.FlyApp, Config: config}, step)
	if err != nil {
		finish(store.DeployEnd{Failed: true, Step: "Deploying", Error: explain(err), SHA: snap.SHA})
		return
	}
	finish(store.DeployEnd{Step: "Live", SHA: snap.SHA, URL: res.URL})
}

func (s *Service) notifyApp(wsID int64) {
	if s.NotifyApp == nil {
		return
	}
	if ws, err := s.Store.Workspace(context.WithoutCancel(s.ctx), wsID); err == nil {
		s.NotifyApp(ws)
	}
}

// AutoUpdate starts the next update of every app with auto-update on that
// is idle: one change at a time per app, so each is tested, merged and
// deployed on top of the last. It is safe to call often.
func (s *Service) AutoUpdate(ctx context.Context) {
	opts := s.options()
	if opts.Paused {
		return // a paused agent starts nothing on its own
	}
	all, err := s.Store.AutoUpdateWorkspaces(ctx)
	if err != nil {
		s.Log.Error("auto-update: list apps", "err", err)
		return
	}
	for _, ws := range all {
		s.mu.Lock()
		deploying := s.deploying[ws.ID]
		s.mu.Unlock()
		if busy, err := s.Store.WorkspaceBusy(ctx, ws.ID); err != nil || busy || deploying {
			continue
		}
		// After a failure the app waits, an hour unless the settings say
		// otherwise: whatever broke one update is likely to break the next.
		pause := time.Duration(opts.FailurePauseHours) * time.Hour
		if failed, err := s.Store.FailedSince(ctx, ws.ID, time.Now().Add(-pause)); err != nil || pause > 0 && failed {
			continue
		}
		card, err := s.Store.NextAutoUpdate(ctx, ws.ID, opts.AutoKinds)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			s.Log.Error("auto-update: next card", "app", ws.FullName(), "err", err)
			continue
		}
		moved, ok, err := s.Store.MoveCardIf(ctx, card.ID, model.ColumnNew, model.ColumnDoIt)
		if err != nil || !ok {
			continue
		}
		s.Log.Info("auto-update started", "app", ws.FullName(), "card", card.ID, "title", card.Title)
		if s.Notify != nil {
			s.Notify(moved)
		}
		s.start(card.ID, true)
	}
}
