package watch

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/store"
)

func TestTriageMakesCardsOnlyForChangesThatTouchTheCode(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "api", "crumb"), 0o755)
	os.WriteFile(filepath.Join(repo, "api", "crumb", "products.py"), []byte("import openai\n\ncompletion = openai.ChatCompletion.create(\n"), 0o644)

	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "openai", Label: "openai", Version: "0.28.1", Direct: true,
			Evidence: []model.Evidence{{File: "api/requirements.txt", Line: 5, Snippet: "openai==0.28.1"}}},
		{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "python", Label: "Python", Version: "3.8", Direct: true,
			Evidence: []model.Evidence{{File: "api/.python-version", Line: 1, Snippet: "3.8"}}},
	})
	st.ConfirmStack(ctx, ws.ID)
	const rel, py = "https://github.com/openai/openai-python/releases", "https://www.python.org/downloads/"
	st.SaveDiscovery(ctx, "PyPI:openai", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{{URL: rel, Kind: "releases", Status: model.SourceStatusOfficial, Probability: 0.9}}})
	st.SaveDiscovery(ctx, "runtime:python", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{{URL: py, Kind: "page", Status: model.SourceStatusOfficial, Probability: 0.9}}})

	st.AddEntries(ctx, []store.Entry{
		{SourceURL: rel, Key: "v1.0.0", Title: "v1.0.0", URL: rel + "/tag/v1.0.0", Version: "1.0.0"},
		{SourceURL: py, Key: "page@1", Title: "Python releases", URL: py},
	})
	entries, _ := st.NewEntries(ctx, []string{rel, py})
	st.SaveRead(ctx, entries[0].ID, []store.Change{
		{Kind: model.KindAPIChange, Title: "openai 1.0 replaces openai.ChatCompletion.create with a client", Quote: "completion = openai.ChatCompletion.create(model=...)",
			QuoteURL: rel + "/tag/v1.0.0", Symbols: []string{"openai.ChatCompletion.create"}},
		{Kind: model.KindAPIChange, Title: "openai 1.0 removes openai.Edit", Quote: "openai.Edit.create is gone", QuoteURL: rel, Symbols: []string{"openai.Edit.create"}},
	}, "m", 0)
	eol := time.Date(2024, 10, 7, 0, 0, 0, 0, time.UTC)
	st.SaveRead(ctx, entries[1].ID, []store.Change{
		{Kind: model.KindEndOfLife, Title: "Python 3.8 reached end of life", Quote: "Python 3.8 end of life 2024-10-07", QuoteURL: py, Deadline: &eol},
		{Kind: model.KindEndOfLife, Title: "Python 3.9 reaches end of life", Quote: "Python 3.9 end of life 2025-10-31", QuoteURL: py},
	}, "m", 0)

	d := &decide.Fake{Choice: &decide.Choice{Answer: "breaking", P: 0.92, Probabilities: map[string]float64{"breaking": 0.92}, Model: "jev-1.14.0"}}
	var mu sync.Mutex
	var cards []model.Card
	w := &Watcher{Store: st, Fetch: &fetch.Fetcher{}, Objects: objstore.Disk{Root: t.TempDir()}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Decider: d, RepoDir: func(model.Workspace) string { return repo },
		OnCard: func(c model.Card) { mu.Lock(); cards = append(cards, c); mu.Unlock() }}
	sources, err := w.sources(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rep Report
	w.judge(ctx, ws.ID, sources, &rep)

	if rep.Judged != 4 || rep.Matched != 2 || rep.Cards != 2 || d.Calls != 2 {
		t.Fatalf("report = %+v, decider calls %d", rep, d.Calls)
	}
	byTitle := map[string]model.Card{}
	for _, c := range cards {
		byTitle[c.Title] = c
	}
	migration := byTitle["openai 1.0 replaces openai.ChatCompletion.create with a client"]
	if migration.Column != model.ColumnNew || migration.Verdict != model.VerdictBreaking || migration.Confidence != 0.92 || migration.SourceURL != rel+"/tag/v1.0.0" {
		t.Errorf("migration card = %+v", migration)
	}
	if len(migration.Evidence) != 2 || migration.Evidence[0].File != "api/crumb/products.py" || migration.Evidence[0].Line != 3 ||
		migration.Evidence[0].Highlight != "openai.ChatCompletion.create" || migration.Evidence[1].Quote == "" {
		t.Errorf("migration evidence = %+v", migration.Evidence)
	}
	py38 := byTitle["Python 3.8 reached end of life"]
	if len(py38.Evidence) != 2 || py38.Evidence[0].File != "api/.python-version" || py38.Deadline == nil {
		t.Errorf("Python 3.8 card = %+v", py38)
	}
	for _, c := range d.Cases {
		if c.Change.Title == "openai 1.0 replaces openai.ChatCompletion.create with a client" &&
			(len(c.Code) != 1 || c.Code[0].Location != "api/crumb/products.py:3" || len(c.InUse) != 1 || c.Dependency.Version != "0.28.1") {
			t.Errorf("migration case sent to the decider = %+v", c)
		}
	}

	// Nothing is judged twice.
	rep = Report{}
	w.judge(ctx, ws.ID, sources, &rep)
	if rep.Judged != 0 || d.Calls != 2 {
		t.Errorf("second triage = %+v, calls %d", rep, d.Calls)
	}
	board, _ := st.Cards(ctx, ws.ID)
	if len(board) != 2 {
		t.Errorf("cards on the board = %d", len(board))
	}
}

