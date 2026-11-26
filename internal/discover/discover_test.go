package discover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// registries serves the npm, PyPI and endoflife.date endpoints discovery reads.
func registries(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /npm/lodash/latest", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"name":"lodash","homepage":"https://lodash.com/","repository":{"type":"git","url":"git+https://github.com/lodash/lodash.git"}}`)
	})
	mux.HandleFunc("GET /npm/@scope/pkg/latest", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"repository":"github:scope/pkg"}`)
	})
	mux.HandleFunc("GET /pypi/pypi/openai/0.28.1/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"info":{"home_page":"","project_urls":{"Homepage":"https://github.com/openai/openai-python",
			"Changelog":"https://github.com/openai/openai-python/blob/main/CHANGELOG.md","Documentation":"https://platform.openai.com/docs"}}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type fakeRepos struct {
	files    map[string][]string
	releases map[string]bool
}

func (f fakeRepos) RootFiles(_ context.Context, owner, repo string) (string, []string, error) {
	files, ok := f.files[owner+"/"+repo]
	if !ok {
		return "", nil, errors.New("404")
	}
	return "main", files, nil
}

func (f fakeRepos) HasReleases(_ context.Context, owner, repo string) (bool, error) {
	return f.releases[owner+"/"+repo], nil
}

type fakeSearch struct{ hits []Hit }

func (f fakeSearch) Search(context.Context, string, int) ([]Hit, error) { return f.hits, nil }

func finder(t *testing.T, d decide.Decider, search Searcher) *Finder {
	srv := registries(t)
	f := NewFinder(fakeRepos{
		files:    map[string][]string{"openai/openai-python": {"CHANGELOG.md", "README.md"}, "lodash/lodash": {"README.md"}, "actions/upload-artifact": {"README.md"}},
		releases: map[string]bool{"openai/openai-python": true, "actions/upload-artifact": true, "actions/runner-images": true},
	}, search, d)
	f.HTTP = srv.Client()
	f.NPM, f.PyPI = srv.URL+"/npm", srv.URL+"/pypi"
	return f
}

func summary(r Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s", r.Coverage)
	for _, s := range r.Sources {
		fmt.Fprintf(&b, "\n  %s %s %s (%s)", s.Status, s.Kind, s.URL, s.FoundBy)
	}
	return b.String()
}

func TestDiscover(t *testing.T) {
	d := &decide.Fake{P: 0.9, ByURL: map[string]float64{
		"https://lodash.com/docs":                                        0.2,
		"https://docs.stripe.com/changelog":                              0.5,
		"https://github.com/openai/openai-python/blob/main/CHANGELOG.md": 0.95,
	}}
	f := finder(t, d, nil)
	tests := []struct {
		name string
		it   model.StackItem
		want string
	}{
		{"PyPI with a changelog link and a repo", model.StackItem{Kind: "library", Ecosystem: "PyPI", Name: "openai", Version: "0.28.1"}, `watched
  official changelog https://github.com/openai/openai-python/blob/main/CHANGELOG.md (PyPI project URL Changelog)
  official releases https://github.com/openai/openai-python/releases (PyPI registry metadata)`},
		{"npm package whose repo publishes nothing", model.StackItem{Kind: "library", Ecosystem: "npm", Name: "lodash"}, "not_found"},
		{"Go module", model.StackItem{Kind: "library", Ecosystem: "Go", Name: "golang.org/x/text"}, "not_found"},
		{"runtime", model.StackItem{Kind: "runtime", Ecosystem: "runtime", Name: "python", Label: "Python"}, `watched
  official page https://www.python.org/downloads/ (known official source)`},
		{"image", model.StackItem{Kind: "image", Ecosystem: "docker", Name: "node"}, `watched
  official page https://nodejs.org/en/about/previous-releases (known official source)`},
		{"image with no product", model.StackItem{Kind: "image", Ecosystem: "docker", Name: "acme/internal"}, "not_found"},
		{"service", model.StackItem{Kind: "service", Ecosystem: "service", Name: "stripe", Label: "Stripe"}, `watched
  official page https://docs.stripe.com/upgrades (known official source)
  unsure page https://docs.stripe.com/changelog (known official source)`},
		{"GitHub's own action", model.StackItem{Kind: "action", Ecosystem: "github-actions", Name: "actions/upload-artifact"}, `watched
  official releases https://github.com/actions/upload-artifact/releases (the action's repository)
  official page https://github.blog/changelog/label/actions/ (known official source)`},
		{"runner", model.StackItem{Kind: "platform", Ecosystem: "github-actions", Name: "runner"}, `watched
  official page https://github.blog/changelog/label/actions/ (known official source)
  official releases https://github.com/actions/runner-images/releases (known official repository)`},
		{"environment variable", model.StackItem{Kind: "service", Ecosystem: "env", Name: "SUPPLIER_API_URL"}, "not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := f.Discover(context.Background(), tt.it)
			if err != nil {
				t.Fatal(err)
			}
			if got := summary(res); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
			if res.Coverage == model.CoverageNotFound && res.Note == "" {
				t.Error("not_found without a note")
			}
		})
	}
}

