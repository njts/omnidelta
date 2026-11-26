// Package fix turns a card into a draft pull request. A fix worker drafts
// the change with Claude Code, a test worker runs the repo's tests before
// and after it, and the main Sprite opens a draft pull request through the
// GitHub connector, on a repo the user owns and nowhere else. Only an app
// with Auto-update on has its tested changes merged and deployed (see ship).
package fix

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/fly"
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

	// Deploying to Fly.io: nil Deployer or a Fly client without a token
	// means nothing is deployed. NotifyApp hears of deploys.
	Deployer  *workers.Deployer
	Fly       *fly.Client
	NotifyApp func(model.Workspace)

	// Options are the agent's settings as they are now; the defaults when nil.
	Options func() model.AgentSettings

	ctx       context.Context
	mu        sync.Mutex
	running   map[int64]bool
	updating  map[int64]bool  // by workspace: held from a card's claim until its run, merge and deploy end
	deploying map[int64]bool  // by workspace
	redeploy  map[int64]int64 // by workspace: the card of a merge that waits for the deploy running
	wg        sync.WaitGroup
}

// options are the agent's settings now.
func (s *Service) options() model.AgentSettings {
	if s.Options == nil {
		return model.DefaultAgentSettings()
	}
	return s.Options()
}

// Init readies the service; runs stop when ctx ends. Runs a restart cut
// short are marked failed.
func (s *Service) Init(ctx context.Context) {
	s.ctx = ctx
	s.running = map[int64]bool{}
	s.updating = map[int64]bool{}
	s.deploying = map[int64]bool{}
	s.redeploy = map[int64]int64{}
	if n, err := s.Store.InterruptedRuns(ctx); err == nil && n > 0 {
		s.Log.Warn("runs cut short by a restart were marked failed", "runs", n)
	}
	if n, err := s.Store.InterruptedDeploys(ctx); err == nil && n > 0 {
		s.Log.Warn("deploys cut short by a restart were marked failed", "deploys", n)
	}
}

// Start drafts a fix a person asked for, in the background. It reports
// false when one is already running. While another update holds the card's
// app, the fix is still drafted and tested, and its pull request waits for
// the person to merge it.
func (s *Service) Start(cardID int64) bool {
	var app int64
	if c, err := s.Store.Card(s.ctx, cardID); err == nil && s.claimApp(c.WorkspaceID) {
		app = c.WorkspaceID
	}
	if !s.start(cardID, false, app) {
		s.releaseApp(app)
		return false
	}
	return true
}

// claimApp holds an app for one update, from the claim of its card until
// its run, merge and deploy have ended, so that each update is tested,
// merged and deployed on top of the last. It reports false when an update or
// a deploy holds the app already.
func (s *Service) claimApp(wsID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updating[wsID] || s.deploying[wsID] {
		return false
	}
	s.updating[wsID] = true
	return true
}

func (s *Service) releaseApp(wsID int64) {
	if wsID == 0 {
		return
	}
	s.mu.Lock()
	delete(s.updating, wsID)
	s.mu.Unlock()
}

// start drafts a fix in the background. auto says Auto-update started it on
// its own, so pausing the agent holds its merge and deploy. app is the app
// the run holds (see claimApp), or 0; the run releases it when it ends.
func (s *Service) start(cardID int64, auto bool, app int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[cardID] {
		return false
	}
	s.running[cardID] = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(cardID, auto, app != 0)
		s.mu.Lock()
		delete(s.running, cardID)
		if app != 0 {
			delete(s.updating, app)
		}
		s.mu.Unlock()
		// An app that updates itself goes on to its next update.
		if s.ctx.Err() == nil {
			s.AutoUpdate(s.ctx)
		}
	}()
	return true
}

// Busy reports whether any run or deploy is going.
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running) > 0 || len(s.deploying) > 0
}

// Wait blocks until every run has stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) notify(cardID int64) {
	if c, err := s.Store.Card(context.WithoutCancel(s.ctx), cardID); err == nil && s.Notify != nil {
		s.Notify(c)
	}
}

