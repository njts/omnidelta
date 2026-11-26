package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
)

func day(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func entry(version, body string) Entry {
	return Entry{ID: "v" + version, Title: "v" + version, Version: version, Published: day("2026-01-01"), Docs: []Doc{{URL: "u", Text: body}}}
}

func versions(es []Entry) string {
	var v []string
	for _, e := range es {
		v = append(v, e.Version)
	}
	return strings.Join(v, " ")
}

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]Version{
		"v1.2.3":      {1, 2, 3, false},
		"4.17.20":     {4, 17, 20, false},
		"3.0":         {3, 0, 0, false},
		"v2.0.0-rc.1": {2, 0, 0, true},
		"1.0.0b2":     {1, 0, 0, true},
	} {
		got, ok := ParseVersion(in)
		if !ok || got != want {
			t.Errorf("ParseVersion(%q) = %+v, %v", in, got, ok)
		}
	}
	if _, ok := ParseVersion("nightly"); ok {
		t.Error("a word parsed as a version")
	}
	for _, s := range []string{"v99999999999999999999", "1.99999999999999999999", "2.0.99999999999999999999"} {
		if v, ok := ParseVersion(s); ok {
			t.Errorf("ParseVersion(%q) = %+v: a number too large for an int is not a version", s, v)
		}
	}
	if a, _ := ParseVersion("2.0.0-rc.1"); !a.Less(Version{2, 0, 0, false}) {
		t.Error("a pre-release must come before its release")
	}
}

func TestSelect(t *testing.T) {
	entries := []Entry{
		entry("3.59.0", "Features: faster uploads"),
		entry("3.0.0", "### ⚠ BREAKING CHANGES\n* HTTPX2 is now the default"),
		entry("2.0.0", "BREAKING: output types changed"),
		entry("1.50.0", "Fix a security issue in proxy handling"),
		entry("1.20.0", "chore: deprecate the legacy streaming helper"),
		entry("1.2.1", "Bug fixes"),
		entry("1.0.0", "A new major version"),
		entry("0.28.1", "Bug fixes"),
		entry("0.27.0", "BREAKING: older than the version in use"),
	}
	if got := versions(Select(entries, "0.28.1", 8)); got != "3.0.0 2.0.0 1.0.0 1.50.0 1.20.0" {
		t.Errorf("Select from 0.28.1 = %q", got)
	}
	if got := versions(Select(entries, "0.28.1", 2)); got != "3.0.0 2.0.0" {
		t.Errorf("Select capped at 2 = %q", got)
	}
	if got := versions(Select(entries, "3.0.0", 8)); got != "" {
		t.Errorf("Select from 3.0.0 = %q, want nothing: 3.59.0 announces nothing that matters", got)
	}
	// Below 1.0, a new minor version is a major change.
	zero := []Entry{entry("0.6.0", "Release"), entry("0.5.2", "Release"), entry("0.5.1", "Release")}
	if got := versions(Select(zero, "0.5.1", 8)); got != "0.6.0" {
		t.Errorf("Select below 1.0 = %q", got)
	}
	// Without a version in use, the last year counts.
	old := entry("9.0.0", "BREAKING")
	old.Published = time.Now().AddDate(-2, 0, 0)
	recent := entry("9.1.0", "deprecated: the old flag")
	recent.Published = time.Now().AddDate(0, -1, 0)
	if got := versions(Select([]Entry{old, recent}, "", 8)); got != "9.1.0" {
		t.Errorf("Select without a version = %q", got)
	}
}

func TestParseChangelog(t *testing.T) {
	md := "# Changelog\n\n## [3.59.0](https://github.com/o/r/compare/v3.58.0...v3.59.0) (2026-11-24)\n\n### Features\n* faster\n\n" +
		"## 1.2.1 (2023-11-09)\n\n* fix\n\n### Chores\n* tidy\n"
	got := ParseChangelog(md)
	if len(got) != 2 || got[0].Version != "3.59.0" || !got[0].Date.Equal(day("2026-11-24")) || got[1].Version != "1.2.1" {
		t.Fatalf("markdown sections = %+v", got)
	}
	if !strings.Contains(got[1].Text, "### Chores\n* tidy") {
		t.Errorf("a version's subsections belong to it: %q", got[1].Text)
	}
	rst := "Changes\n=======\n\nVersion 2.2.2\n-------------\n\nReleased 2022-08-08\n\n-   Fix a bug.\n\nVersion 2.2.1\n-------------\n\n-   Older.\n"
	got = ParseChangelog(rst)
	if len(got) != 2 || got[0].Version != "2.2.2" || !strings.Contains(got[0].Text, "Fix a bug.") || strings.Contains(got[0].Text, "Older") {
		t.Fatalf("rst sections = %+v", got)
	}
}

