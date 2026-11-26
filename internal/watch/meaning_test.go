package watch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/match"
	"github.com/njts/omnidelta/internal/meaning"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/store"
)

// fakeMeaning finds pieces for queries that hold one of its words.
type fakeMeaning struct {
	mu      sync.Mutex
	syncErr error
	found   map[string][]meaning.Found
	synced  int
	queries []string
}

func (f *fakeMeaning) Sync(context.Context, model.Workspace, *match.Index, string, []string) (store.CodeIndex, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.synced++
	return store.CodeIndex{}, f.syncErr
}

func (f *fakeMeaning) Search(_ context.Context, _ model.Workspace, text string, _ int, _ float64) ([]meaning.Found, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, text)
	for w, fs := range f.found {
		if strings.Contains(text, w) {
			return fs, nil
		}
	}
	return nil, nil
}

const (
	dropsPython = "stripe 15.0.0 drops support for Python 3.7 and 3.8"
	positional  = "stripe 16.0.0 requires path parameters to be passed positionally"
	toolkit     = "stripe 17.0.0 removes the agent toolkit"
	webhook     = "stripe 15.2.0 deprecates the legacy webhook parser"
	newFeature  = "stripe 16.1.0 adds payment links"
)

type meaningSetup struct {
	st      *store.Store
	ws      model.Workspace
	w       *Watcher
	d       *decide.Fake
	finder  *fakeMeaning
	sources []*source
	cards   map[string]model.Card
}

func newMeaningSetup(t *testing.T) *meaningSetup {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()

	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "api", "crumb"), 0o755)
	os.WriteFile(filepath.Join(repo, "api", "Dockerfile"), []byte("FROM python:3.8-slim-bullseye\nWORKDIR /app\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "api", "crumb", "orders.py"), []byte("import stripe\n\ndef refund(charge_id):\n    stripe.api_key = KEY\n"+
		"    return stripe.Refund.create(charge=charge_id, reason='requested_by_customer')\n"), 0o644)

	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "stripe", Label: "stripe", Version: "5.5.0", Direct: true,
			Evidence: []model.Evidence{{File: "api/requirements.txt", Line: 6, Snippet: "stripe==5.5.0"}}},
		{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "python", Label: "Python", Version: "3.8", Direct: true,
			Evidence: []model.Evidence{{File: "api/Dockerfile", Line: 1, Snippet: "FROM python:3.8-slim-bullseye"}}},
	})
	st.ConfirmStack(ctx, ws.ID)
	ws, _ = st.Workspace(ctx, ws.ID)
	const rel, py = "https://github.com/stripe/stripe-python/releases", "https://www.python.org/downloads/"
	st.SaveDiscovery(ctx, "PyPI:stripe", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{{URL: rel, Kind: "releases", Status: model.SourceStatusOfficial, Probability: 0.9}}})
	st.SaveDiscovery(ctx, "runtime:python", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{{URL: py, Kind: "page", Status: model.SourceStatusOfficial, Probability: 0.9}}})
	st.AddEntries(ctx, []store.Entry{{SourceURL: rel, Key: "v17.0.0", Title: "v17.0.0", URL: rel + "/tag/v17.0.0", Version: "17.0.0"}})
	entries, _ := st.NewEntries(ctx, []string{rel})
	st.SaveRead(ctx, entries[0].ID, []store.Change{
		{Kind: model.KindAPIChange, Title: dropsPython, Quote: "Drops support for Python 3.7 and 3.8", QuoteURL: rel},
		{Kind: model.KindAPIChange, Title: positional, Quote: "Path parameters must be passed positionally to service methods", QuoteURL: rel},
		{Kind: model.KindDeprecation, Title: toolkit, Quote: "The agent toolkit is removed", QuoteURL: rel},
		{Kind: model.KindDeprecation, Title: webhook, Quote: "The legacy webhook parser is deprecated", QuoteURL: rel},
		{Kind: model.KindFeature, Title: newFeature, Quote: "Adds payment links", QuoteURL: rel},
	}, "m", 0)

	orders := []meaning.Found{{File: "api/crumb/orders.py", From: 1, To: 5, Score: 0.41}}
	s := &meaningSetup{st: st, ws: ws, cards: map[string]model.Card{},
		finder: &fakeMeaning{found: map[string][]meaning.Found{"16.0.0": orders, "17.0.0": orders, "15.2.0": orders, "16.1.0": orders}},
		d: &decide.Fake{Choice: &decide.Choice{Answer: "breaking", P: 0.92, Probabilities: map[string]float64{"breaking": 0.92}, Model: "jev-1.14.0"},
			Touch: func(t decide.CaseTouch) decide.Choice {
				switch t.Change.Title {
				case positional:
					return decide.Choice{Answer: "a", P: 0.85, Probabilities: map[string]float64{"a": 0.85, decide.NoPiece: 0.15}}
				case webhook:
					return decide.Choice{Answer: "a", P: 0.55, Probabilities: map[string]float64{"a": 0.55, decide.NoPiece: 0.45}}
				}
				return decide.Choice{Answer: decide.NoPiece, P: 0.9, Probabilities: map[string]float64{"a": 0.1, decide.NoPiece: 0.9}}
			}}}
	var mu sync.Mutex
	s.w = &Watcher{Store: st, Fetch: &fetch.Fetcher{}, Objects: objstore.Disk{Root: t.TempDir()}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Decider: s.d, RepoDir: func(model.Workspace) string { return repo },
		OnCard: func(c model.Card) { mu.Lock(); s.cards[c.Title] = c; mu.Unlock() }}
	var err2 error
	if s.sources, err2 = s.w.sources(ctx, ws.ID); err2 != nil {
		t.Fatal(err2)
	}
	return s
}

