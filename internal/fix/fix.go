// Package fix turns a card into a draft pull request. A fix worker drafts
// the change with Claude Code, a test worker runs the repo's tests before
// and after it, and the main Sprite opens a draft pull request through the
// GitHub connector, on a repo the user owns and nowhere else. Nothing is
// ever merged.
package fix

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/workers"
	"github.com/njts/omnidelta/internal/workspace"
)

// Service drafts fixes for cards, one run per card at a time.
type Service struct {
	Store   *store.Store
	GitHub  *github.Client
	Apps    *github.AppHolder // Omnidelta's own GitHub App, once set up
	Fetch   workspace.Fetcher
	Fixer   *workers.Fixer
	Tester  *workers.Tester
	Objects objstore.Store
	HTTP    *http.Client // reads PyPI, and calls GitHub as the app
	Log     *slog.Logger
	Notify  func(model.Card)

	ctx     context.Context
	mu      sync.Mutex
	running map[int64]bool
	wg      sync.WaitGroup
}

// Init readies the service; runs stop when ctx ends. Runs a restart cut
// short are marked failed.
func (s *Service) Init(ctx context.Context) {
	s.ctx = ctx
	s.running = map[int64]bool{}
	if n, err := s.Store.InterruptedRuns(ctx); err == nil && n > 0 {
		s.Log.Warn("runs cut short by a restart were marked failed", "runs", n)
	}
}

// Start drafts a fix for the card in the background. It reports false when
// one is already running.
func (s *Service) Start(cardID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[cardID] {
		return false
	}
	s.running[cardID] = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.running, cardID)
			s.mu.Unlock()
		}()
		s.run(cardID)
	}()
	return true
}

// Busy reports whether any run is going.
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running) > 0
}

// Wait blocks until every run has stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) notify(cardID int64) {
	if c, err := s.Store.Card(context.WithoutCancel(s.ctx), cardID); err == nil && s.Notify != nil {
		s.Notify(c)
	}
}

func (s *Service) run(cardID int64) {
	ctx, cancel := context.WithTimeout(s.ctx, 50*time.Minute)
	defer cancel()
	card, err := s.Store.Card(ctx, cardID)
	if err != nil {
		s.Log.Error("fix: read card", "card", cardID, "err", err)
		return
	}
	ws, err := s.Store.Workspace(ctx, card.WorkspaceID)
	if err != nil {
		s.Log.Error("fix: read workspace", "card", cardID, "err", err)
		return
	}
	runID, err := s.Store.StartRun(ctx, card.ID, "Checking that the repo is yours")
	if err != nil {
		s.Log.Warn("fix: not started", "card", cardID, "err", err)
		return
	}
	s.notify(card.ID)
	start := time.Now()
	step := func(msg string) {
		s.Store.RunStep(context.WithoutCancel(ctx), runID, msg)
		s.notify(card.ID)
	}
	fail := func(what string, err error) {
		s.Log.Warn("fix failed", "card", card.ID, "step", what, "err", err)
		s.Store.FinishRun(context.WithoutCancel(ctx), runID, store.RunEnd{Failed: true, Step: what, Error: explain(err)})
		s.notify(card.ID)
	}
	defer func() {
		if p := recover(); p != nil {
			fail("Drafting the fix", fmt.Errorf("internal error: %v", p))
		}
	}()

	w, err := s.GitHub.ForOwnedRepo(ctx, ws.Owner, ws.Repo, s.Apps.Get(), s.HTTP)
	if err != nil {
		fail("Checking that the repo is yours", err)
		return
	}
	step("Fetching the latest code")
	snap, err := s.Fetch.Fetch(ctx, ws.Owner, ws.Repo)
	if err != nil {
		fail("Fetching the latest code", err)
		return
	}
	items, _ := s.Store.StackItems(ctx, ws.ID)
	target := s.target(ctx, card, items)
	prompt := Prompt(card, ws, target)

	id := strconv.FormatInt(card.ID, 10)
	patch, err := s.Fixer.Fix(ctx, id, snap.Dir, prompt, step)
	if err != nil {
		fail("Drafting the change", err)
		return
	}
	jobs := workers.PlanFromCI(snap.Dir, patch.Changed())
	var res workers.TestResult
	var testErr error
	if len(jobs) > 0 {
		res, testErr = s.Tester.Test(ctx, id, snap.Dir, patch, jobs, step)
		if testErr != nil {
			s.Log.Warn("fix: tests did not run", "card", card.ID, "err", testErr)
		}
	}
	logKey := s.keepLogs(ctx, runID, patch, res)

	step("Opening a draft pull request")
	pr, err := s.openPR(ctx, w, card, ws, snap.SHA, snap.Dir, patch, res, testErr)
	if err != nil {
		fail("Opening a draft pull request", err)
		return
	}
	if err := w.AddLabel(ctx, pr.Number); err != nil {
		s.Log.Warn("fix: label the pull request", "pr", pr.URL, "err", err)
	}
	opened := "Opened by " + w.As + "."
	if w.Note != "" {
		opened = w.Note
	}
	end := store.RunEnd{Step: opened, PRURL: pr.URL, PRNumber: pr.Number, Tests: TestSummary(res, testErr), LogKey: logKey}
	if err := s.Store.FinishRun(ctx, runID, end); err != nil {
		s.Log.Error("fix: finish run", "err", err)
	}
	if _, err := s.Store.MoveCard(ctx, card.ID, model.ColumnInReview); err != nil {
		s.Log.Error("fix: move card", "err", err)
	}
	s.Log.Info("draft pull request opened", "card", card.ID, "pr", pr.URL, "as", w.As, "tests", end.Tests, "took", time.Since(start).Round(time.Second))
	s.notify(card.ID)
}

