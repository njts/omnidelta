// Package fetch reads a source and returns its entries: GitHub releases,
// changelog versions, or the text of a page. Release notes that only point
// to a migration guide or discussion in the same repo are followed there,
// so the entry carries the text that actually describes the change.
//
// Everything fetched is untrusted data. It is passed on as text to be read,
// never as instructions.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
)

// Entry is one announcement: a release, a changelog version, or the text of
// a page.
type Entry struct {
	ID        string    `json:"id"`    // the release tag, changelog version or page digest
	Title     string    `json:"title"` // as the source titles it
	URL       string    `json:"url"`   // the entry's own page
	Version   string    `json:"version,omitempty"`
	Published time.Time `json:"published,omitzero"`
	Docs      []Doc     `json:"docs"` // the entry's text, then the pages in the same repo it points to
}

// Doc is one piece of an entry's text with where it was read.
type Doc struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

// Text is every document of the entry, each under its address.
func (e Entry) Text() string {
	var b strings.Builder
	for _, d := range e.Docs {
		fmt.Fprintf(&b, "=== %s ===\n%s\n\n", d.URL, d.Text)
	}
	return b.String()
}

// GitHub is the part of the GitHub API fetching uses.
type GitHub interface {
	Releases(ctx context.Context, owner, repo string, n int) ([]github.Release, error)
	ReleaseByTag(ctx context.Context, owner, repo, tag string) (github.Release, error)
	Repo(ctx context.Context, owner, repo string) (github.Repo, error)
	File(ctx context.Context, owner, repo, path, ref string) (string, error)
	Discussion(ctx context.Context, owner, repo string, number int) (github.Discussion, error)
}

// PageReader returns a web page's text as a crawler renders it. It reads
// pages that need JavaScript, where a plain fetch gets nothing useful.
type PageReader interface {
	Contents(ctx context.Context, url string) (title, text string, err error)
}

// Fetcher reads sources.
type Fetcher struct {
	GitHub GitHub     // nil: GitHub sources cannot be read
	Pages  PageReader // nil: pages are fetched directly only
	Web    *Web
}

// Limits on what one entry carries.
const (
	maxEntries   = 8         // entries kept from one versioned source on a first read
	maxDocBytes  = 60 << 10  // bytes of one document
	maxPageBytes = 200 << 10 // bytes of a page's text
	maxLinked    = 3         // linked documents followed per entry
)

// ErrUnsupported means the source's kind or address cannot be read.
var ErrUnsupported = errors.New("this kind of source cannot be read yet")

var (
	repoURLRE = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9-]+)/([A-Za-z0-9._-]+)/(releases|blob/([^/]+)/(.+))/?$`)
)

// Versioned reads a source whose entries carry versions: GitHub releases or
// a changelog file. used is the oldest version in use; only entries newer
// than it are kept, the most telling first.
func (f *Fetcher) Versioned(ctx context.Context, src model.Source, used string) ([]Entry, error) {
	mm := repoURLRE.FindStringSubmatch(src.URL)
	if mm == nil || f.GitHub == nil {
		return nil, ErrUnsupported
	}
	owner, repo := mm[1], mm[2]
	var entries []Entry
	var err error
	if mm[3] == "releases" {
		entries, err = f.releases(ctx, owner, repo, used)
	} else {
		entries, err = f.changelog(ctx, owner, repo, mm[4], mm[5], src.URL)
	}
	if err != nil {
		return nil, err
	}
	entries = Select(entries, used, maxEntries)
	for i := range entries {
		f.followLinks(ctx, owner, repo, &entries[i])
	}
	return entries, nil
}

// maxMajors is how many major versions after the one in use are looked up
// by tag on one read; each costs a call or two through the connector.
const maxMajors = 10

func (f *Fetcher) releases(ctx context.Context, owner, repo, used string) ([]Entry, error) {
	rels, err := f.GitHub.Releases(ctx, owner, repo, 100)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	latest := -1
	for _, r := range rels {
		have[r.Tag] = true
		if v, ok := ParseVersion(r.Tag); ok && v.Major > latest {
			latest = v.Major
		}
	}
	// The first release of each major version since the one in use is where
	// breaking changes are announced; older ones fall off the first page.
	// Tags are upstream's to choose, so at most maxMajors are looked up,
	// counted so that no version number, however large, can overflow, and
	// none once ctx ends.
	if u, ok := ParseVersion(used); ok && latest > u.Major {
		for i := 1; i <= min(latest-u.Major, maxMajors) && ctx.Err() == nil; i++ {
			m := u.Major + i
			for _, tag := range []string{fmt.Sprintf("v%d.0.0", m), fmt.Sprintf("%d.0.0", m)} {
				if have[tag] {
					break
				}
				if r, err := f.GitHub.ReleaseByTag(ctx, owner, repo, tag); err == nil {
					rels = append(rels, r)
					have[tag] = true
					break
				}
			}
		}
	}
	var out []Entry
	for _, r := range rels {
		if r.Draft || r.Prerelease {
			continue
		}
		title := r.Name
		if title == "" {
			title = r.Tag
		}
		out = append(out, Entry{ID: r.Tag, Title: title, URL: r.URL, Version: strings.TrimPrefix(r.Tag, "v"), Published: r.PublishedAt,
			Docs: []Doc{{URL: r.URL, Text: clip(r.Body, maxDocBytes)}}})
	}
	return out, nil
}

func (f *Fetcher) changelog(ctx context.Context, owner, repo, ref, path, fileURL string) ([]Entry, error) {
	text, err := f.GitHub.File(ctx, owner, repo, path, ref)
	if ref != "" && github.MissingRef(err) {
		// The source names a branch since renamed, as master often was: the
		// file is read from the default branch instead.
		text, err = f.GitHub.File(ctx, owner, repo, path, "")
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, s := range ParseChangelog(text) {
		out = append(out, Entry{ID: s.Version, Title: s.Heading, URL: fileURL, Version: s.Version, Published: s.Date,
			Docs: []Doc{{URL: fileURL, Text: clip(s.Text, maxDocBytes)}}})
	}
	return out, nil
}

var (
	discussionRE = regexp.MustCompile(`https://github\.com/([A-Za-z0-9-]+)/([A-Za-z0-9._-]+)/discussions/(\d+)`)
	repoDocRE    = regexp.MustCompile(`https://github\.com/([A-Za-z0-9-]+)/([A-Za-z0-9._-]+)/blob/([^/\s)]+)/([^\s)#?]+\.md)`)
)

