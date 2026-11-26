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

// shipping is what ship needs to know about a run.
type shipping struct {
	card     model.Card
	siblings []model.Card // the other changes of the upgrade, as they were when the run took them
	wsID     int64
	auto     bool // Auto-update started the run on its own
	held     bool // the run holds the app (see claimApp)
	runID    int64
	pr       github.PullRequest
	head     string   // the commit the tests ran on
	passed   *bool    // the tests after the change: nil when none ran
	left     []string // tested files the commit could not include
	gate     []string // files the change edits that decide how it is tested
}

// ship merges a tested change and deploys it, for an app with auto-update
// on. It merges only the commit the tests passed on. Anything that stops it
// leaves the pull request open and the card waiting in Needs you, saying
// why. An update takes minutes, so the app and the agent's settings are read
// again before each step that cannot be undone: what the owner turns off
// meanwhile stays off, and a deploy goes to the Fly.io app linked then.
func (s *Service) ship(ctx context.Context, w *github.Writer, sh shipping) {
	card, pr := sh.card, sh.pr
	hold := func(why string) {
		s.Log.Info("auto-update held", "card", card.ID, "pr", pr.URL, "why", why)
		s.Store.NoteRun(context.WithoutCancel(ctx), sh.runID, why)
		s.Store.MoveCardIf(context.WithoutCancel(ctx), card.ID, model.ColumnInReview, model.ColumnNeedsYou)
		s.notify(card.ID)
	}
	switch {
	case sh.passed == nil:
		hold("Not merged: there were no tests to run, and auto-update merges only tested changes.")
		return
	case !*sh.passed:
		hold("Not merged: the tests failed after the change.")
		return
	case len(sh.left) > 0:
		hold("Not merged: the pull request lacks the change to " + strings.Join(sh.left, ", ") + ", which the tests ran with. Change it by hand, or grant the GitHub App the Workflows permission.")
		return
	case !sh.held:
		hold("Not merged: another update of this app was running at the same time, so this one waits for you.")
		return
	case len(sh.gate) > 0:
		// Tests a change rewrote are no gate: such a change is merged by a
		// person. A change that leaves them alone is tested as CI tests now.
		hold("Not merged: the change edits " + strings.Join(sh.gate, ", ") + ", which decide how it is tested, so it waits for you.")
		return
	}
	if reserved := s.reserved(sh.siblings); len(reserved) > 0 {
		hold("Not merged: the upgrade also brings changes Auto-update leaves to you: " + strings.Join(reserved, "; ") + ".")
		return
	}
	if _, why := s.stopped(ctx, sh.wsID, sh.auto); why != "" {
		hold("Not merged: " + why + ".")
		return
	}
	if err := w.MarkReady(ctx, pr.NodeID); err != nil {
		hold("Not merged: " + explain(err))
		return
	}
	if _, why := s.stopped(ctx, sh.wsID, sh.auto); why != "" {
		hold("Not merged: " + why + ".")
		return
	}
	sha, err := w.Merge(ctx, pr.Number, sh.head, "")
	if errors.Is(err, github.ErrNotMergeable) {
		hold("Not merged: GitHub would not merge it, because of branch protection, a required review or a conflict.")
		return
	}
	if err != nil {
		hold("Not merged: " + explain(err))
		return
	}
	s.Store.SetMerged(ctx, sh.runID, sha, "Merged after the tests passed.")
	s.Store.MoveCardIf(ctx, card.ID, model.ColumnInReview, model.ColumnDone)
	for _, sib := range sh.siblings { // the cards this run carried, and no others
		if _, ok, _ := s.Store.MoveCardIf(ctx, sib.ID, model.ColumnInReview, model.ColumnDone); ok {
			s.notify(sib.ID)
		}
	}
	s.Log.Info("auto-update merged", "card", card.ID, "pr", pr.URL, "sha", sha)
	s.notify(card.ID)
	ws, why := s.stopped(ctx, sh.wsID, sh.auto)
	if ws.FlyApp == "" || !s.canDeploy() || !s.options().DeployAfterMerge {
		return
	}
	if why != "" {
		s.Store.NoteRun(context.WithoutCancel(ctx), sh.runID, "Merged after the tests passed. Not deployed: "+why+".")
		s.notify(card.ID)
		return
	}
	s.deploy(ctx, ws, card.ID, model.DeployKindUpdate)
}

