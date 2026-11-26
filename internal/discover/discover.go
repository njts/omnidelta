// Package discover finds each dependency's official sources of changes:
// its registry's metadata first (npm, PyPI, the Go module path) and the
// GitHub repo it names, then endoflife.date and a short list of known
// official pages for runtimes, services and platforms, and a web search
// when one is connected and nothing else turned up. The decider judges
// every candidate; only official sources are watched.
package discover

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/egress"
	"github.com/njts/omnidelta/internal/model"
)

// RepoAPI is the part of the GitHub API discovery uses.
type RepoAPI interface {
	RootFiles(ctx context.Context, owner, repo string) (branch string, files []string, err error)
	HasReleases(ctx context.Context, owner, repo string) (bool, error)
}

// Hit is one web search result.
type Hit struct {
	URL   string
	Title string
}

// Searcher searches the web. It is nil when no search connector exists.
type Searcher interface {
	Search(ctx context.Context, query string, n int) ([]Hit, error)
}

// Finder finds sources for one dependency at a time.
type Finder struct {
	HTTP         *http.Client // registries and endoflife.date, called directly
	NPM          string       // registry base URLs, replaceable in tests
	PyPI         string
	Repos        RepoAPI  // nil: repos are not checked
	Search       Searcher // nil: no web search
	Decider      decide.Decider
	Thresholds   decide.Thresholds
	ThresholdsOf func() decide.Thresholds // the thresholds as the settings have them now; Thresholds when nil
}

// NewFinder returns a finder for the public registries.
func NewFinder(repos RepoAPI, search Searcher, d decide.Decider) *Finder {
	return &Finder{
		HTTP: egress.Client(20 * time.Second), // registry links and vanity hosts choose where it goes
		NPM:  "https://registry.npmjs.org", PyPI: "https://pypi.org",
		Repos: repos, Search: search, Decider: d, Thresholds: decide.DefaultThresholds,
	}
}

// Result is what was found for one dependency.
type Result struct {
	Coverage model.Coverage
	Note     string         // why nothing was found
	Sources  []model.Source // every judged candidate, rejected ones included
}

const maxCandidates = 8

// candidate is a possible source before it is judged.
type candidate struct {
	url, kind, title, foundBy string
}

// Discover finds and judges the sources for it.
func (f *Finder) Discover(ctx context.Context, it model.StackItem) (Result, error) {
	if it.Ecosystem == "env" {
		return Result{Coverage: model.CoverageNotFound,
			Note: "Omnidelta does not know which service this variable belongs to. Add the service by name to watch it."}, nil
	}
	cands, links := f.candidates(ctx, it)
	foundBySearch := false
	if len(cands) == 0 && f.Search != nil {
		cands = f.searchCandidates(ctx, it)
		foundBySearch = len(cands) > 0
	}
	cands = dedupe(cands)
	if len(cands) == 0 {
		return Result{Coverage: model.CoverageNotFound, Note: notFoundNote(it, f.Search != nil)}, nil
	}

	dep := decide.Dependency{Kind: string(it.Kind), Ecosystem: it.Ecosystem, Name: it.Name, Label: it.Label, Version: it.Version, Links: links}
	asks := make([]decide.Candidate, len(cands))
	for i, c := range cands {
		asks[i] = decide.Candidate{ID: fmt.Sprintf("c%d", i+1), URL: c.url, Title: c.title, FoundBy: c.foundBy}
	}
	answers, err := f.Decider.OfficialSources(ctx, dep, asks)
	if err != nil {
		return Result{}, err
	}
	res := Result{Coverage: model.CoverageNotFound}
	places := boundPlaces(it, links)
	held := false
	for i, c := range cands {
		a, ok := answers[asks[i].ID]
		if !ok {
			return Result{}, fmt.Errorf("the decider gave no answer for %s", c.url)
		}
		th := f.Thresholds
		if f.ThresholdsOf != nil {
			th = f.ThresholdsOf()
		}
		status := th.Official(a.P)
		// A web search can return anyone's page. One it found is watched
		// only where the code ties the dependency's pages to it; anywhere
		// else it stays unsure, for the owner to say.
		if c.foundBy == foundBySearchLabel && status == model.SourceStatusOfficial && !inPlace(c.url, places) {
			status, held = model.SourceStatusUnsure, true
		}
		res.Sources = append(res.Sources, model.Source{URL: c.url, Kind: c.kind, Title: c.title, FoundBy: c.foundBy,
			Status: status, Probability: a.P, DecidedBy: a.Model})
		switch {
		case status == model.SourceStatusOfficial:
			res.Coverage = model.CoverageWatched
		case status == model.SourceStatusUnsure && res.Coverage == model.CoverageNotFound:
			res.Coverage = model.CoverageUnsure
		}
	}
	if held && res.Coverage == model.CoverageUnsure {
		res.Note = "A web search found a page that may be official, on a site Omnidelta cannot tie to " + labelOf(it) +
			". It is watched once you say it is official."
	}
	if res.Coverage == model.CoverageNotFound {
		res.Note = "Every page found was judged not to be an official source."
		if foundBySearch {
			res.Note = "A web search found pages, but none was judged to be an official source."
		}
	}
	return res, nil
}

func (f *Finder) candidates(ctx context.Context, it model.StackItem) ([]candidate, map[string]string) {
	var cands []candidate
	links := map[string]string{}
	switch it.Kind {
	case model.ItemKindLibrary:
		switch it.Ecosystem {
		case "npm":
			links = f.npmLinks(ctx, it.Name)
		case "PyPI":
			links = f.pypiLinks(ctx, it.Name, it.Version)
		case "Go":
			links = f.goLinks(ctx, it.Name)
		}
		cands = append(cands, linkCandidates(links, it.Ecosystem)...)
		if owner, repo, ok := repoFromLinks(links); ok {
			cands = append(cands, f.repoCandidates(ctx, owner, repo, it.Ecosystem+" "+linkLabel(it.Ecosystem))...)
		}
	case model.ItemKindAction:
		if owner, repo, ok := strings.Cut(it.Name, "/"); ok {
			cands = append(cands, f.repoCandidates(ctx, owner, repo, "the action's repository")...)
		}
	}
	for _, k := range known[it.DepKey()] {
		cands = append(cands, candidate{url: k.url, kind: k.kind, title: k.title, foundBy: "known official source"})
	}
	if it.Kind == model.ItemKindAction && strings.HasPrefix(it.Name, "actions/") {
		cands = append(cands, githubChangelog)
	}
	for _, r := range knownRepos[it.DepKey()] {
		owner, repo, _ := strings.Cut(r, "/")
		cands = append(cands, f.repoCandidates(ctx, owner, repo, "known official repository")...)
	}
	return cands, links
}

func linkLabel(ecosystem string) string {
	if ecosystem == "Go" {
		return "module path"
	}
	return "registry metadata"
}

func dedupe(cands []candidate) []candidate {
	seen := map[string]bool{}
	var out []candidate
	for _, c := range cands {
		key := strings.TrimSuffix(strings.ToLower(c.url), "/")
		if c.url == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) == maxCandidates {
			break
		}
	}
	return out
}

func notFoundNote(it model.StackItem, searched bool) string {
	switch {
	case it.Kind == model.ItemKindLibrary && it.Ecosystem == "Go":
		return "The module's repo publishes no releases or changelog. Security advisories are still checked."
	case it.Kind == model.ItemKindLibrary:
		return "The registry lists no changelog, and the repo publishes no releases. Security advisories are still checked."
	case searched:
		return "No official source was found, including by web search."
	}
	return "No official source is known, and no web search is connected."
}
