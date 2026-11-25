package watch

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/eol"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/vuln"
)

type fakeVulns struct {
	byName map[string][]vuln.Advisory
	asked  []vuln.Package
	mu     sync.Mutex
}

func (f *fakeVulns) Advisories(_ context.Context, pkgs []vuln.Package) ([][]vuln.Advisory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]vuln.Advisory, len(pkgs))
	for i, p := range pkgs {
		f.asked = append(f.asked, p)
		out[i] = f.byName[p.Name]
	}
	return out, nil
}

type fakeLifecycles map[string]eol.Release // product/version → release

func (f fakeLifecycles) Release(_ context.Context, product, version string) (eol.Release, bool, error) {
	r, ok := f[product+"/"+version]
	return r, ok, nil
}

func adv(id string, sev model.Severity, fixed, summary string, symbols ...string) vuln.Advisory {
	return vuln.Advisory{Advisory: model.Advisory{ID: id, Aliases: []string{"CVE-" + id[5:9]}, Summary: summary, Severity: sev, Fixed: fixed,
		URL: "https://osv.dev/vulnerability/" + id}, Symbols: symbols}
}

func TestAdvisoriesAndEndOfLifeDatesBecomeCards(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "web", "src"), 0o755)
	os.MkdirAll(filepath.Join(repo, "worker"), 0o755)
	os.WriteFile(filepath.Join(repo, "web", "src", "receipt.js"), []byte("const _ = require('lodash');\nconst receipt = _.template(src);\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "worker", "main.go"), []byte("package main\n\nvar tag = language.English\n"), 0o644)

	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "lodash", Label: "lodash", Version: "4.17.20", Direct: true,
			Evidence: []model.Evidence{{File: "web/package.json", Line: 12, Snippet: `"lodash": "4.17.20"`}}},
		{Kind: model.ItemKindLibrary, Ecosystem: "Go", Name: "golang.org/x/text", Label: "golang.org/x/text", Version: "v0.3.7", Direct: true,
			Evidence: []model.Evidence{{File: "worker/go.mod", Line: 9, Snippet: "golang.org/x/text v0.3.7"}}},
		{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "python", Label: "Python", Version: "3.8", Direct: true,
			Evidence: []model.Evidence{{File: "api/.python-version", Line: 1, Snippet: "3.8"}}},
		{Kind: model.ItemKindImage, Ecosystem: "docker", Name: "node", Label: "node", Version: "16-alpine", Direct: true,
			Evidence: []model.Evidence{{File: "web/Dockerfile", Line: 1, Snippet: "FROM node:16-alpine"}}},
	})
	st.ConfirmStack(ctx, ws.ID)

	// lodash's release notes also announced a security fix: the database
	// covers lodash, so that one is left to it.
	const rel = "https://github.com/lodash/lodash/releases"
	st.SaveDiscovery(ctx, "npm:lodash", store.Discovery{Coverage: model.CoverageWatched,
		Sources: []model.Source{{URL: rel, Kind: "releases", Status: model.SourceStatusOfficial, Probability: 0.9}}})
	st.SaveFetch(ctx, store.Fetch{URL: rel, OK: true})
	st.AddEntries(ctx, []store.Entry{{SourceURL: rel, Key: "4.17.21", Title: "4.17.21", URL: rel + "/tag/4.17.21", Version: "4.17.21"}})
	entries, _ := st.NewEntries(ctx, []string{rel})
	st.SaveRead(ctx, entries[0].ID, []store.Change{{Kind: model.KindSecurity, Title: "lodash 4.17.21 fixes command injection in template",
		Quote: "Fixed command injection in template", QuoteURL: rel + "/tag/4.17.21", Symbols: []string{"_.template"}}}, "m", 0)

	// Node 16's end of life already has a card, from Node's own site.
	st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "Node.js 16 is end-of-life", Kind: model.KindEndOfLife,
		Verdict: model.VerdictActByDate, Confidence: 0.9, Dependency: "docker:node"})

	vulns := &fakeVulns{byName: map[string][]vuln.Advisory{
		"lodash": {
			adv("GHSA-35jh-r3h4-6jhm", model.SeverityHigh, "4.17.21", "Command Injection in lodash", "_.template", "template"),
			adv("GHSA-xxjr-mmjv-4gpg", model.SeverityMedium, "4.17.23", "Prototype Pollution in `_.unset`", "_.unset"),
		},
		"golang.org/x/text": {adv("GHSA-69ch-w2m2-3vjp", model.SeverityHigh, "0.3.8", "Denial of service via crafted Accept-Language header",
			"language.ParseAcceptLanguage")},
	}}
	raw38 := `{"name":"3.8","isEol":true,"eolFrom":"2024-10-07","latest":{"name":"3.8.20"}}`
	raw16 := `{"name":"16","isEol":true,"eolFrom":"2023-09-11"}`
	lifecycles := fakeLifecycles{
		"python/3.8":       {Product: "python", ProductLabel: "Python", Name: "3.8", IsEOL: true, EOLFrom: "2024-10-07", Latest: "3.8.20", Raw: raw38},
		"nodejs/16-alpine": {Product: "nodejs", ProductLabel: "Node.js", Name: "16", IsEOL: true, EOLFrom: "2023-09-11", Raw: raw16},
	}
	// Whether the code reaches x/text's advisory is too unsure to say.
	d := &decide.Fake{
		Choice: &decide.Choice{Answer: "worth_implementing", P: 0.8, Probabilities: map[string]float64{"worth_implementing": 0.8}, Model: "jev-1.14.0"},
		Reach:  map[string]decide.Choice{"GHSA-69ch-w2m2-3vjp": {Answer: "not_reachable", P: 0.55}},
	}
	var mu sync.Mutex
	var cards []model.Card
	w := &Watcher{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Decider: d, Vulns: vulns, Lifecycles: lifecycles,
		RepoDir: func(model.Workspace) string { return repo },
		OnCard:  func(c model.Card) { mu.Lock(); cards = append(cards, c); mu.Unlock() }}

	rep, err := w.Check(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Fetched != 4 || rep.NewEntries != 5 || rep.Failed != 0 {
		t.Fatalf("report = %+v", rep)
	}
	if len(vulns.asked) != 2 || vulns.asked[0].Ecosystem == "" {
		t.Errorf("asked OSV about %+v", vulns.asked)
	}
	byDep := map[string]model.Card{}
	for _, c := range cards {
		byDep[c.Dependency] = c
	}
	if len(cards) != 3 {
		t.Fatalf("cards = %d: %+v", len(cards), cards)
	}

	lodash := byDep["npm:lodash"]
	if lodash.Title != "Upgrade lodash from 4.17.20 to 4.17.23: 2 advisories, 1 reachable" || lodash.Severity != model.SeverityHigh ||
		lodash.Kind != model.KindSecurity || lodash.SourceURL != "https://osv.dev/list?ecosystem=npm&q=lodash" || lodash.Column != model.ColumnNew {
		t.Errorf("lodash card = %q, %s, %s, %s", lodash.Title, lodash.Severity, lodash.SourceURL, lodash.Column)
	}
	if lodash.Summary != "Reachable: GHSA-35jh-r3h4-6jhm at web/src/receipt.js:2. Not reachable: 1." {
		t.Errorf("lodash summary = %q", lodash.Summary)
	}
	if len(lodash.Findings) != 2 {
		t.Fatalf("lodash findings = %+v", lodash.Findings)
	}
	f0, f1 := lodash.Findings[0], lodash.Findings[1]
	if f0.ID != "GHSA-35jh-r3h4-6jhm" || f0.Reach != model.ReachReachable || f0.ReachP != 0.9 || len(f0.Evidence) != 1 ||
		f0.Evidence[0].Location() != "web/src/receipt.js:2" || f0.Evidence[0].Highlight != "_.template" || f0.DecidedBy != "fake" {
		t.Errorf("reachable finding = %+v", f0)
	}
	if f1.ID != "GHSA-xxjr-mmjv-4gpg" || f1.Reach != model.ReachNotReachable || len(f1.Evidence) != 0 || !strings.Contains(f1.Search, "no matches") {
		t.Errorf("unreached finding = %+v", f1)
	}
	if len(lodash.Evidence) != 3 || lodash.Evidence[0].Location() != "web/src/receipt.js:2" || lodash.Evidence[1].Quote != "Command Injection in lodash" ||
		lodash.Evidence[1].URL != "https://osv.dev/vulnerability/GHSA-35jh-r3h4-6jhm" {
		t.Errorf("lodash evidence = %+v", lodash.Evidence)
	}

	text := byDep["Go:golang.org/x/text"]
	if text.Title != "Upgrade golang.org/x/text from v0.3.7 to 0.3.8: 1 advisory, 1 unclear" || text.Column != model.ColumnNeedsYou ||
		text.Findings[0].Reach != model.ReachUnclear || text.Findings[0].ReachP != 0.55 {
		t.Errorf("x/text card = %q in %s, findings %+v", text.Title, text.Column, text.Findings)
	}
	if text.Evidence[0].File != "worker/go.mod" {
		t.Errorf("x/text evidence = %+v", text.Evidence)
	}

	py := byDep["runtime:python"]
	if py.Title != "Python 3.8 reached its end of life on 2024-10-07" || py.Kind != model.KindEndOfLife || py.Deadline == nil ||
		py.SourceURL != "https://endoflife.date/python" ||
		py.Deadline.Format("2006-01-02") != "2024-10-07" {
		t.Errorf("Python card = %+v", py)
	}
	if len(py.Evidence) != 2 || py.Evidence[0].File != "api/.python-version" || py.Evidence[1].Quote != `"isEol":true,"eolFrom":"2024-10-07"` ||
		!strings.Contains(raw38, py.Evidence[1].Quote) || py.Evidence[1].URL != eol.API+"/products/python/releases/3.8" {
		t.Errorf("Python evidence = %+v", py.Evidence)
	}

	// The verdict was asked with every advisory's reachability.
	for _, c := range d.Cases {
		if c.Dependency.Name == "lodash" && (len(c.Advisories) != 2 || c.Advisories[0].Reach != "reachable" || c.Advisories[1].Reach != "not_reachable") {
			t.Errorf("lodash verdict case = %+v", c.Advisories)
		}
	}

	// A second read adds nothing, and nothing is judged twice.
	for _, s := range mustSources(t, w, ws.ID) {
		if s.Kind == kindAdvisories {
			if n, err := w.fetchAdvisories(ctx, s); n != 0 || err != nil {
				t.Errorf("second read of %s added %d, %v", s.URL, n, err)
			}
		}
	}
	calls := d.Calls
	rep = Report{}
	w.judge(ctx, ws.ID, mustSources(t, w, ws.ID), &rep)
	if rep.Judged != 0 || d.Calls != calls {
		t.Errorf("second triage = %+v", rep)
	}
}