// fakeGitHub plays openai/openai-python: the newest releases on the first
// page, older majors by tag, and a v1.0.0 note that leads through two
// discussions to the migration guide.
type fakeGitHub struct{ files map[string]string }

func (fakeGitHub) Releases(_ context.Context, owner, repo string, n int) ([]github.Release, error) {
	return []github.Release{
		{Tag: "v3.59.0", Body: "Features: faster", PublishedAt: day("2026-11-24"), URL: "https://github.com/openai/openai-python/releases/tag/v3.59.0"},
		{Tag: "v3.0.0", Body: "### ⚠ BREAKING CHANGES\n* HTTPX2 is now the default", URL: "https://github.com/openai/openai-python/releases/tag/v3.0.0"},
		{Tag: "v3.1.0-rc.1", Prerelease: true},
	}, nil
}

func (fakeGitHub) ReleaseByTag(_ context.Context, owner, repo, tag string) (github.Release, error) {
	switch tag {
	case "v1.0.0":
		return github.Release{Tag: tag, Name: "v1.0.0", URL: "https://github.com/openai/openai-python/releases/tag/v1.0.0",
			Body: "A new major version. See the [v1.0.0 discussion](https://github.com/openai/openai-python/discussions/631) for breaking changes. " +
				"Unrelated: https://github.com/someone/else/discussions/1"}, nil
	case "v2.0.0":
		return github.Release{Tag: tag, Body: "BREAKING: output types"}, nil
	}
	return github.Release{}, errors.New("404")
}

func (fakeGitHub) Repo(_ context.Context, owner, repo string) (github.Repo, error) {
	return github.Repo{DefaultBranch: "main"}, nil
}

func (f fakeGitHub) File(_ context.Context, owner, repo, path, ref string) (string, error) {
	if s, ok := f.files[path]; ok {
		return s, nil
	}
	return "", errors.New("404")
}

func (fakeGitHub) Discussion(_ context.Context, owner, repo string, n int) (github.Discussion, error) {
	switch n {
	case 631:
		return github.Discussion{Title: "v1.0.0 Beta", Body: "v1.0.0 is live! Migration guide: https://github.com/openai/openai-python/discussions/742", AuthorAssociation: "MEMBER"}, nil
	case 742:
		return github.Discussion{Title: "v1.0.0 Migration Guide", Body: "# old\ncompletion = openai.ChatCompletion.create(model=...)\n# new\nclient.chat.completions.create(...)", AuthorAssociation: "MEMBER"}, nil
	}
	return github.Discussion{}, fmt.Errorf("no discussion %d", n)
}

func TestVersionedReleasesFollowTheMigrationGuide(t *testing.T) {
	f := &Fetcher{GitHub: fakeGitHub{}}
	src := model.Source{URL: "https://github.com/openai/openai-python/releases", Kind: "releases"}
	got, err := f.Versioned(context.Background(), src, "0.28.1")
	if err != nil {
		t.Fatal(err)
	}
	if versions(got) != "3.0.0 2.0.0 1.0.0" {
		t.Fatalf("entries = %q", versions(got))
	}
	v1 := got[2]
	var urls []string
	for _, d := range v1.Docs {
		urls = append(urls, d.URL)
	}
	if strings.Join(urls, " ") != "https://github.com/openai/openai-python/releases/tag/v1.0.0 https://github.com/openai/openai-python/discussions/631 https://github.com/openai/openai-python/discussions/742" {
		t.Errorf("v1.0.0 documents = %v", urls)
	}
	if !strings.Contains(v1.Text(), "openai.ChatCompletion.create") {
		t.Error("the migration guide's text is missing from the entry")
	}
}

