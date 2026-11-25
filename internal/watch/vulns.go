package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/discover"
	"github.com/njts/omnidelta/internal/eol"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/vuln"
)

// Sources that need no reading: their records already say what changed.
const (
	kindAdvisories = "advisories" // a vulnerability database's advisories for one library
	kindEOL        = "eol"        // endoflife.date's dates for one product
)

// Advisories lists known vulnerabilities; *vuln.Client does.
type Advisories interface {
	Advisories(ctx context.Context, pkgs []vuln.Package) ([][]vuln.Advisory, error)
}

// Lifecycles finds end-of-life dates; *eol.Client does.
type Lifecycles interface {
	Release(ctx context.Context, product, version string) (eol.Release, bool, error)
}

// structured reports whether a source's changes come from records rather
// than from reading text.
func structured(s *source) bool { return s.Kind == kindAdvisories || s.Kind == kindEOL }

// recordSources adds, for each dependency, the sources that need no
// reading: OSV for a library in an ecosystem it covers, endoflife.date for
// a runtime or image it tracks.
func (w *Watcher) recordSources(deps map[string]*dep, keys []string, byURL map[string]*source) {
	for _, k := range keys {
		d := deps[k]
		v := cleanVersion(d.version)
		if v == "" {
			continue
		}
		if w.Vulns != nil && d.item.Kind == model.ItemKindLibrary {
			if eco := vuln.Ecosystem(d.item.Ecosystem); eco != "" {
				u := vuln.ListURL(vuln.Package{Ecosystem: eco, Name: d.item.Name})
				if _, ok := byURL[u]; !ok {
					byURL[u] = &source{Source: model.Source{URL: u, Kind: kindAdvisories, Title: "Advisories for " + d.item.Label,
						Status: model.SourceStatusOfficial}}
				}
				byURL[u].deps = append(byURL[u].deps, d)
				d.urls = append(d.urls, u)
			}
		}
		if w.Lifecycles != nil {
			if product := discover.EOLProduct(d.item); product != "" {
				u := eol.PageURL(product)
				s, ok := byURL[u]
				if !ok {
					s = &source{Source: model.Source{URL: u, Kind: kindEOL, Title: "End-of-life dates for " + product,
						Status: model.SourceStatusOfficial}}
					byURL[u] = s
				}
				if s.Kind == kindEOL {
					s.deps = append(s.deps, d)
					d.urls = append(d.urls, u)
				}
			}
		}
	}
}

// cleanVersion turns a pinned version or a simple range into a version.
func cleanVersion(v string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(v), "^~=<> "))
}

// fetchAdvisories stores each advisory that affects the library's version
// in use and was not seen before, as an entry already read.
func (w *Watcher) fetchAdvisories(ctx context.Context, s *source) (int, error) {
	d := s.deps[0]
	p := vuln.Package{Ecosystem: vuln.Ecosystem(d.item.Ecosystem), Name: d.item.Name, Version: cleanVersion(d.version)}
	res, err := w.Vulns.Advisories(ctx, []vuln.Package{p})
	if err != nil {
		return 0, err
	}
	known, err := w.Store.EntryKeys(ctx, s.URL)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, a := range res[0] {
		seen := known[a.ID]
		for _, id := range a.Aliases {
			seen = seen || known[id]
		}
		if seen {
			continue
		}
		e := store.Entry{SourceURL: s.URL, Key: a.ID, Title: a.Quote(), URL: a.URL, Docs: []store.Doc{{URL: a.URL, Text: a.Summary + "\n\n" + a.Details}}}
		if t, err := time.Parse("2006-01-02", a.Published); err == nil {
			e.Published = &t
		}
		ok, err := w.Store.AddReadEntry(ctx, e, []store.Change{advisoryChange(a, p)}, "osv")
		if err != nil {
			return added, err
		}
		if ok {
			added++
		}
	}
	return added, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true, Entries: len(res[0])})
}