// keepLogs stores the run's diff and every job's output under runs/<id>/.
func (s *Service) keepLogs(ctx context.Context, runID int64, patch workers.Patch, res workers.TestResult) string {
	if s.Objects == nil {
		return ""
	}
	prefix := fmt.Sprintf("runs/%d", runID)
	put := func(name, text string) {
		if err := s.Objects.Put(ctx, prefix+"/"+name, []byte(text)); err != nil {
			s.Log.Warn("fix: keep log", "name", name, "err", err)
		}
	}
	put("change.diff", patch.Diff)
	for _, j := range res.Before {
		put("before-"+safe(j.Job)+".log", j.Log)
	}
	for _, j := range res.After {
		put("after-"+safe(j.Job)+".log", j.Log)
	}
	return prefix
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			return r
		}
		return '-'
	}, s)
}

// openPR commits the patch on a new branch from the commit it was made on,
// and opens a draft pull request for it.
func (s *Service) openPR(ctx context.Context, w *github.Writer, card model.Card, ws model.Workspace, base, dir string,
	patch workers.Patch, res workers.TestResult, testErr error) (github.PullRequest, error) {
	tree, err := w.CommitTree(ctx, base)
	if err != nil {
		return github.PullRequest{}, err
	}
	var entries []github.TreeEntry
	names := make([]string, 0, len(patch.Files))
	for name := range patch.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sha, err := w.CreateBlob(ctx, patch.Files[name])
		if err != nil {
			return github.PullRequest{}, err
		}
		mode := "100644"
		if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil && fi.Mode()&0o111 != 0 {
			mode = "100755"
		}
		entries = append(entries, github.TreeEntry{Path: name, Mode: mode, Type: "blob", SHA: &sha})
	}
	for _, name := range patch.Deleted {
		entries = append(entries, github.TreeEntry{Path: name, Mode: "100644", Type: "blob"})
	}
	newTree, err := w.CreateTree(ctx, tree, entries)
	if err != nil {
		return github.PullRequest{}, err
	}
	title, notes := TitleAndNotes(patch.Notes, card.Title)
	commit, err := w.CreateCommit(ctx, title+"\n\n"+notes, newTree, base)
	if err != nil {
		return github.PullRequest{}, err
	}
	branch := fmt.Sprintf("omnidelta/card-%d-%s", card.ID, commit[:7])
	if err := w.CreateBranch(ctx, branch, commit); err != nil {
		return github.PullRequest{}, err
	}
	return w.CreateDraftPR(ctx, title, branch, Body(card, ws, base, notes, patch, res, testErr))
}

// explain turns a run's error into a sentence for the card.
func explain(err error) string {
	switch {
	case errors.Is(err, github.ErrNotOwner):
		return "Omnidelta opens pull requests only on repos you own, so this repo is in report-only mode."
	case errors.Is(err, workers.ErrNoChange):
		return "Claude found nothing to change in the code for this card."
	case errors.Is(err, context.DeadlineExceeded):
		return "The run took too long and was stopped."
	}
	msg := err.Error()
	if i := strings.Index(msg, "?"); i >= 0 {
		msg = msg[:i]
	}
	return msg
}