// hugeTags publishes releases whose tags claim very large majors, and
// counts the lookups by tag; none of those tags exist.
type hugeTags struct {
	fakeGitHub
	tags    []string
	lookups int
}

func (h *hugeTags) Releases(_ context.Context, owner, repo string, n int) ([]github.Release, error) {
	var out []github.Release
	for _, t := range h.tags {
		out = append(out, github.Release{Tag: t, Prerelease: true})
	}
	return out, nil
}

func (h *hugeTags) ReleaseByTag(_ context.Context, owner, repo, tag string) (github.Release, error) {
	h.lookups++
	return github.Release{}, errors.New("404")
}

// Upstream chooses its tags, and a repo the version in use: neither can
// make one read look up more than a few majors.
func TestVersionedReleasesLookUpAFewMajorsAtMost(t *testing.T) {
	src := model.Source{URL: "https://github.com/up/lib/releases", Kind: "releases"}
	for _, tt := range []struct {
		tags []string
		used string
		max  int
	}{
		{[]string{"v99999999999999999999"}, "v1", 0}, // not a version
		{[]string{"v9223372036854775807"}, "v1", 2 * maxMajors},
		{[]string{"v100001.0.0"}, "1.0.0", 2 * maxMajors},
		{[]string{"v4.2.2"}, "v99999999999999999999", 0}, // the version in use is not one
		{[]string{"v9223372036854775807"}, "v9223372036854775807", 0},
		{[]string{"v3.0.0"}, "v1", 4}, // v2.0.0 and 2.0.0, then 3.0.0 is on the page
	} {
		h := &hugeTags{tags: tt.tags}
		done := make(chan error, 1)
		go func() {
			_, err := (&Fetcher{GitHub: h}).Versioned(context.Background(), src, tt.used)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("tags %v, in use %s: the read did not return", tt.tags, tt.used)
		}
		if h.lookups > tt.max {
			t.Errorf("tags %v, in use %s: %d lookups by tag, want at most %d", tt.tags, tt.used, h.lookups, tt.max)
		}
	}
	// A read stops looking up tags once its context ends.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := &hugeTags{tags: []string{"v50.0.0"}}
	if _, err := (&Fetcher{GitHub: h}).Versioned(ctx, src, "v1"); err != nil {
		t.Fatal(err)
	}
	if h.lookups != 0 {
		t.Errorf("%d lookups after the context ended", h.lookups)
	}
}

// renamedBranch plays a repo whose master branch became main: GitHub finds
// no commit for master, and the default branch has the file.
type renamedBranch struct{ fakeGitHub }

func (renamedBranch) File(_ context.Context, owner, repo, path, ref string) (string, error) {
	if ref == "master" {
		return "", &gateway.StatusError{Provider: "github", Path: "/repos/django/asgiref/contents/" + path, Status: http.StatusNotFound,
			Body: `{"message":"No commit found for the ref master","status":"404"}`}
	}
	return "3.8.1 (2024-03-22)\n------------------\n\n* Removed support for Python 3.7.\n\n3.8.0 (2024-03-20)\n------------------\n\n* Older.\n", nil
}

func TestVersionedChangelogOnARenamedBranch(t *testing.T) {
	src := model.Source{URL: "https://github.com/django/asgiref/blob/master/CHANGELOG.txt", Kind: "changelog"}
	got, err := (&Fetcher{GitHub: renamedBranch{}}).Versioned(context.Background(), src, "3.8.0")
	if err != nil {
		t.Fatal(err)
	}
	if versions(got) != "3.8.1" {
		t.Errorf("entries = %q", versions(got))
	}
}

func TestVersionedChangelog(t *testing.T) {
	f := &Fetcher{GitHub: fakeGitHub{files: map[string]string{"CHANGES.rst": "Version 3.1.4\n-------------\n\n-   Fix a security issue with xmlattr.\n\nVersion 3.1.2\n-------------\n\n-   Old.\n"}}}
	src := model.Source{URL: "https://github.com/pallets/jinja/blob/main/CHANGES.rst", Kind: "changelog"}
	got, err := f.Versioned(context.Background(), src, "3.1.2")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Version != "3.1.4" || got[0].URL != src.URL {
		t.Errorf("entries = %+v", got)
	}
	if _, err := f.Versioned(context.Background(), model.Source{URL: "https://example.com/changes"}, ""); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a non-GitHub source: err = %v", err)
	}
}

