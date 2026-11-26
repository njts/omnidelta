// Package watch reads the official sources of a workspace's confirmed
// dependencies: it fetches the sources that are due, keeps what is new
// since the last read, and has the reader list the changes in it.
package watch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/diff"
	"github.com/njts/omnidelta/internal/extract"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/objstore"
	"github.com/njts/omnidelta/internal/store"
)

// Watcher reads sources and their new entries.
type Watcher struct {
	Store   *store.Store
	Fetch   *fetch.Fetcher
	Reader  *extract.Reader // nil: entries are kept but not read
	Objects objstore.Store
	Log     *slog.Logger
	Every   time.Duration // how often a source is read; 20 hours when zero

	// Judging changes: the decider, its thresholds, where a workspace's
	// code is on disk, and who hears of new cards. Without a decider no
	// cards are made.
	Decider      decide.Decider
	Thresholds   decide.Thresholds
	ThresholdsOf func() decide.Thresholds // the thresholds as the settings have them now; Thresholds when nil
	RepoDir      func(ws model.Workspace) string
	OnCard       func(model.Card)

	// Records that need no reading: known vulnerabilities in the libraries
	// in use, and end-of-life dates of runtimes and images. Either may be
	// nil.
	Vulns      Advisories
	Lifecycles Lifecycles

	// Code found by meaning, when Pinecone is connected: Meaning keeps
	// each app's code in the index and searches it, and MeaningOn says
	// whether the settings have it on. Without it, changes are found in the
	// code by the names and versions they give.
	Meaning   MeaningFinder
	MeaningOn func() bool
}

// Report counts what one check did.
type Report struct {
	Sources, Fetched, Failed, NewEntries, Read, Skipped, Changes, Dropped int
	Judged, Matched, Cards                                                int
	Searched, ByMeaning                                                   int // changes searched for by meaning, and found so
}

// dep is a dependency the workspace watches.
type dep struct {
	item    model.StackItem
	version string // the oldest version in use
	urls    []string
}

// source is an official source and the dependencies it serves.
type source struct {
	model.Source
	deps []*dep
}

// Check fetches the due sources of a workspace's confirmed dependencies and
// reads their new entries.
func (w *Watcher) Check(ctx context.Context, workspaceID int64) (Report, error) {
	var rep Report
	sources, err := w.sources(ctx, workspaceID)
	if err != nil {
		return rep, err
	}
	rep.Sources = len(sources)
	every := w.Every
	if every == 0 {
		every = 20 * time.Hour
	}

	var mu sync.Mutex
	parallel(ctx, 4, sources, func(s *source) {
		last, seen, err := w.Store.LastFetch(ctx, s.URL)
		if err != nil {
			w.Log.Error("watch: read fetch state", "url", s.URL, "err", err)
			return
		}
		wait := every
		if seen && !last.OK {
			wait = time.Hour // retry failures sooner
		}
		if seen && time.Since(last.FetchedAt) < wait {
			return
		}
		added, err := w.fetch(ctx, s, last)
		mu.Lock()
		defer mu.Unlock()
		rep.Fetched++
		rep.NewEntries += added
		if err != nil {
			rep.Failed++
			w.Log.Warn("watch: fetch failed", "url", s.URL, "err", err)
			w.Store.SaveFetch(context.WithoutCancel(ctx), store.Fetch{URL: s.URL, OK: false, Error: err.Error()})
		}
	})

	if w.Reader == nil {
		w.judge(ctx, workspaceID, sources, &rep)
		return rep, nil
	}
	byURL := map[string]*source{}
	var urls []string
	for _, s := range sources {
		byURL[s.URL] = s
		urls = append(urls, s.URL)
	}
	entries, err := w.Store.NewEntries(ctx, urls)
	if err != nil {
		return rep, err
	}
	entries, skipped := w.dedupe(ctx, entries, byURL)
	rep.Skipped += skipped
	parallel(ctx, 3, entries, func(e store.Entry) {
		s := byURL[e.SourceURL]
		d := s.deps[0]
		res, err := w.Reader.Read(ctx, extract.Subject{Kind: string(d.item.Kind), Ecosystem: d.item.Ecosystem, Name: d.item.Name, Version: d.version}, toFetch(e))
		if err != nil {
			w.Log.Warn("watch: read failed", "entry", e.URL, "err", err)
			w.Store.MarkEntry(context.WithoutCancel(ctx), e.ID, "failed", err.Error())
			return
		}
		changes := make([]store.Change, 0, len(res.Items))
		for _, it := range res.Items {
			c := store.Change{Kind: it.Kind, Title: it.Title, Summary: it.Summary, Quote: it.Quote, QuoteURL: it.QuoteURL,
				Versions: it.Versions, Symbols: it.Symbols}
			if t, err := time.Parse("2006-01-02", it.Deadline); err == nil {
				c.Deadline = &t
			}
			changes = append(changes, c)
		}
		if err := w.Store.SaveRead(ctx, e.ID, changes, res.Model, res.Dropped); err != nil {
			w.Log.Error("watch: save read", "entry", e.URL, "err", err)
			return
		}
		mu.Lock()
		rep.Read++
		rep.Changes += len(changes)
		rep.Dropped += res.Dropped
		mu.Unlock()
	})
	w.judge(ctx, workspaceID, sources, &rep)
	return rep, nil
}