// reserved are the titles of the cards that Auto-update may not apply on
// its own, by the rule it picks its own cards with. A run carries the other
// changes of its upgrade, and none of them is merged with no person present
// unless the rule allows it.
func (s *Service) reserved(cards []model.Card) []string {
	kinds := s.options().AutoKinds
	var out []string
	for _, c := range cards {
		if !c.AutoApplies(kinds) {
			out = append(out, c.Title)
		}
	}
	return out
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
		s.deployHeld(s.ctx, ws, 0, model.DeployKindManual)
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

// deploy runs a deploy within a run that holds the app. When another deploy
// of the app is running, this one is not dropped: it runs once that one
// ends, with the default branch as it is then.
func (s *Service) deploy(ctx context.Context, ws model.Workspace, cardID int64, kind model.DeployKind) {
	s.mu.Lock()
	if s.deploying[ws.ID] {
		s.redeploy[ws.ID] = cardID
		s.mu.Unlock()
		s.Log.Info("deploy waits for the one running", "app", ws.FullName(), "card", cardID)
		return
	}
	s.deploying[ws.ID] = true
	s.mu.Unlock()
	s.deployHeld(ctx, ws, cardID, kind)
}

// deployHeld deploys an app whose deploy the caller claimed, then again for
// each merge that landed meanwhile, and releases the claim in the same step
// as its last look for one.
func (s *Service) deployHeld(ctx context.Context, ws model.Workspace, cardID int64, kind model.DeployKind) {
	for {
		s.deployOwned(ctx, ws, cardID, kind)
		s.mu.Lock()
		next, again := s.redeploy[ws.ID]
		delete(s.redeploy, ws.ID)
		if !again || ctx.Err() != nil {
			delete(s.deploying, ws.ID)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		now, err := s.Store.Workspace(context.WithoutCancel(ctx), ws.ID)
		if err != nil || now.FlyApp == "" {
			s.releaseDeploy(ws.ID)
			return
		}
		ws, cardID, kind = now, next, model.DeployKindUpdate
	}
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
		// The app is claimed before anything about it is read, so that two
		// passes at once cannot both find it idle.
		if !s.claimApp(ws.ID) {
			continue // an update or a deploy holds it
		}
		if !s.startNext(ctx, ws, opts) {
			s.releaseApp(ws.ID)
		}
	}
}

// startNext starts the next update of an app the caller holds. It reports
// whether one started; its run then holds the app until it ends.
func (s *Service) startNext(ctx context.Context, ws model.Workspace, opts model.AgentSettings) bool {
	if busy, err := s.Store.WorkspaceBusy(ctx, ws.ID); err != nil || busy {
		return false
	}
	// After a failure the app waits, an hour unless the settings say
	// otherwise: whatever broke one update is likely to break the next.
	pause := time.Duration(opts.FailurePauseHours) * time.Hour
	if failed, err := s.Store.FailedSince(ctx, ws.ID, time.Now().Add(-pause)); err != nil || pause > 0 && failed {
		return false
	}
	card, err := s.Store.NextAutoUpdate(ctx, ws.ID, opts.AutoKinds)
	if errors.Is(err, store.ErrNotFound) {
		return false
	}
	if err != nil {
		s.Log.Error("auto-update: next card", "app", ws.FullName(), "err", err)
		return false
	}
	moved, ok, err := s.Store.MoveCardIf(ctx, card.ID, model.ColumnNew, model.ColumnDoIt)
	if err != nil || !ok {
		return false
	}
	s.Log.Info("auto-update started", "app", ws.FullName(), "card", card.ID, "title", card.Title)
	if s.Notify != nil {
		s.Notify(moved)
	}
	return s.start(card.ID, true, ws.ID)
}
