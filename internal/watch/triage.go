package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/match"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/vuln"
)

// maxHits is how many lines of code a card shows for one change, and
// maxQuotes how many quotes a grouped card carries.
const (
	maxHits   = 6
	maxQuotes = 8
)

// candidate is a change that touches the code, with what showed it.
type candidate struct {
	c   store.Change
	src *source
	dep *dep
	m   matched
}

// cardCase is what one card is made from: one change, or a library's
// security fixes together.
type cardCase struct {
	changes  []store.Change
	dep      *dep
	kase     decide.Case
	evidence []model.Evidence
	title    string
	summary  string
	kind     model.Kind
	deadline *time.Time
	source   string

	// A library's advisories from a vulnerability database, each judged
	// for whether the code reaches it.
	advisories []advisoryHit
	findings   []model.Finding
	severity   model.Severity
	target     string
	needsYou   bool // no advisory is reachable and some are unclear

	foundBy string  // how the change was found in the code, as store.Judgment records it
	touch   float64 // for a change found by meaning: Jev's probability that the code uses what changed
}

// triage judges the workspace's changes not judged yet. Each is matched
// against the code; those that do not touch it are recorded and cost
// nothing more. A library's security fixes become one upgrade card; other
// changes one card each, without repeats. Each card's verdict comes from the
// decider.
func (w *Watcher) triage(ctx context.Context, ws model.Workspace, sources []*source, rep *Report) {
	if w.Decider == nil {
		return
	}
	byURL := map[string]*source{}
	var urls []string
	for _, s := range sources {
		byURL[s.URL] = s
		urls = append(urls, s.URL)
	}
	changes, err := w.Store.Unjudged(ctx, ws.ID, urls)
	if err != nil {
		w.Log.Error("triage: list changes", "err", err)
		return
	}
	byMeaning := w.Meaning != nil && (w.MeaningOn == nil || w.MeaningOn())
	var backlog []store.Change
	if byMeaning {
		// Changes no line named, from before the code could be searched by
		// meaning, a few at a time.
		if backlog, err = w.Store.MeaningBacklog(ctx, ws.ID, urls, meaningKinds, backlogLimit); err != nil {
			w.Log.Error("triage: list changes to search by meaning", "err", err)
		}
	}
	if len(changes) == 0 && len(backlog) == 0 {
		return
	}
	var ix *match.Index
	var sha string // the commit the code on disk is at, as its folder names it
	if w.RepoDir != nil {
		if dir := w.RepoDir(ws); dir != "" {
			if _, err := os.Stat(dir); err == nil {
				ix, _ = match.NewIndex(os.DirFS(dir))
				sha = filepath.Base(dir)
			}
		}
	}
	if ix == nil && len(changes) > 0 {
		w.Log.Warn("triage: no code on disk to search", "workspace", ws.ID, "commit", ws.CommitSHA)
	}
	th := w.Thresholds
	if w.ThresholdsOf != nil {
		th = w.ThresholdsOf()
	}
	if th == (decide.Thresholds{}) {
		th = decide.DefaultThresholds
	}
	if th.Reachability == 0 {
		th.Reachability = decide.DefaultThresholds.Reachability
	}
	if th.Meaning == 0 {
		th.Meaning = decide.DefaultThresholds.Meaning
	}

	// New changes are recorded once judged, matched or not. A change from
	// the backlog keeps its record until its search by meaning runs.
	isNew := map[int64]bool{}
	for _, c := range changes {
		isNew[c.ID] = true
	}
	notMatched := func(c store.Change) {
		if isNew[c.ID] {
			w.Store.SaveJudgment(ctx, store.Judgment{WorkspaceID: ws.ID, ChangeID: c.ID}, nil)
			rep.Judged++
		}
	}
	runtimes := runtimeDeps(sources)
	var found []candidate
	var unnamed []store.Change // changes no line names, to search for by meaning
	for _, c := range append(changes, backlog...) {
		s := byURL[c.SourceURL]
		if s == nil {
			continue
		}
		m, d, ok := w.match(ix, c, s, runtimes)
		if !ok {
			if byMeaning && ix != nil && searchable(c) {
				unnamed = append(unnamed, c)
				continue
			}
			notMatched(c)
			continue
		}
		found = append(found, candidate{c: c, src: s, dep: d, m: m})
	}
	if len(unnamed) > 0 {
		found = append(found, w.findByMeaning(ctx, ws, ix, sha, unnamed, isNew, byURL, dependencyWords(sources), th, rep)...)
	}
	// What was read from a project's own pages goes first, so that when a
	// record says the same, the project's words are the ones kept.
	sort.SliceStable(found, func(i, j int) bool { return !structured(found[i].src) && structured(found[j].src) })
	families, err := w.eolFamilies(ctx, ws, sources)
	if err != nil {
		w.Log.Error("triage: list end-of-life cards", "err", err)
		return
	}
	cases := w.cases(found, families, func(f candidate) {
		// A repeat is recorded as one, so it is never searched for again.
		j := store.Judgment{WorkspaceID: ws.ID, ChangeID: f.c.ID, FoundBy: store.FoundByRepeat}
		if f.m.foundBy == store.FoundByMeaning {
			j.Searched, j.MeaningP = true, f.m.touch
		}
		w.Store.SaveJudgment(ctx, j, nil)
		if isNew[f.c.ID] {
			rep.Judged++
		}
	})

	var mu sync.Mutex
	parallel(ctx, 4, cases, func(cc cardCase) {
		if len(cc.advisories) > 0 {
			if err := w.reach(ctx, &cc, th); err != nil {
				w.Log.Warn("triage: reachability failed", "card", cc.dep.item.DepKey(), "err", err)
				return // judged again on the next check
			}
		}
		choice, err := w.Decider.Verdict(ctx, cc.kase)
		if err != nil {
			w.Log.Warn("triage: verdict failed", "card", cc.title, "err", err)
			return // judged again on the next check
		}
		verdict := model.Verdict(choice.Answer)
		if !verdict.Valid() {
			w.Log.Warn("triage: unknown verdict", "card", cc.title, "verdict", choice.Answer)
			return
		}
		col := column(verdict, choice, th)
		if cc.needsYou {
			col = model.ColumnNeedsYou
		}
		card := model.Card{
			WorkspaceID: ws.ID, Title: cc.title, Summary: cc.summary, Kind: cc.kind, Verdict: verdict, Confidence: choice.P,
			Deadline: cc.deadline, Column: col, Evidence: cc.evidence, SourceURL: cc.source,
			Dependency: cc.dep.item.DepKey(), Severity: cc.severity, Findings: cc.findings,
		}
		j := store.Judgment{WorkspaceID: ws.ID, Matched: true, Verdict: verdict, Confidence: choice.P,
			Probabilities: choice.Probabilities, DecidedBy: choice.Model, FoundBy: cc.foundBy,
			Searched: cc.foundBy == store.FoundByMeaning, MeaningP: cc.touch}
		var saved model.Card
		for i, c := range cc.changes {
			j.ChangeID = c.ID
			if i == 0 {
				saved, err = w.Store.SaveJudgment(ctx, j, &card)
			} else {
				_, err = w.Store.SaveJudgment(ctx, j, nil)
			}
			if err != nil {
				w.Log.Error("triage: save", "change", c.ID, "err", err)
				return
			}
		}
		mu.Lock()
		rep.Judged += len(cc.changes)
		rep.Matched += len(cc.changes)
		if cc.foundBy == store.FoundByMeaning {
			rep.ByMeaning += len(cc.changes)
		}
		if saved.ID != 0 {
			rep.Cards++
		}
		mu.Unlock()
		if saved.ID != 0 && w.OnCard != nil {
			w.OnCard(saved)
		}
	})
}