func mustSources(t *testing.T, w *Watcher, id int64) []*source {
	t.Helper()
	s, err := w.sources(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEndOfLifeChangeOnlyWithinAYear(t *testing.T) {
	now := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		r     eol.Release
		ok    bool
		title string
	}{
		{eol.Release{ProductLabel: "Node.js", Name: "20", EOLFrom: "2026-04-30", IsEOL: true, Raw: `{"isEol":true,"eolFrom":"2026-04-30"}`}, true,
			"Node.js 20 reached its end of life on 2026-04-30"},
		{eol.Release{ProductLabel: "Node.js", Name: "22", EOLFrom: "2027-04-30", Raw: `{"isEol":false,"eolFrom":"2027-04-30"}`}, true,
			"Node.js 22 reaches its end of life on 2027-04-30"},
		{eol.Release{ProductLabel: "Node.js", Name: "24", EOLFrom: "2028-04-30", Raw: `{"isEol":false,"eolFrom":"2028-04-30"}`}, false, ""},
		{eol.Release{ProductLabel: "Debian", Name: "13", Raw: `{"isEol":false,"eolFrom":null}`}, false, ""},
	} {
		c, ok := eolChange(tt.r, now)
		if ok != tt.ok || c.Title != tt.title {
			t.Errorf("%s %s: %q, %v", tt.r.ProductLabel, tt.r.Name, c.Title, ok)
		}
	}
}