func TestColumn(t *testing.T) {
	th := decide.DefaultThresholds
	for _, tt := range []struct {
		v    model.Verdict
		p    float64
		want model.Column
	}{
		{model.VerdictBreaking, 0.9, model.ColumnNew},
		{model.VerdictBreaking, 0.5, model.ColumnNeedsYou},
		{model.VerdictIgnore, 0.95, model.ColumnDismissed},
		{model.VerdictIgnore, 0.6, model.ColumnNeedsYou},
	} {
		if got := column(tt.v, decide.Choice{P: tt.p}, th); got != tt.want {
			t.Errorf("column(%s, %v) = %s, want %s", tt.v, tt.p, got, tt.want)
		}
	}
}

func TestSecurityFixesOfALibraryBecomeOneUpgrade(t *testing.T) {
	lib := &dep{item: model.StackItem{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "axios", Label: "axios", Version: "0.21.1"}, version: "0.21.1"}
	run := &dep{item: model.StackItem{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "nodejs", Label: "Node.js", Version: "16"}, version: "16"}
	sec := func(id int64, version, title, quote string) candidate {
		return candidate{dep: lib, c: store.Change{ID: id, Kind: model.KindSecurity, Title: title, Quote: quote, QuoteURL: "q", EntryVersion: version, EntryURL: "e" + version},
			m: matched{evidence: []model.Evidence{{File: "web/package.json", Line: 12, Snippet: `"axios": "0.21.1"`}, {Quote: quote, URL: "q"}}}}
	}
	found := []candidate{
		sec(1, "0.29.0", "axios 0.29.0 fixes a ReDoS (CVE-2023-45857)", "Fix ReDoS CVE-2023-45857"),
		sec(2, "0.30.0", "axios 0.30.0 backports GHSA-jr5f-v2jv-69x6", "Backport GHSA-jr5f-v2jv-69x6"),
		sec(3, "0.30.0", "Same advisory again from another entry", "fixes GHSA-jr5f-v2jv-69x6 for 0.x"),
		sec(4, "v1.0.0-beta.1", "A pre-release does not set the target", "beta fixes something"),
		{dep: run, c: store.Change{ID: 5, Kind: model.KindEndOfLife, Title: "Node.js 16 is end of life", Quote: "Node.js 16 EOL"}},
		{dep: run, c: store.Change{ID: 6, Kind: model.KindEndOfLife, Title: "Node.js  16 is end of life", Quote: "Node.js 16 EOL again"}},
	}
	var repeated []int64
	cases := (&Watcher{}).cases(found, map[string]bool{}, func(c store.Change) { repeated = append(repeated, c.ID) })
	if len(cases) != 2 || len(repeated) != 2 || repeated[0] != 3 || repeated[1] != 6 {
		t.Fatalf("cases %d, repeated %v", len(cases), repeated)
	}
	up := cases[1]
	if up.title != "Upgrade axios from 0.21.1 to 0.30.0: 3 security fixes" || up.kind != model.KindSecurity || len(up.changes) != 3 {
		t.Errorf("upgrade card = %q, %d changes", up.title, len(up.changes))
	}
	if up.summary != "Fixes CVE-2023-45857 and GHSA-JR5F-V2JV-69X6." {
		t.Errorf("summary = %q", up.summary)
	}
	if len(up.evidence) != 4 || up.evidence[0].File != "web/package.json" || up.evidence[1].Quote == "" {
		t.Errorf("evidence = %+v", up.evidence)
	}
}