func TestHTMLText(t *testing.T) {
	in := `<html><head><title>x</title><style>p{}</style></head><body><nav>menu</nav>
<h2>Deprecations</h2><p>On <b>2024-09-13</b>, <code>gpt-3.5-turbo-0613</code> shuts&nbsp;down.</p>
<ul><li>First</li><li>Second</li></ul><table><tr><td>a</td><td>b</td></tr></table><script>alert(1)</script></body></html>`
	got := HTMLText(in)
	want := "## Deprecations\nOn 2024-09-13, gpt-3.5-turbo-0613 shuts down.\n\n- First\n- Second\na | b |"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

type fakePages struct{ text string }

func (f fakePages) Contents(context.Context, string) (string, string, error) { return "", f.text, nil }

func TestPageFallsBackToTheReader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html><body><div id=root></div></body></html>")
	}))
	defer srv.Close()
	rendered := strings.Repeat("gpt-3.5-turbo-0613 shuts down on 2024-09-13. ", 20)
	f := &Fetcher{Web: &Web{HTTP: srv.Client()}, Pages: fakePages{text: rendered}}
	got, err := f.Page(context.Background(), srv.URL)
	if err != nil || got != rendered {
		t.Errorf("page = %q, err %v", got, err)
	}
	f.Pages = nil
	if got, _ := f.Page(context.Background(), srv.URL); got != "" {
		t.Errorf("without a reader, the empty page stays empty: %q", got)
	}
}

// linkedDocs plays a repo whose release links discussions and guides that
// differ in who wrote them and at which ref they stand.
type linkedDocs struct{ fakeGitHub }

func (linkedDocs) Releases(_ context.Context, owner, repo string, n int) ([]github.Release, error) {
	body := "Breaking changes are explained in https://github.com/up/lib/discussions/1 and https://github.com/up/lib/discussions/2, " +
		"and in https://github.com/up/lib/blob/main/MIGRATING.md, https://github.com/up/lib/blob/v2.0.0/UPGRADE.md, " +
		"https://github.com/up/lib/blob/0123456789abcdef0123456789abcdef01234567/NOTES.md and https://github.com/up/lib/blob/feature-x/DRAFT.md."
	return []github.Release{{Tag: "v2.0.0", Body: body, URL: "https://github.com/up/lib/releases/tag/v2.0.0"}}, nil
}

func (linkedDocs) ReleaseByTag(_ context.Context, owner, repo, tag string) (github.Release, error) {
	if tag == "v2.0.0" {
		return github.Release{Tag: tag}, nil
	}
	return github.Release{}, errors.New("404")
}

func (linkedDocs) Discussion(_ context.Context, owner, repo string, n int) (github.Discussion, error) {
	if n == 1 {
		return github.Discussion{Title: "Anyone's post", Body: "Upgrade notes from a stranger.", AuthorAssociation: "NONE"}, nil
	}
	return github.Discussion{Title: "The maintainers' guide", Body: "Upgrade notes from the project.", AuthorAssociation: "OWNER"}, nil
}

func (linkedDocs) File(_ context.Context, owner, repo, path, ref string) (string, error) {
	return "# " + path + " at " + ref, nil
}

// Only the project's own word is read with an entry: discussions its
// maintainers opened, and guides at its default branch or a release's tag.
func TestVersionedFollowsOnlyWhatTheProjectPublished(t *testing.T) {
	src := model.Source{URL: "https://github.com/up/lib/releases", Kind: "releases"}
	got, err := (&Fetcher{GitHub: linkedDocs{}}).Versioned(context.Background(), src, "1.0.0")
	if err != nil || len(got) != 1 {
		t.Fatalf("entries %d, %v", len(got), err)
	}
	var urls []string
	for _, d := range got[0].Docs[1:] {
		urls = append(urls, d.URL)
	}
	want := "https://github.com/up/lib/discussions/2 https://github.com/up/lib/blob/main/MIGRATING.md https://github.com/up/lib/blob/v2.0.0/UPGRADE.md"
	if strings.Join(urls, " ") != want {
		t.Errorf("followed:\n %s\nwant:\n %s", strings.Join(urls, "\n "), want)
	}
}