var advisoryRE = regexp.MustCompile(`(?i)\b(GHSA-[0-9a-z]{4}-[0-9a-z]{4}-[0-9a-z]{4}|CVE-\d{4}-\d{4,})\b`)

// advisoryIDs are the GHSA and CVE ids a change names.
func advisoryIDs(c store.Change) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range advisoryRE.FindAllString(c.Title+" "+c.Summary+" "+c.Quote, -1) {
		id = strings.ToUpper(id)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// eolFamilies lists what already has an end-of-life card in the workspace,
// as eolFamily names it.
func (w *Watcher) eolFamilies(ctx context.Context, ws model.Workspace, sources []*source) (map[string]bool, error) {
	deps, err := w.Store.CardDependencies(ctx, ws.ID, model.KindEndOfLife)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range sources {
		for _, d := range s.deps {
			if deps[d.item.DepKey()] {
				out[eolFamily(d.item)] = true
			}
		}
	}
	return out, nil
}

// cases turns matched changes into cards, and drops through repeat the
// changes that would repeat a card:
//   - a library's advisories from a vulnerability database become one
//     upgrade card, and what its release notes say about security is then
//     left to the database, which gives exact versions and severities;
//   - without a database, a library's security fixes become one upgrade;
//   - a runtime or image's end of life makes one card, however many
//     sources announce it, and none if it has one already;
//   - other changes make one card each, unless they repeat one already
//     taken: the same advisories, or the same title.
func (w *Watcher) cases(found []candidate, eolDone map[string]bool, repeat func(candidate)) []cardCase {
	var out []cardCase
	security := map[string][]candidate{}   // dependency key → its security fixes
	advisories := map[string][]candidate{} // dependency key → its database advisories
	var order []string
	seenIDs := map[string]bool{}   // dependency key + advisory id
	seenTitle := map[string]bool{} // dependency key + title
	for _, f := range found {
		key := f.dep.item.DepKey()
		lib := f.dep.item.Kind == model.ItemKindLibrary
		if f.c.Kind == model.KindSecurity && lib && f.c.Advisory == nil && w.Vulns != nil && vuln.Ecosystem(f.dep.item.Ecosystem) != "" {
			repeat(f)
			continue
		}
		if f.c.Kind == model.KindEndOfLife && (f.dep.item.Kind == model.ItemKindRuntime || f.dep.item.Kind == model.ItemKindImage) {
			fam := eolFamily(f.dep.item)
			if eolDone[fam] {
				repeat(f)
				continue
			}
			eolDone[fam] = true
		}
		var ids []string
		if a := f.c.Advisory; a != nil {
			ids = append([]string{a.ID}, a.Aliases...)
		} else {
			ids = advisoryIDs(f.c)
		}
		dup := len(ids) > 0
		for _, id := range ids {
			if !seenIDs[key+"|"+id] {
				dup = false
			}
		}
		title := key + "|" + strings.ToLower(strings.Join(strings.Fields(f.c.Title), " "))
		if dup || f.c.Advisory == nil && seenTitle[title] {
			repeat(f)
			continue
		}
		seenTitle[title] = true
		for _, id := range ids {
			seenIDs[key+"|"+id] = true
		}
		switch {
		case f.c.Kind == model.KindSecurity && lib && f.c.Advisory != nil:
			if _, ok := advisories[key]; !ok && security[key] == nil {
				order = append(order, key)
			}
			advisories[key] = append(advisories[key], f)
			continue
		case f.c.Kind == model.KindSecurity && lib:
			if _, ok := security[key]; !ok && advisories[key] == nil {
				order = append(order, key)
			}
			security[key] = append(security[key], f)
			continue
		}
		out = append(out, cardCase{changes: []store.Change{f.c}, dep: f.dep, kase: f.m.Case, evidence: f.m.evidence,
			title: f.c.Title, summary: f.c.Summary, kind: f.c.Kind, deadline: f.c.Deadline, source: f.c.EntryURL,
			foundBy: f.m.foundBy, touch: f.m.touch})
	}
	for _, key := range order {
		if fs := advisories[key]; len(fs) > 0 {
			out = append(out, advisoryCase(fs))
		}
		if fs := security[key]; len(fs) > 0 {
			out = append(out, securityCase(fs))
		}
	}
	return out
}

// securityCase makes one upgrade card from a library's security fixes:
// up to the newest version that fixes them, with every quote as evidence.
func securityCase(fs []candidate) cardCase {
	d := fs[0].dep
	cc := cardCase{dep: d, kind: model.KindSecurity, kase: fs[0].m.Case, source: fs[0].c.EntryURL}
	target, targetV := "", fetch.Version{}
	var titles, quotes []string
	var ids []string
	idSeen := map[string]bool{}
	hitSeen := map[string]bool{}
	var hits []model.Evidence
	for _, f := range fs {
		cc.changes = append(cc.changes, f.c)
		if v, ok := fetch.ParseVersion(f.c.EntryVersion); ok && !v.Pre && (target == "" || targetV.Less(v)) {
			target, targetV = strings.TrimPrefix(f.c.EntryVersion, "v"), v
		}
		titles = append(titles, f.c.Title)
		quotes = append(quotes, f.c.Quote)
		for _, id := range advisoryIDs(f.c) {
			if !idSeen[id] {
				idSeen[id] = true
				ids = append(ids, id)
			}
		}
		for _, e := range f.m.evidence {
			if e.File != "" && !hitSeen[e.Location()] && len(hits) < maxHits {
				hitSeen[e.Location()] = true
				hits = append(hits, e)
			}
		}
	}
	n := len(fs)
	fixes := "1 security fix"
	if n > 1 {
		fixes = fmt.Sprintf("%d security fixes", n)
	}
	switch {
	case target != "":
		cc.title = fmt.Sprintf("Upgrade %s from %s to %s: %s", d.item.Label, d.version, target, fixes)
	default:
		cc.title = fmt.Sprintf("Upgrade %s from %s: %s", d.item.Label, d.version, fixes)
	}
	switch {
	case len(ids) > 0:
		cc.summary = "Fixes " + joinList(ids) + "."
	default:
		cc.summary = titles[0]
	}
	cc.evidence = hits
	for _, f := range fs {
		if len(cc.evidence) >= maxHits+maxQuotes {
			break
		}
		cc.evidence = append(cc.evidence, model.Evidence{Quote: f.c.Quote, URL: f.c.QuoteURL})
	}
	cc.kase.Change = decide.CaseChange{Kind: string(model.KindSecurity), Title: cc.title, Summary: strings.Join(titles, "\n"),
		Quote: strings.Join(quotes, "\n\n"), Source: fs[0].c.QuoteURL, Versions: target}
	cc.kase.Code = nil
	for _, e := range hits {
		cc.kase.Code = append(cc.kase.Code, decide.CodeLine{Location: e.Location(), Code: e.Snippet})
	}
	return cc
}

func joinList(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

// column places a new card: unsure verdicts wait for a person, and changes
// the decider is sure do not matter go straight to Dismissed.
func column(v model.Verdict, c decide.Choice, th decide.Thresholds) model.Column {
	switch {
	case th.VerdictNeedsYou(c):
		return model.ColumnNeedsYou
	case v == model.VerdictIgnore:
		return model.ColumnDismissed
	}
	return model.ColumnNew
}

// baseCase is what the decider is told of any change: the change as its
// source gave it, the dependency, and where the app pins it.
func baseCase(c store.Change, d *dep) decide.Case {
	k := decide.Case{
		Today:  time.Now().UTC().Format("2006-01-02"),
		Change: decide.CaseChange{Kind: string(c.Kind), Title: c.Title, Summary: c.Summary, Quote: c.Quote, Source: c.QuoteURL, Versions: c.Versions, Symbols: c.Symbols},
		Dependency: decide.Dependency{Kind: string(d.item.Kind), Ecosystem: d.item.Ecosystem, Name: d.item.Name, Label: d.item.Label,
			Version: d.version},
	}
	if c.Deadline != nil {
		k.Change.Deadline = c.Deadline.Format("2006-01-02")
	}
	for _, e := range d.item.Evidence {
		k.InUse = append(k.InUse, decide.CodeLine{Location: e.Location(), Code: e.Snippet})
	}
	return k
}

// matched is a change that touches the code, ready to be judged.
type matched struct {
	decide.Case
	evidence []model.Evidence
	foundBy  string  // as store.Judgment records it
	touch    float64 // found by meaning: Jev's probability that the code uses what changed
}

// match decides whether a change touches the code, and gathers the evidence:
//   - lines that use a symbol the change names;
//   - for runtimes, images, platforms and services, the lines that pin the
//     version the change mentions;
//   - for a security fix in a library, the line that pins the library;
//   - for a library's change that names the version of a runtime or image
//     the app runs, such as dropping Python 3.8, the lines that pin it.
func (w *Watcher) match(ix *match.Index, c store.Change, s *source, runtimes []*dep) (matched, *dep, bool) {
	var hits []match.Hit
	var pattern string
	patterns := match.Patterns(c.Symbols)
	if c.Advisory != nil {
		patterns = match.Loose(c.Symbols)
	}
	if ix != nil {
		if c.Advisory != nil {
			// Whether an advisory is reached can turn on a second name,
			// such as verify=False after requests.Session.
			var found []string
			hits, found = ix.FindAll(patterns, maxHits)
			pattern = joinList(found)
		} else {
			hits, pattern = ix.Find(patterns, maxHits)
		}
	}
	text := strings.Join([]string{c.Title, c.Summary, c.Quote, c.Versions}, "\n")
	// The version itself must be in words the source published: the quote,
	// or the versions, which extract.Check binds to the quote and a record
	// such as endoflife.date's sets. A reader's title alone names nothing.
	bound := c.Quote + "\n" + c.Versions
	var d *dep
	byVersion := false
	for _, sd := range s.deps {
		if d == nil {
			d = sd
		}
		switch sd.item.Kind {
		case model.ItemKindRuntime, model.ItemKindImage, model.ItemKindPlatform, model.ItemKindService:
			if match.MentionsVersion(text, sd.item) && match.VersionIn(bound, sd.item) {
				d, byVersion = sd, true
			}
		}
	}
	security := c.Kind == model.KindSecurity && d.item.Kind == model.ItemKindLibrary
	var runtime *dep // a runtime or image of the app whose version the change names
	// Only a library's notes speak of the app's runtime ("drops Python
	// 3.8"); a GitHub Action's or an image's name their own.
	if len(hits) == 0 && !byVersion && !security {
		for _, rd := range runtimes {
			if d.item.Kind == model.ItemKindLibrary && match.MentionsVersion(text, rd.item) && match.VersionIn(bound, rd.item) {
				runtime = rd
				break
			}
		}
		if runtime == nil {
			return matched{}, nil, false
		}
	}

	m := matched{Case: baseCase(c, d)}
	for _, h := range hits {
		code := h.Snippet
		if c.Advisory != nil {
			// The lines around a use show how it is used: the options a
			// call is given, the error handling after it.
			if around := ix.Around(h.File, h.Line, 2, 6); around != "" {
				code = around
			}
		}
		m.Code = append(m.Code, decide.CodeLine{Location: fmt.Sprintf("%s:%d", h.File, h.Line), Code: code})
		m.evidence = append(m.evidence, h.Evidence())
	}
	switch {
	case len(hits) == 1:
		m.Search = fmt.Sprintf("Searched the code for %s: 1 matching line.", pattern)
	case len(hits) > 0:
		m.Search = fmt.Sprintf("Searched the code for %s: %d matching lines.", pattern, len(hits))
	case len(patterns) > 0:
		m.Search = fmt.Sprintf("Searched the code for %s: no matches.", strings.Join(patterns, ", "))
	}
	switch {
	case len(hits) > 0:
		m.foundBy = store.FoundByName
	case byVersion:
		m.foundBy = store.FoundByVersion
	case security:
		m.foundBy = store.FoundByPin
	default:
		m.foundBy = store.FoundByVersion
		m.Search = fmt.Sprintf("The change names %s %s, which the app runs.", runtime.item.Label, runtime.version)
	}
	if len(hits) == 0 {
		// The version in use is what the change touches: the dependency's,
		// or the runtime's the change names.
		pins := d.item.Evidence
		if runtime != nil {
			pins = runtime.item.Evidence
			for _, e := range pins {
				m.Code = append(m.Code, decide.CodeLine{Location: e.Location(), Code: e.Snippet})
			}
		}
		for _, e := range pins {
			if len(m.evidence) == maxHits {
				break
			}
			m.evidence = append(m.evidence, e)
		}
	}
	m.evidence = append(m.evidence, model.Evidence{Quote: c.Quote, URL: c.QuoteURL})
	return m, d, true
}