func (s *Service) run(cardID int64, auto, held bool) {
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
	// One upgrade, one pull request: the other changes the same upgrade
	// brings are handled in the same run, and move along with this card.
	siblings := s.siblings(ctx, card)
	if err := s.publishable(ctx, w, ws, append([]model.Card{card}, siblings...)); err != nil {
		fail("Checking where the change was read", err)
		return
	}
	prompt := Prompt(card, ws, target, siblings...)

	id := strconv.FormatInt(card.ID, 10)
	patch, err := s.Fixer.Fix(ctx, id, snap.Dir, prompt, step)
	if err != nil {
		fail("Drafting the change", err)
		return
	}
	before, after := workers.Plan(snap.Dir, patch)
	var res workers.TestResult
	var testErr error
	var passed *bool
	if len(after) > 0 {
		res, testErr = s.Tester.Test(ctx, id, snap.Dir, patch, before, after, step)
		if testErr != nil {
			s.Log.Warn("fix: tests did not run", "card", card.ID, "err", testErr)
		} else {
			ok := res.Passed()
			passed = &ok
		}
	}
	logKey := s.keepLogs(ctx, runID, patch, res)

	step("Opening a draft pull request")
	pr, head, left, err := s.openPR(ctx, w, card, ws, snap.SHA, snap.Dir, patch, res, testErr, siblings)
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
	end := store.RunEnd{Step: opened, PRURL: pr.URL, PRNumber: pr.Number, PRNodeID: pr.NodeID, HeadSHA: head,
		Tests: TestSummary(res, testErr), TestsPassed: passed, LogKey: logKey}
	if err := s.Store.FinishRun(ctx, runID, end); err != nil {
		s.Log.Error("fix: finish run", "err", err)
	}
	if _, err := s.Store.MoveCard(ctx, card.ID, model.ColumnInReview); err != nil {
		s.Log.Error("fix: move card", "err", err)
	}
	for _, sib := range siblings {
		if _, ok, _ := s.Store.MoveCardIf(ctx, sib.ID, sib.Column, model.ColumnInReview); ok {
			s.notify(sib.ID)
		}
	}
	s.Log.Info("draft pull request opened", "card", card.ID, "pr", pr.URL, "as", w.As, "tests", end.Tests, "took", time.Since(start).Round(time.Second))
	s.notify(card.ID)
	// A run that began without Auto-update never ships. One that began with
	// it ships only if Auto-update is still on at each step (see ship).
	if ws.AutoUpdate && ws.Watching && !ws.ReportOnly {
		s.ship(ctx, w, shipping{card: card, siblings: siblings, wsID: ws.ID, auto: auto, held: held,
			runID: runID, pr: pr, head: head, passed: passed, left: left, gate: workers.GateFiles(snap.Dir, patch)})
	}
}

// publishable refuses to put text on a repo that shows more people than the
// repos it was read from. A dependency's release notes can be read through
// the connector from a private repo; quoted in a pull request on a public
// app, they would be readable by anyone. A repo whose visibility cannot be
// read counts as private.
func (s *Service) publishable(ctx context.Context, w *github.Writer, ws model.Workspace, cards []model.Card) error {
	if w.Private {
		return nil
	}
	seen := map[string]bool{}
	var hidden []string
	for _, c := range cards {
		urls := []string{c.SourceURL}
		for _, e := range c.Evidence {
			urls = append(urls, e.URL)
		}
		for _, u := range urls {
			owner, repo, ok := githubRepoOf(u)
			key := strings.ToLower(owner + "/" + repo)
			if !ok || seen[key] {
				continue
			}
			seen[key] = true
			if r, err := s.GitHub.Repo(ctx, owner, repo); err != nil || r.Private {
				hidden = append(hidden, owner+"/"+repo)
			}
		}
	}
	if len(hidden) > 0 {
		return &privateSourceError{sources: hidden, repo: ws.FullName()}
	}
	return nil
}

// privateSourceError says a change was read from repos GitHub does not show
// to everyone, for a repo that shows its pull requests to everyone.
type privateSourceError struct {
	sources []string
	repo    string
}

func (e *privateSourceError) Error() string {
	return "No pull request was opened: the change was read from " + strings.Join(e.sources, ", ") +
		", which GitHub does not show to everyone, and a pull request on " + e.repo +
		" would. Make the change by hand, or make the repo private."
}

// githubSite are the first parts of github.com paths that are not repos.
var githubSite = map[string]bool{"advisories": true, "orgs": true, "settings": true, "marketplace": true, "topics": true,
	"features": true, "collections": true, "apps": true, "users": true, "search": true, "notifications": true}

// githubRepoOf reads the repo of a github.com link, such as a release's.
func githubRepoOf(raw string) (owner, repo string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), "github.com") && !strings.EqualFold(u.Hostname(), "www.github.com") {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || githubSite[strings.ToLower(parts[0])] {
		return "", "", false
	}
	owner, repo, err = github.ParseRepo(parts[0] + "/" + parts[1])
	return owner, repo, err == nil
}