func (w *Watcher) judge(ctx context.Context, workspaceID int64, sources []*source, rep *Report) {
	ws, err := w.Store.Workspace(ctx, workspaceID)
	if err != nil {
		w.Log.Error("triage: read workspace", "err", err)
		return
	}
	w.triage(ctx, ws, sources, rep)
}

// dedupe keeps one entry per dependency and version: a release and the
// changelog section for the same version say the same thing, so only the
// copy with the most text is read, and none if the version was read before.
func (w *Watcher) dedupe(ctx context.Context, entries []store.Entry, byURL map[string]*source) ([]store.Entry, int) {
	best := map[string]int{} // dependency and version → index into keep
	var keep []store.Entry
	skipped := 0
	skip := func(e store.Entry, why string) {
		w.Store.MarkEntry(ctx, e.ID, "skipped", why)
		skipped++
	}
	for _, e := range entries {
		s := byURL[e.SourceURL]
		if e.Version == "" {
			keep = append(keep, e)
			continue
		}
		if done, _ := w.Store.VersionRead(ctx, siblingURLs(s, e.SourceURL), e.Version); done {
			skip(e, "this version was already read from another source")
			continue
		}
		key := s.deps[0].item.DepKey() + "|" + e.Version
		i, seen := best[key]
		if !seen {
			best[key] = len(keep)
			keep = append(keep, e)
			continue
		}
		if textLen(e) > textLen(keep[i]) {
			skip(keep[i], "the same version is read from a fuller source")
			keep[i] = e
		} else {
			skip(e, "the same version is read from a fuller source")
		}
	}
	return keep, skipped
}

func textLen(e store.Entry) int {
	n := 0
	for _, d := range e.Docs {
		n += len(d.Text)
	}
	return n
}

// sources lists the official sources of the workspace's confirmed
// dependencies, each with the dependencies it serves.
func (w *Watcher) sources(ctx context.Context, workspaceID int64) ([]*source, error) {
	items, err := w.Store.StackItems(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	deps := map[string]*dep{}
	var keys []string
	for _, it := range items {
		if it.State != model.ItemStateConfirmed || !it.Direct {
			continue
		}
		d, ok := deps[it.DepKey()]
		if !ok {
			d = &dep{item: it, version: it.Version}
			deps[it.DepKey()] = d
			keys = append(keys, it.DepKey())
			continue
		}
		if older(it.Version, d.version) {
			d.version = it.Version
		}
	}
	found, err := w.Store.Discoveries(ctx, keys)
	if err != nil {
		return nil, err
	}
	byURL := map[string]*source{}
	for _, k := range keys {
		versioned := false
		for _, src := range found[k].Sources {
			versioned = versioned || src.Status == model.SourceStatusOfficial && (src.Kind == "releases" || src.Kind == "changelog")
		}
		for _, src := range found[k].Sources {
			if src.Status != model.SourceStatusOfficial {
				continue
			}
			// A library's docs page of changes renders the changelog it
			// already has as releases or a file: reading both doubles every
			// change.
			if versioned && src.Kind == "page" && deps[k].item.Kind == model.ItemKindLibrary {
				continue
			}
			s, ok := byURL[src.URL]
			if !ok {
				s = &source{Source: src}
				byURL[src.URL] = s
			}
			s.deps = append(s.deps, deps[k])
			deps[k].urls = append(deps[k].urls, src.URL)
		}
	}
	w.recordSources(deps, keys, byURL)
	out := make([]*source, 0, len(byURL))
	for _, s := range byURL {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out, nil
}

// older reports whether version a is older than b; unknown versions are not.
func older(a, b string) bool {
	va, oka := fetch.ParseVersion(a)
	vb, okb := fetch.ParseVersion(b)
	return oka && okb && va.Less(vb)
}

// siblingURLs are the other official sources of the dependencies a source
// serves, where the same version may already have been read.
func siblingURLs(s *source, self string) []string {
	var out []string
	for _, d := range s.deps {
		for _, u := range d.urls {
			if u != self {
				out = append(out, u)
			}
		}
	}
	return out
}

func (w *Watcher) fetch(ctx context.Context, s *source, last store.Fetch) (int, error) {
	switch s.Kind {
	case kindAdvisories:
		return w.fetchAdvisories(ctx, s)
	case kindEOL:
		return w.fetchEOL(ctx, s)
	case "releases", "changelog":
		used := ""
		for _, d := range s.deps {
			if used == "" || older(d.version, used) {
				used = d.version
			}
		}
		entries, err := w.Fetch.Versioned(ctx, s.Source, used)
		if errors.Is(err, fetch.ErrUnsupported) {
			return w.fetchPage(ctx, s, last)
		}
		if err != nil {
			return 0, err
		}
		stored := make([]store.Entry, 0, len(entries))
		for _, e := range entries {
			stored = append(stored, fromFetch(s.URL, e))
		}
		added, err := w.Store.AddEntries(ctx, stored)
		if err != nil {
			return 0, err
		}
		return added, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true, Entries: len(entries)})
	}
	return w.fetchPage(ctx, s, last)
}