// followLinks adds the discussions and Markdown guides in the same repo that
// the entry points to, two levels deep at most. Links elsewhere are left
// alone: only the project's own pages are its official word. So are a
// discussion its maintainers did not open, and a guide at a ref the project
// did not publish.
func (f *Fetcher) followLinks(ctx context.Context, owner, repo string, e *Entry) {
	refs := map[string]bool{}
	seen := map[string]bool{}
	for _, d := range e.Docs {
		seen[d.URL] = true
	}
	queue := []string{e.Docs[0].Text}
	for depth := 0; depth < 2 && len(queue) > 0; depth++ {
		var next []string
		for _, text := range queue {
			for _, link := range sameRepoLinks(text, owner, repo) {
				if seen[link] || len(e.Docs) > maxLinked {
					continue
				}
				seen[link] = true
				doc, ok := f.readLink(ctx, owner, repo, link, refs)
				if !ok {
					continue
				}
				e.Docs = append(e.Docs, doc)
				next = append(next, doc.Text)
			}
		}
		queue = next
	}
}

func sameRepoLinks(text, owner, repo string) []string {
	var out []string
	for _, mm := range discussionRE.FindAllStringSubmatch(text, -1) {
		if strings.EqualFold(mm[1], owner) && strings.EqualFold(mm[2], repo) {
			out = append(out, mm[0])
		}
	}
	for _, mm := range repoDocRE.FindAllStringSubmatch(text, -1) {
		if strings.EqualFold(mm[1], owner) && strings.EqualFold(mm[2], repo) {
			out = append(out, mm[0])
		}
	}
	return out
}

func (f *Fetcher) readLink(ctx context.Context, owner, repo, link string, refs map[string]bool) (Doc, bool) {
	if mm := discussionRE.FindStringSubmatch(link); mm != nil {
		n, _ := strconv.Atoi(mm[3])
		d, err := f.GitHub.Discussion(ctx, owner, repo, n)
		if err != nil || !d.ByMaintainer() {
			return Doc{}, false
		}
		return Doc{URL: link, Text: clip("# "+d.Title+"\n\n"+d.Body, maxDocBytes)}, true
	}
	if mm := repoDocRE.FindStringSubmatch(link); mm != nil {
		path, err := url.PathUnescape(mm[4])
		if err != nil || !f.publishedRef(ctx, owner, repo, mm[3], refs) {
			return Doc{}, false
		}
		text, err := f.GitHub.File(ctx, owner, repo, path, mm[3])
		if err != nil {
			return Doc{}, false
		}
		return Doc{URL: link, Text: clip(text, maxDocBytes)}, true
	}
	return Doc{}, false
}

// publishedRef reports whether ref is the repo's default branch or a
// release's tag: what the project published, not a commit anyone could
// push to a fork or a pull request and link to. Answers are kept in known.
func (f *Fetcher) publishedRef(ctx context.Context, owner, repo, ref string, known map[string]bool) bool {
	if ok, asked := known[ref]; asked {
		return ok
	}
	ok := false
	if r, err := f.GitHub.Repo(ctx, owner, repo); err == nil && r.DefaultBranch == ref {
		ok = true
	} else if _, err := f.GitHub.ReleaseByTag(ctx, owner, repo, ref); err == nil {
		ok = true
	}
	known[ref] = ok
	return ok
}

// clip cuts s to at most n bytes, on a line boundary when it can.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	if i := strings.LastIndexByte(s, '\n'); i > n/2 {
		s = s[:i]
	}
	return strings.ToValidUTF8(s, "") + "\n[cut]"
}