// workflowFiles are the CI workflow files a patch changes or deletes.
func workflowFiles(p workers.Patch) []string {
	var out []string
	for name := range p.Files {
		if strings.HasPrefix(name, ".github/workflows/") {
			out = append(out, name)
		}
	}
	for _, name := range p.Deleted {
		if strings.HasPrefix(name, ".github/workflows/") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// withoutFiles is the patch less the named files.
func withoutFiles(p workers.Patch, names []string) workers.Patch {
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	out := p
	out.Files = map[string][]byte{}
	for name, data := range p.Files {
		if !drop[name] {
			out.Files[name] = data
		}
	}
	out.Deleted = nil
	for _, name := range p.Deleted {
		if !drop[name] {
			out.Deleted = append(out.Deleted, name)
		}
	}
	return out
}

// siblings are the other open changes of the same dependency that arrive
// in the same version: one upgrade, handled in one pull request.
func (s *Service) siblings(ctx context.Context, card model.Card) []model.Card {
	if card.Dependency == "" || card.Target == "" {
		return nil
	}
	open, err := s.Store.OpenUpdates(ctx, card.WorkspaceID)
	if err != nil {
		return nil
	}
	var out []model.Card
	for _, c := range open {
		if c.ID != card.ID && c.Dependency == card.Dependency && c.Target == card.Target && c.Work == nil &&
			(c.Column == model.ColumnNew || c.Column == model.ColumnNeedsYou) {
			out = append(out, c)
		}
	}
	return out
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
// and opens a draft pull request for it. It returns the pull request, its
// commit, and the files of the tested change the commit leaves out.
func (s *Service) openPR(ctx context.Context, w *github.Writer, card model.Card, ws model.Workspace, base, dir string,
	patch workers.Patch, res workers.TestResult, testErr error, siblings []model.Card) (github.PullRequest, string, []string, error) {
	title, notes := TitleAndNotes(patch.Notes, card.Title)
	commit, err := s.commit(ctx, w, base, dir, patch, title+"\n\n"+notes)
	var left []string
	if skipped := workflowFiles(patch); err != nil && len(skipped) > 0 && github.Forbidden(err) {
		// GitHub lets an app change CI workflow files only with their own
		// permission. The rest of the change still goes in, and the pull
		// request says what to change by hand. A change made only of such
		// files has no rest.
		left = skipped
		patch = withoutFiles(patch, skipped)
		if len(patch.Files) == 0 && len(patch.Deleted) == 0 {
			return github.PullRequest{}, "", nil, &workflowsOnlyError{files: skipped}
		}
		notes += "\n\n**Change by hand:** Omnidelta could not change " + strings.Join(skipped, ", ") +
			": its GitHub App lacks the Workflows permission. The tests ran with the change to these files. Grant the permission in the app's settings to have such files changed too."
		commit, err = s.commit(ctx, w, base, dir, patch, title+"\n\n"+notes)
	}
	if err != nil {
		return github.PullRequest{}, "", nil, err
	}
	branch := fmt.Sprintf("omnidelta/card-%d-%s", card.ID, commit[:7])
	if err := w.CreateBranch(ctx, branch, commit); err != nil {
		return github.PullRequest{}, "", nil, err
	}
	pr, err := w.CreateDraftPR(ctx, title, branch, Body(card, ws, base, notes, patch, res, testErr, siblings...))
	return pr, commit, left, err
}

// commit writes the patch as a commit on top of base and returns it.
func (s *Service) commit(ctx context.Context, w *github.Writer, base, dir string, patch workers.Patch, message string) (string, error) {
	tree, err := w.CommitTree(ctx, base)
	if err != nil {
		return "", err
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
			return "", err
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
		return "", err
	}
	return w.CreateCommit(ctx, message, newTree, base)
}

// workflowsOnlyError is a change made only of CI workflow files, which the
// GitHub App may not write without the Workflows permission.
type workflowsOnlyError struct{ files []string }

func (e *workflowsOnlyError) Error() string {
	return "github: the change is only to workflow files, which need the Workflows permission: " + strings.Join(e.files, ", ")
}

// explain turns a run's error into a sentence for the card.
func explain(err error) string {
	var wo *workflowsOnlyError
	switch {
	case errors.Is(err, github.ErrNotOwner):
		return "Omnidelta opens pull requests only on repos you own, so this repo is in report-only mode."
	case errors.Is(err, workers.ErrNoChange):
		return "Claude found nothing to change in the code for this card."
	case errors.Is(err, workers.ErrCredentialInPatch):
		return "What Claude returned held the Claude credential it ran with, so it was discarded and nothing was written to GitHub."
	case errors.Is(err, workers.ErrClaudeVersion):
		return "The fix worker could not run the Claude Code version fixes are pinned to (" + workers.ClaudeVersion + "), so no fix was drafted. Try again later."
	case errors.Is(err, context.DeadlineExceeded):
		return "The run took too long and was stopped."
	case errors.As(err, &wo):
		return "The change is only to " + strings.Join(wo.files, ", ") + ", and Omnidelta's GitHub App may change CI workflow files only with the Workflows permission. Grant it in the app's settings on GitHub, then try again."
	case github.Forbidden(err):
		return "GitHub refused the change: Omnidelta's GitHub App is not allowed to change these files. If they are CI workflow files, grant the app the Workflows permission."
	}
	if strings.Contains(err.Error(), "create worker ") {
		return "Omnidelta could not start a worker: the Sprites API did not answer in time. Try again."
	}
	if status, message, ok := github.StatusOf(err); ok {
		switch {
		case status >= 500:
			return fmt.Sprintf("GitHub had a problem on its side (HTTP %d). Try again in a few minutes.", status)
		case message != "":
			return fmt.Sprintf("GitHub refused the change: %s (HTTP %d).", strings.TrimSuffix(message, "."), status)
		}
		return fmt.Sprintf("GitHub refused the change (HTTP %d).", status)
	}
	msg := err.Error()
	if i := strings.Index(msg, "?"); i >= 0 {
		msg = msg[:i]
	}
	return msg
}