// advisoryChange is an advisory as a change: its own summary is the quote.
func advisoryChange(a vuln.Advisory, p vuln.Package) store.Change {
	versions := "Affects " + p.Version
	if a.Fixed != "" {
		versions += "; fixed in " + a.Fixed
	}
	adv := a.Advisory
	return store.Change{Kind: model.KindSecurity, Title: a.Quote(), Summary: a.Lead(600), Quote: a.Quote(), QuoteURL: a.URL,
		Versions: versions, Symbols: a.Symbols, Advisory: &adv}
}

// eolHorizon is how far ahead an end of life becomes a change.
const eolHorizon = 365 * 24 * time.Hour

// fetchEOL stores the end of life of each release in use that has ended,
// or ends within a year, as an entry already read.
func (w *Watcher) fetchEOL(ctx context.Context, s *source) (int, error) {
	product := strings.TrimPrefix(s.URL, eol.PageURL(""))
	added, found := 0, 0
	seen := map[string]bool{}
	for _, d := range s.deps {
		rel, ok, err := w.Lifecycles.Release(ctx, product, cleanVersion(d.version))
		if err != nil {
			return added, err
		}
		if !ok || seen[rel.Name] {
			continue
		}
		seen[rel.Name] = true
		c, ok := eolChange(rel, time.Now())
		if !ok {
			continue
		}
		found++
		// The card links to the product's page; its quote, to the record
		// that holds the quote's exact text.
		e := store.Entry{SourceURL: s.URL, Key: "eol@" + rel.Name + "@" + rel.EOLFrom, Title: c.Title, URL: s.URL,
			Docs: []store.Doc{{URL: rel.RecordURL(), Text: rel.Raw}}}
		ok, err = w.Store.AddReadEntry(ctx, e, []store.Change{c}, "endoflife.date")
		if err != nil {
			return added, err
		}
		if ok {
			added++
		}
	}
	return added, w.Store.SaveFetch(ctx, store.Fetch{URL: s.URL, OK: true, Entries: found})
}

// eolChange is a release's end of life as a change, when it has ended or
// ends within a year. The quote is the part of endoflife.date's record that
// gives the date, exactly as it is published.
func eolChange(r eol.Release, now time.Time) (store.Change, bool) {
	t, ok := r.EOLDate()
	quote := r.Quote()
	if !ok || quote == "" || !r.IsEOL && t.Sub(now) > eolHorizon {
		return store.Change{}, false
	}
	label := r.ProductLabel
	if label == "" {
		label = r.Product
	}
	title := fmt.Sprintf("%s %s reaches its end of life on %s", label, r.Name, r.EOLFrom)
	if r.IsEOL || !t.After(now) {
		title = fmt.Sprintf("%s %s reached its end of life on %s", label, r.Name, r.EOLFrom)
	}
	summary := ""
	if r.Latest != "" {
		summary = fmt.Sprintf("The newest %s %s release is %s.", label, r.Name, r.Latest)
	}
	return store.Change{Kind: model.KindEndOfLife, Title: title, Summary: summary, Quote: quote, QuoteURL: r.RecordURL(),
		Deadline: &t, Versions: r.Name}, true
}

// eolFamily names what an end-of-life card is about, so a product's end of
// life makes one card however many sources announce it: the endoflife.date
// product for runtimes and images, the dependency otherwise.
func eolFamily(it model.StackItem) string {
	if p := discover.EOLProduct(it); p != "" {
		return "eol:" + p
	}
	return it.DepKey()
}

// advisoryHit is one advisory with what the search of the code found.
type advisoryHit struct {
	c      store.Change
	hits   []model.Evidence
	code   []decide.CodeLine
	search string
}