func (s *meaningSetup) judge() Report {
	var rep Report
	s.w.judge(context.Background(), s.ws.ID, s.sources, &rep)
	return rep
}

func (s *meaningSetup) backlog(t *testing.T) []string {
	t.Helper()
	var urls []string
	for _, src := range s.sources {
		urls = append(urls, src.URL)
	}
	cs, err := s.st.MeaningBacklog(context.Background(), s.ws.ID, urls, meaningKinds, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.Title)
	}
	return out
}

func TestAChangeThatNamesTheAppsRuntimeVersionIsFound(t *testing.T) {
	s := newMeaningSetup(t)
	s.judge()
	c, ok := s.cards[dropsPython]
	if !ok {
		t.Fatalf("no card for %q; cards %v", dropsPython, s.cards)
	}
	if len(c.Evidence) != 2 || c.Evidence[0].File != "api/Dockerfile" || c.Evidence[0].Line != 1 || c.Evidence[0].Found != "" {
		t.Errorf("evidence = %+v", c.Evidence)
	}
	for _, k := range s.d.Cases {
		if k.Change.Title == dropsPython && (k.Search != "The change names Python 3.8, which the app runs." || len(k.Code) != 1) {
			t.Errorf("case = %+v", k)
		}
	}
}

func TestAnActionsOwnRuntimeIsNotTheApps(t *testing.T) {
	if !match.MentionsVersion("actions/upload-artifact v3.2.2-node20 moves from Node.js 16 to Node.js 20",
		model.StackItem{Kind: model.ItemKindRuntime, Name: "nodejs", Label: "Node.js", Version: "16"}) {
		t.Fatal("the version check itself should see Node.js 16")
	}
	action := &source{deps: []*dep{{item: model.StackItem{Kind: model.ItemKindAction, Ecosystem: "github-actions", Name: "actions/upload-artifact", Label: "actions/upload-artifact"}, version: "v3"}}}
	node := &dep{item: model.StackItem{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "nodejs", Label: "Node.js", Version: "16",
		Evidence: []model.Evidence{{File: "web/.nvmrc", Line: 1, Snippet: "16"}}}, version: "16"}
	c := store.Change{Kind: model.KindAPIChange, Title: "actions/upload-artifact v3.2.2-node20 moves from Node.js 16 to Node.js 20", Quote: "q"}
	if _, _, ok := (&Watcher{}).match(nil, c, action, []*dep{node}); ok {
		t.Errorf("an action's runtime matched the app's Node.js")
	}
}

func TestChangesNoLineNamesAreFoundByMeaningAndJudgedByJev(t *testing.T) {
	s := newMeaningSetup(t)
	s.w.Meaning = s.finder
	rep := s.judge()

	c, ok := s.cards[positional]
	if !ok {
		t.Fatalf("no card for %q; cards %v", positional, s.cards)
	}
	ev := c.Evidence[0]
	if ev.Found != model.FoundByMeaning || ev.File != "api/crumb/orders.py" || ev.Line != 5 || ev.Score != 0.41 || ev.Touch != 0.85 {
		t.Errorf("evidence = %+v", c.Evidence)
	}
	if c.Column != model.ColumnNew || c.Evidence[len(c.Evidence)-1].Quote == "" {
		t.Errorf("card = %+v", c)
	}
	if _, ok := s.cards[webhook]; ok {
		t.Errorf("code Jev is only 55%% sure of counted")
	}
	if _, ok := s.cards[toolkit]; ok {
		t.Errorf("a change Jev found no use of became a card")
	}
	if _, ok := s.cards[newFeature]; ok {
		t.Errorf("a new feature was searched for by meaning")
	}
	for _, q := range s.finder.queries {
		if strings.Contains(q, "16.1.0") {
			t.Errorf("searched for a feature: %q", q)
		}
	}
	var verdict decide.Case
	for _, k := range s.d.Cases {
		if k.Change.Title == positional {
			verdict = k
		}
	}
	if !strings.Contains(verdict.Search, "search by meaning") || !strings.Contains(verdict.Search, "85%") || len(verdict.Code) != 1 ||
		verdict.Code[0].Location != "api/crumb/orders.py:1-5" || !strings.Contains(verdict.Code[0].Code, "stripe.Refund.create") {
		t.Errorf("verdict case = %+v", verdict)
	}
	if rep.Searched != 3 || rep.ByMeaning != 1 {
		t.Errorf("report = %+v", rep)
	}
	if b := s.backlog(t); len(b) != 0 {
		t.Errorf("searched changes are still waiting: %v", b)
	}

	queries := len(s.finder.queries)
	s.judge()
	if len(s.finder.queries) != queries {
		t.Errorf("searched again: %v", s.finder.queries[queries:])
	}
}