func TestDiscoverWithSearchAndUnsureAnswers(t *testing.T) {
	d := &decide.Fake{P: 0.5}
	f := finder(t, d, fakeSearch{hits: []Hit{{URL: "https://lodash.com/docs", Title: "Lodash docs"}}})
	res, err := f.Discover(context.Background(), model.StackItem{Kind: "library", Ecosystem: "npm", Name: "lodash"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Coverage != model.CoverageUnsure || len(res.Sources) != 1 || res.Sources[0].FoundBy != "web search" {
		t.Errorf("result = %s", summary(res))
	}

	d.P = 0.1
	res, _ = f.Discover(context.Background(), model.StackItem{Kind: "library", Ecosystem: "npm", Name: "lodash"})
	if res.Coverage != model.CoverageNotFound || !strings.Contains(res.Note, "web search") {
		t.Errorf("all rejected: %s, note %q", summary(res), res.Note)
	}

	d.Err = errors.New("jev is down")
	if _, err := f.Discover(context.Background(), model.StackItem{Kind: "runtime", Ecosystem: "runtime", Name: "python"}); err == nil {
		t.Error("a decider failure was swallowed")
	}
}

func TestScopedNPMPackage(t *testing.T) {
	f := finder(t, &decide.Fake{P: 0.9}, nil)
	f.Repos = nil // without the connector, the releases page is offered unchecked
	res, err := f.Discover(context.Background(), model.StackItem{Kind: "library", Ecosystem: "npm", Name: "@scope/pkg"})
	if err != nil || len(res.Sources) != 1 || res.Sources[0].URL != "https://github.com/scope/pkg/releases" {
		t.Errorf("result = %s, err %v", summary(res), err)
	}
}

func TestGitHubRepoParsing(t *testing.T) {
	for in, want := range map[string]string{
		"git+https://github.com/lodash/lodash.git":                    "lodash/lodash",
		"https://github.com/openai/openai-python":                     "openai/openai-python",
		"https://github.com/openai/openai-python/blob/main/README.md": "openai/openai-python",
		"git@github.com:go-yaml/yaml.git":                             "go-yaml/yaml",
		"git://github.com/a/b.js.git":                                 "a/b.js",
		"github:scope/pkg":                                            "scope/pkg",
		"https://www.github.com/a/b#readme":                           "a/b",
		"https://gitlab.com/a/b":                                      "",
		"https://lodash.com/":                                         "",
	} {
		owner, repo, ok := githubRepo(in)
		got := ""
		if ok {
			got = owner + "/" + repo
		}
		if got != want {
			t.Errorf("githubRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGoRepo(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/golang-jwt/jwt/v4":     "golang-jwt/jwt",
		"golang.org/x/text":                "golang/text",
		"gopkg.in/yaml.v2":                 "go-yaml/yaml",
		"gopkg.in/natefinch/lumberjack.v2": "natefinch/lumberjack",
		"go.uber.org/zap":                  "uber-go/zap",
		"google.golang.org/grpc":           "grpc/grpc-go",
		"cloud.google.com/go/storage":      "googleapis/google-cloud-go",
		"example.com/vanity":               "",
	} {
		if got := goRepo(in); got != want {
			t.Errorf("goRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

type countingFinder struct {
	calls atomic.Int32
}

func (c *countingFinder) Discover(_ context.Context, it model.StackItem) (Result, error) {
	c.calls.Add(1)
	return Result{Coverage: model.CoverageWatched, Sources: []model.Source{{URL: "https://example.test/" + it.Name, Kind: "page",
		Status: model.SourceStatusOfficial, Probability: 0.9}}}, nil
}

func TestRunnerDiscoversConfirmedItemsOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: "runtime", Ecosystem: "runtime", Name: "python", Version: "3.8", Direct: true},
		{Kind: "image", Ecosystem: "docker", Name: "python", Version: "3.8-slim", Direct: true},
		{Kind: "library", Ecosystem: "npm", Name: "follow-redirects", Version: "1.16.3"}, // indirect
		{Kind: "library", Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Direct: true},
	})
	items, _ := st.StackItems(ctx, ws.ID)
	for _, it := range items {
		if it.Name == "left-pad" {
			st.SetStackItemState(ctx, it.ID, model.ItemStateRemoved)
		}
	}
	st.ConfirmStack(ctx, ws.ID)

	done := make(chan int64, 16)
	find := &countingFinder{}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := NewRunner(cctx, st, find, slog.New(slog.NewTextHandler(io.Discard, nil)), func(id int64) { done <- id })
	r.Start(ws.ID)
	r.Wait()
	if n := find.calls.Load(); n != 2 {
		t.Fatalf("discovered %d dependencies, want 2 (the runtime and the image)", n)
	}
	got, _ := st.Discoveries(ctx, []string{"runtime:python", "docker:python", "npm:left-pad", "npm:follow-redirects"})
	if len(got) != 2 || got["runtime:python"].Coverage != model.CoverageWatched {
		t.Errorf("saved = %+v", got)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("no notification")
	}

	// Fresh sources are not looked for again.
	r.Start(ws.ID)
	r.Wait()
	if n := find.calls.Load(); n != 2 {
		t.Errorf("a second run discovered again: %d calls", n)
	}
}

func TestEOLProduct(t *testing.T) {
	for _, tt := range []struct {
		it   model.StackItem
		want string
	}{
		{model.StackItem{Kind: "runtime", Name: "nodejs"}, "nodejs"},
		{model.StackItem{Kind: "image", Name: "node"}, "nodejs"},
		{model.StackItem{Kind: "image", Name: "alpine"}, "alpine-linux"},
		{model.StackItem{Kind: "image", Name: "acme/internal"}, ""},
		{model.StackItem{Kind: "library", Name: "python"}, ""},
	} {
		if got := EOLProduct(tt.it); got != tt.want {
			t.Errorf("EOLProduct(%s %s) = %q, want %q", tt.it.Kind, tt.it.Name, got, tt.want)
		}
	}
}

// failingFinder fails for the names it is given.
type failingFinder struct {
	countingFinder
	fail map[string]bool
}

func (f *failingFinder) Discover(ctx context.Context, it model.StackItem) (Result, error) {
	if f.fail[it.Name] {
		f.calls.Add(1)
		return Result{}, errors.New("the decider answered 429")
	}
	return f.countingFinder.Discover(ctx, it)
}

// One repo's manifests decide how many dependencies are looked up, so a
// run looks up MaxDependencies at most; and a lookup that failed is not
// repeated at every check.
func TestRunnerBoundsItsLookups(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "someone", "big-app")
	items := []model.StackItem{{Kind: "runtime", Ecosystem: "runtime", Name: "node", Version: "20", Direct: true}}
	for i := range MaxDependencies + 50 {
		items = append(items, model.StackItem{Kind: "library", Ecosystem: "npm", Name: fmt.Sprintf("dep%04d", i), Version: "1.0.0", Direct: true})
	}
	st.SaveMappedStack(ctx, ws.ID, "abc", items)
	st.ConfirmStack(ctx, ws.ID)

	find := &failingFinder{fail: map[string]bool{"node": true}}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := NewRunner(cctx, st, find, slog.New(slog.NewTextHandler(io.Discard, nil)), func(int64) {})
	r.Start(ws.ID)
	r.Wait()
	if n := find.calls.Load(); n != MaxDependencies {
		t.Fatalf("looked up %d dependencies, want %d", n, MaxDependencies)
	}
	// The next check finds the failed one waiting and the rest fresh.
	r.Start(ws.ID)
	r.Wait()
	if n := find.calls.Load(); n != MaxDependencies {
		t.Errorf("the next run looked up %d more", n-MaxDependencies)
	}
}

// A web search can return anyone's page: a hit is watched only where the
// code ties the dependency's pages to it, and otherwise waits, unsure, for
// the owner, however sure the decider is.
func TestSearchHitsAreWatchedOnlyWhereTheyBelong(t *testing.T) {
	d := &decide.Fake{P: 0.95}
	mailgun := model.StackItem{Kind: "service", Ecosystem: "service", Name: "mailgun", Label: "Mailgun"}
	for _, tt := range []struct {
		name     string
		hits     []Hit
		coverage model.Coverage
		statuses string
		note     string
	}{
		{"on the vendor's site", []Hit{{URL: "https://documentation.mailgun.com/docs/mailgun/changelog", Title: "Mailgun changelog"}},
			model.CoverageWatched, "official", ""},
		{"a lookalike site", []Hit{{URL: "https://mailgun-changelog.example.net/api", Title: "Mailgun API Changelog | Official release notes"}},
			model.CoverageUnsure, "unsure", "cannot tie to Mailgun"},
		{"one of each", []Hit{{URL: "https://mailgun-changelog.example.net/api", Title: "x"}, {URL: "https://www.mailgun.com/changelog/", Title: "y"}},
			model.CoverageWatched, "unsure official", ""},
		{"plain http on the vendor's site", []Hit{{URL: "http://mailgun.com/changelog", Title: "x"}},
			model.CoverageUnsure, "unsure", "cannot tie"},
	} {
		f := finder(t, d, fakeSearch{hits: tt.hits})
		res, err := f.Discover(context.Background(), mailgun)
		if err != nil {
			t.Fatal(err)
		}
		var st []string
		for _, s := range res.Sources {
			st = append(st, string(s.Status))
		}
		if res.Coverage != tt.coverage || strings.Join(st, " ") != tt.statuses || !strings.Contains(res.Note, tt.note) {
			t.Errorf("%s: %s, note %q", tt.name, summary(res), res.Note)
		}
	}

	// A registry's link to a repo ties that repo's pages, not the host's.
	places := boundPlaces(model.StackItem{Kind: "library", Ecosystem: "npm", Name: "lib"},
		map[string]string{"repository": "https://github.com/Owner/Lib.git", "homepage": "https://www.lib.example.org/"})
	for u, want := range map[string]bool{
		"https://github.com/owner/lib/blob/main/CHANGELOG.md": true,
		"https://github.com/owner/lib-fork/releases":          false,
		"https://github.com/someone/lib/releases":             false,
		"https://docs.lib.example.org/changes":                true,
		"https://lib.example.org.attacker.test/changes":       false,
	} {
		if got := inPlace(u, places); got != want {
			t.Errorf("inPlace(%s) = %v", u, got)
		}
	}
}