// advisoryCase makes one upgrade card from the advisories that affect a
// library: up to the version that fixes them all.
func advisoryCase(fs []candidate) cardCase {
	d := fs[0].dep
	cc := cardCase{dep: d, kind: model.KindSecurity, kase: fs[0].m.Case}
	cc.source = vuln.ListURL(vuln.Package{Ecosystem: vuln.Ecosystem(d.item.Ecosystem), Name: d.item.Name})
	for _, f := range fs {
		cc.changes = append(cc.changes, f.c)
		h := advisoryHit{c: f.c, code: f.m.Code, search: f.m.Search}
		for _, e := range f.m.evidence {
			if e.File != "" && e.Snippet != "" && len(f.m.Code) > 0 {
				h.hits = append(h.hits, e)
			}
		}
		cc.advisories = append(cc.advisories, h)
	}
	cc.target = upgradeTarget(cc.advisories)
	cc.kase.Code = nil
	cc.kase.Search = ""
	return cc
}

// upgradeTarget is the lowest version that fixes every advisory with a
// known fix.
func upgradeTarget(as []advisoryHit) string {
	target, tv := "", fetch.Version{}
	for _, a := range as {
		if a.c.Advisory == nil || a.c.Advisory.Fixed == "" {
			continue
		}
		if v, ok := fetch.ParseVersion(a.c.Advisory.Fixed); ok && (target == "" || tv.Less(v)) {
			target, tv = strings.TrimPrefix(a.c.Advisory.Fixed, "v"), v
		}
	}
	return target
}

// reach asks whether the code reaches each advisory, then words the card
// from the answers: the title counts what the code reaches, the evidence
// leads with the lines that reach it, and the verdict question is given
// every answer.
func (w *Watcher) reach(ctx context.Context, cc *cardCase, th decide.Thresholds) error {
	rc := decide.ReachCase{Dependency: cc.kase.Dependency, InUse: cc.kase.InUse, Advisories: map[string]decide.CaseAdvisory{}}
	keys := make([]string, len(cc.advisories))
	for i, a := range cc.advisories {
		keys[i] = fmt.Sprintf("a%d", i+1)
		adv := a.c.Advisory
		ca := decide.CaseAdvisory{ID: adv.ID, Summary: adv.Summary, Details: a.c.Summary, Severity: string(adv.Severity),
			Fixed: adv.Fixed, Symbols: a.c.Symbols, Code: a.code, Search: a.search}
		if ca.Search == "" {
			ca.Search = "The advisory names no function, method or option to search the code for."
		}
		rc.Advisories[keys[i]] = ca
	}
	answers, err := w.Decider.Reachability(ctx, rc)
	if err != nil {
		return err
	}
	cc.findings = nil
	cc.kase.Advisories = nil
	for i, a := range cc.advisories {
		ch := answers[keys[i]]
		reach := model.Reach(th.Reach(ch))
		adv := a.c.Advisory
		cc.findings = append(cc.findings, model.Finding{ID: adv.ID, Aliases: adv.Aliases, Summary: adv.Summary, Severity: adv.Severity,
			Fixed: adv.Fixed, URL: adv.URL, Reach: reach, ReachP: ch.P, Search: rc.Advisories[keys[i]].Search, Evidence: a.hits, DecidedBy: ch.Model})
		ca := rc.Advisories[keys[i]]
		ca.Reach, ca.ReachP = string(reach), ch.P
		cc.kase.Advisories = append(cc.kase.Advisories, ca)
	}
	sort.SliceStable(cc.findings, func(i, j int) bool {
		ri, rj := reachRank(cc.findings[i].Reach), reachRank(cc.findings[j].Reach)
		if ri != rj {
			return ri < rj
		}
		return model.SeverityRank(cc.findings[i].Severity) > model.SeverityRank(cc.findings[j].Severity)
	})
	cc.wordAdvisories()
	return nil
}

func reachRank(r model.Reach) int {
	switch r {
	case model.ReachReachable:
		return 0
	case model.ReachUnclear:
		return 1
	}
	return 2
}

