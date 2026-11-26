package watch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/claude"
	"github.com/njts/omnidelta/internal/extract"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/store"
)

const (
	releasesURL = "https://github.com/openai/openai-python/releases"
	pageURL     = "https://platform.openai.com/docs/deprecations"
)

type fakeGitHub struct{}

func (fakeGitHub) Releases(context.Context, string, string, int) ([]github.Release, error) {
	return []github.Release{
		{Tag: "v3.0.0", Body: "### ⚠ BREAKING CHANGES\n* HTTPX2 is now the default HTTP client.", URL: releasesURL + "/tag/v3.0.0"},
		{Tag: "v2.9.0", Body: "Features only.", URL: releasesURL + "/tag/v2.9.0"},
	}, nil
}

func (fakeGitHub) Repo(context.Context, string, string) (github.Repo, error) {
	return github.Repo{DefaultBranch: "main"}, nil
}

func (fakeGitHub) ReleaseByTag(_ context.Context, _, _, tag string) (github.Release, error) {
	if tag == "v1.0.0" {
		return github.Release{Tag: tag, Body: "A new major version: openai.ChatCompletion.create is replaced by a client.", URL: releasesURL + "/tag/v1.0.0"}, nil
	}
	if tag == "v2.0.0" {
		return github.Release{Tag: tag, Body: "BREAKING: output types changed for tool calls.", URL: releasesURL + "/tag/v2.0.0"}, nil
	}
	return github.Release{}, errors.New("404")
}

func (fakeGitHub) File(context.Context, string, string, string, string) (string, error) {
	return "", errors.New("404")
}

func (fakeGitHub) Discussion(context.Context, string, string, int) (github.Discussion, error) {
	return github.Discussion{}, errors.New("404")
}

type fakePage struct {
	mu   sync.Mutex
	text string
}

func (p *fakePage) Contents(context.Context, string) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return "", p.text, nil
}

// quotingRunner answers like the reader would: one change per entry,
// quoting the first line of its first document.
type quotingRunner struct {
	mu    sync.Mutex
	calls int
}

func (q *quotingRunner) Extract(_ context.Context, _ string, input []byte, _ json.RawMessage) (claude.Result, error) {
	q.mu.Lock()
	q.calls++
	q.mu.Unlock()
	var in struct {
		Entry struct {
			Documents []struct{ URL, Text string } `json:"documents"`
		} `json:"entry"`
	}
	json.Unmarshal(input, &in)
	doc := in.Entry.Documents[0]
	line := strings.SplitN(strings.TrimSpace(doc.Text), "\n", 2)[0]
	out, _ := json.Marshal(map[string]any{"items": []map[string]any{{
		"kind": "api_change", "title": "Change: " + line, "summary": "", "quote": line, "quote_url": doc.URL, "symbols": []string{"x"},
	}}})
	return claude.Result{Structured: out, Models: []string{"claude-haiku-5-5"}}, nil
}

func setup(t *testing.T) (*Watcher, *store.Store, int64, *fakePage, *quotingRunner) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "openai", Version: "0.28.1", Direct: true},
		{Kind: model.ItemKindService, Ecosystem: "service", Name: "openai", Label: "OpenAI", Direct: true},
	})
	st.ConfirmStack(ctx, ws.ID)
	st.SaveDiscovery(ctx, "PyPI:openai", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{
		{URL: releasesURL, Kind: "releases", Status: model.SourceStatusOfficial, Probability: 0.91},
	}})
	st.SaveDiscovery(ctx, "service:openai", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{
		{URL: pageURL, Kind: "page", Title: "OpenAI deprecations", Status: model.SourceStatusOfficial, Probability: 0.95},
		{URL: "https://help.example/x", Kind: "page", Status: model.SourceStatusUnsure, Probability: 0.5},
	}})
	page := &fakePage{text: "gpt-3.5-turbo-0613 shuts down on 2024-09-13.\nUse gpt-4o-mini instead."}
	runner := &quotingRunner{}
	w := &Watcher{
		Store:   st,
		Fetch:   &fetch.Fetcher{GitHub: fakeGitHub{}, Pages: page},
		Reader:  &extract.Reader{Runner: runner},
		Objects: objstore.Disk{Root: filepath.Join(t.TempDir(), "objects")},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return w, st, ws.ID, page, runner
}

func TestCheckReadsNewEntriesOnce(t *testing.T) {
	w, st, id, page, runner := setup(t)
	ctx := context.Background()

	rep, err := w.Check(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// The releases: v3.0.0 and the v2.0.0 and v1.0.0 majors fetched by tag,
	// but not v2.9.0. The page: read whole the first time. The unsure source
	// is not read.
	if rep.Sources != 2 || rep.Fetched != 2 || rep.Failed != 0 || rep.NewEntries != 4 || rep.Read != 4 || rep.Changes != 4 {
		t.Fatalf("first check = %+v", rep)
	}
	changes, _ := st.Changes(ctx, []string{releasesURL, pageURL})
	var versions []string
	for _, c := range changes {
		versions = append(versions, c.EntryVersion)
	}
	if !strings.Contains(strings.Join(versions, " "), "1.0.0") {
		t.Errorf("changes = %v", versions)
	}

	// Nothing is due again so soon.
	rep, _ = w.Check(ctx, id)
	if rep.Fetched != 0 || rep.Read != 0 || runner.calls != 4 {
		t.Errorf("second check = %+v, reader calls %d", rep, runner.calls)
	}

	// The page gains a line: only the new line is read.
	w.Every = time.Nanosecond
	page.mu.Lock()
	page.text = "gpt-4-32k shuts down on 2025-06-06.\n" + page.text
	page.mu.Unlock()
	rep, _ = w.Check(ctx, id)
	if rep.NewEntries != 1 || rep.Read != 1 {
		t.Fatalf("after the page changed = %+v", rep)
	}
	changes, _ = st.Changes(ctx, []string{pageURL})
	if len(changes) != 2 || !strings.Contains(changes[0].Quote+changes[1].Quote, "gpt-4-32k shuts down on 2025-06-06.") {
		t.Errorf("page changes = %+v", changes)
	}

	// An unchanged page adds nothing.
	rep, _ = w.Check(ctx, id)
	if rep.NewEntries != 0 || rep.Read != 0 {
		t.Errorf("unchanged page = %+v", rep)
	}
}

func TestCheckSkipsAVersionReadFromAnotherSource(t *testing.T) {
	w, st, id, _, _ := setup(t)
	ctx := context.Background()
	// The changelog of the same package carries the same versions.
	const changelog = "https://github.com/openai/openai-python/blob/main/CHANGELOG.md"
	st.SaveDiscovery(ctx, "PyPI:openai", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{
		{URL: releasesURL, Kind: "releases", Status: model.SourceStatusOfficial, Probability: 0.91},
		{URL: changelog, Kind: "changelog", Status: model.SourceStatusOfficial, Probability: 0.95},
	}})
	st.AddEntries(ctx, []store.Entry{{SourceURL: changelog, Key: "3.0.0", Title: "3.0.0", URL: changelog, Version: "3.0.0",
		Docs: []store.Doc{{URL: changelog, Text: "HTTPX2 is now the default HTTP client for every request."}}}})
	rep, err := w.Check(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Skipped < 1 {
		t.Errorf("report = %+v; one copy of 3.0.0 should be skipped", rep)
	}
}