func TestChangesFromBeforeTheSearchAreSearchedLater(t *testing.T) {
	s := newMeaningSetup(t)
	s.judge() // names only
	if _, ok := s.cards[positional]; ok {
		t.Fatal("found by name")
	}
	if b := s.backlog(t); len(b) != 3 {
		t.Fatalf("waiting = %v, want the API change and both deprecations", b)
	}
	s.w.Meaning = s.finder
	s.judge()
	if _, ok := s.cards[positional]; !ok {
		t.Errorf("not found by meaning later; cards %v", s.cards)
	}
	if b := s.backlog(t); len(b) != 0 {
		t.Errorf("still waiting: %v", b)
	}
}

func TestChangesFromBeforeTheCodeWasOnDiskAreFoundByName(t *testing.T) {
	s := newMeaningSetup(t)
	missing := s.w.RepoDir
	s.w.RepoDir = func(model.Workspace) string { return "" }
	ctx := context.Background()
	s.st.AddEntries(ctx, []store.Entry{{SourceURL: "https://github.com/stripe/stripe-python/releases", Key: "v18.0.0", Title: "v18.0.0",
		URL: "https://github.com/stripe/stripe-python/releases/tag/v18.0.0", Version: "18.0.0"}})
	fresh, _ := s.st.NewEntries(ctx, []string{"https://github.com/stripe/stripe-python/releases"})
	s.st.SaveRead(ctx, fresh[0].ID, []store.Change{{Kind: model.KindAPIChange, Title: "stripe 18.0.0 removes stripe.Refund.create",
		Quote: "stripe.Refund.create is removed", QuoteURL: "https://github.com/stripe/stripe-python/releases", Symbols: []string{"stripe.Refund.create"}}}, "m", 0)
	s.judge()
	if _, ok := s.cards["stripe 18.0.0 removes stripe.Refund.create"]; ok {
		t.Fatal("found with no code on disk")
	}
	s.w.RepoDir = missing
	s.w.Meaning = s.finder
	s.judge()
	c, ok := s.cards["stripe 18.0.0 removes stripe.Refund.create"]
	if !ok || c.Evidence[0].Found != "" || c.Evidence[0].Highlight != "stripe.Refund.create" {
		t.Errorf("not found by name once the code is back: %+v", c)
	}
}

func TestChangesWaitWhenTheCodeCannotBeSearched(t *testing.T) {
	s := newMeaningSetup(t)
	s.w.Meaning = s.finder
	s.finder.syncErr = errors.New("pinecone: index omnidelta-code: HTTP 503")
	s.judge()
	if len(s.finder.queries) != 0 || len(s.backlog(t)) != 3 {
		t.Fatalf("queries %v, waiting %v", s.finder.queries, s.backlog(t))
	}
	s.finder.syncErr = nil
	s.judge()
	if _, ok := s.cards[positional]; !ok || len(s.backlog(t)) != 0 {
		t.Errorf("not searched once the index works: cards %v, waiting %v", s.cards, s.backlog(t))
	}

	off := newMeaningSetup(t)
	off.w.Meaning, off.w.MeaningOn = off.finder, func() bool { return false }
	off.judge()
	if off.finder.synced != 0 || len(off.backlog(t)) != 3 {
		t.Errorf("searched with the setting off: synced %d, waiting %v", off.finder.synced, off.backlog(t))
	}
}

func TestBestLineIsTheOneThatSharesMostWords(t *testing.T) {
	lines := []string{"# refunds", "import stripe", "", "def refund(charge_id):", "    return stripe.Refund.create(charge=charge_id)"}
	words := map[string]bool{}
	for _, w := range []string{"stripe", "refund.create", "charge"} {
		words[w] = true
	}
	if got := bestLine(lines, words); got != 4 {
		t.Errorf("bestLine = %d", got)
	}
	pin := []string{"# The response fields used below were written against this API version.", `stripe.api_version = "2020-08-27"`}
	if got := bestLine(pin, changeWords(store.Change{Title: "stripe 15.6.0 changes the pinned Stripe API version to 2026-08-26.dahlia"},
		&dep{item: model.StackItem{Name: "stripe", Label: "stripe"}})); got != 1 {
		t.Errorf("bestLine chose the comment over the pin: %d", got)
	}
	if got := bestLine([]string{"", "# a comment", "x = 1"}, map[string]bool{}); got != 2 {
		t.Errorf("with nothing shared, bestLine = %d, want the first line of code", got)
	}
}