// wordAdvisories sets a security card's title, summary, severity, evidence
// and verdict case from its judged findings.
func (cc *cardCase) wordAdvisories() {
	d := cc.dep
	var reachable, unclear, unreached []model.Finding
	for _, f := range cc.findings {
		switch f.Reach {
		case model.ReachReachable:
			reachable = append(reachable, f)
		case model.ReachUnclear:
			unclear = append(unclear, f)
		default:
			unreached = append(unreached, f)
		}
	}
	n := len(cc.findings)
	count := plural(n, "advisory", "advisories")
	switch {
	case len(reachable) > 0:
		count += fmt.Sprintf(", %d reachable", len(reachable))
	case len(unclear) > 0:
		count += fmt.Sprintf(", %d unclear", len(unclear))
	default:
		count += ", none reachable"
	}
	if cc.target != "" {
		cc.title = fmt.Sprintf("Upgrade %s from %s to %s: %s", d.item.Label, d.version, cc.target, count)
	} else {
		cc.title = fmt.Sprintf("Upgrade %s from %s: %s", d.item.Label, d.version, count)
	}

	var parts []string
	if len(reachable) > 0 {
		var ids []string
		for _, f := range reachable {
			id := f.ID
			if len(f.Evidence) > 0 {
				id += " at " + f.Evidence[0].Location()
			}
			ids = append(ids, id)
		}
		parts = append(parts, "Reachable: "+shortList(ids, 3)+".")
	}
	if len(unclear) > 0 {
		parts = append(parts, fmt.Sprintf("Unclear: %d.", len(unclear)))
	}
	if len(unreached) > 0 {
		parts = append(parts, fmt.Sprintf("Not reachable: %d.", len(unreached)))
	}
	cc.summary = strings.Join(parts, " ")

	// Severity: the worst the code reaches or may reach; the worst of all
	// when it reaches none.
	cc.severity = ""
	worst := func(fs []model.Finding) {
		for _, f := range fs {
			if model.SeverityRank(f.Severity) > model.SeverityRank(cc.severity) {
				cc.severity = f.Severity
			}
		}
	}
	worst(reachable)
	worst(unclear)
	if cc.severity == "" {
		worst(unreached)
	}
	cc.needsYou = len(reachable) == 0 && len(unclear) > 0

	cc.evidence = nil
	seen := map[string]bool{}
	for _, f := range append(append([]model.Finding{}, reachable...), unclear...) {
		for _, e := range f.Evidence {
			if !seen[e.Location()] && len(cc.evidence) < maxHits {
				seen[e.Location()] = true
				cc.evidence = append(cc.evidence, e)
			}
		}
	}
	if len(cc.evidence) == 0 {
		for _, e := range d.item.Evidence {
			if len(cc.evidence) < maxHits {
				cc.evidence = append(cc.evidence, e)
			}
		}
	}
	quotes := 0
	for _, f := range cc.findings {
		if quotes == maxQuotes {
			break
		}
		cc.evidence = append(cc.evidence, model.Evidence{Quote: f.Summary, URL: f.URL})
		quotes++
	}

	var summaries []string
	for _, f := range cc.findings {
		summaries = append(summaries, f.Summary)
	}
	cc.kase.Change = decide.CaseChange{Kind: string(model.KindSecurity), Title: cc.title, Summary: cc.summary,
		Quote: strings.Join(summaries, "\n"), Source: cc.source, Versions: cc.target}
	cc.kase.Code = nil
	for _, e := range cc.evidence {
		if e.File != "" && e.Snippet != "" {
			cc.kase.Code = append(cc.kase.Code, decide.CodeLine{Location: e.Location(), Code: e.Snippet})
		}
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func shortList(s []string, max int) string {
	if len(s) <= max {
		return joinList(s)
	}
	return strings.Join(s[:max], ", ") + fmt.Sprintf(" and %d more", len(s)-max)
}