// fetchPage reads a page and keeps what was added since the last read. The
// first read keeps the whole page, which is the backfill for pages.
func (w *Watcher) fetchPage(ctx context.Context, s *source, last store.Fetch) (int, error) {
	text, err := w.Fetch.Page(ctx, s.URL)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(text) == "" {
		return 0, fmt.Errorf("the page has no text")
	}
	prev := ""
	if last.SnapshotKey != "" {
		if b, err := w.Objects.Get(ctx, last.SnapshotKey); err == nil {
			prev = string(b)
		}
	}
	if prev == text {
		return 0, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true})
	}
	key := fmt.Sprintf("snapshots/%s/%s.txt", digest(s.URL)[:16], time.Now().UTC().Format("20060102T150405Z"))
	if err := w.Objects.Put(ctx, key, []byte(text)); err != nil {
		return 0, fmt.Errorf("keep snapshot: %w", err)
	}
	body, title := text, s.Title
	if prev != "" {
		hunks := diff.Added(prev, text)
		if len(hunks) == 0 {
			return 0, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true, SnapshotKey: key})
		}
		body = diff.Text(hunks)
		title = fmt.Sprintf("%s: %d new lines", s.Title, diff.AddedCount(hunks))
	}
	now := time.Now().UTC()
	e := store.Entry{SourceURL: s.URL, Key: "page@" + digest(body)[:12], Title: title, URL: s.URL, Published: &now,
		Docs: []store.Doc{{URL: s.URL, Text: body}}}
	added, err := w.Store.AddEntries(ctx, []store.Entry{e})
	if err != nil {
		return 0, err
	}
	return added, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true, SnapshotKey: key, Entries: 1})
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func fromFetch(sourceURL string, e fetch.Entry) store.Entry {
	out := store.Entry{SourceURL: sourceURL, Key: e.ID, Title: e.Title, URL: e.URL, Version: e.Version}
	if !e.Published.IsZero() {
		p := e.Published
		out.Published = &p
	}
	for _, d := range e.Docs {
		out.Docs = append(out.Docs, store.Doc{URL: d.URL, Text: d.Text})
	}
	return out
}

func toFetch(e store.Entry) fetch.Entry {
	out := fetch.Entry{ID: e.Key, Title: e.Title, URL: e.URL, Version: e.Version}
	if e.Published != nil {
		out.Published = *e.Published
	}
	for _, d := range e.Docs {
		out.Docs = append(out.Docs, fetch.Doc{URL: d.URL, Text: d.Text})
	}
	return out
}

// parallel runs fn over items with at most n at a time, stopping early when
// ctx ends.
func parallel[T any](ctx context.Context, n int, items []T, fn func(T)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, n)
	for _, it := range items {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			fn(it)
		}()
	}
	wg.Wait()
}
