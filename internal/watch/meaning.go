package watch

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/njts/omnidelta/internal/decide"
	"github.com/njts/omnidelta/internal/match"
	"github.com/njts/omnidelta/internal/meaning"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// MeaningFinder keeps an app's code searchable by meaning, and searches it.
// deps name the app's dependencies, so the code that uses them goes into
// the index first.
type MeaningFinder interface {
	Sync(ctx context.Context, ws model.Workspace, ix *match.Index, sha string, deps []string) (store.CodeIndex, error)
	Search(ctx context.Context, ws model.Workspace, text string, k int, floor float64) ([]meaning.Found, error)
}

// What is searched for by meaning: changes that can make code fail or need
// editing. A new feature or a price is not something code uses, and a
// vulnerability's code is found by the names its database gives.
var meaningKinds = []model.Kind{model.KindAPIChange, model.KindDeprecation, model.KindEndOfLife}

const (
	meaningPieces = 3   // pieces of code Jev is shown for one change
	meaningFloor  = 0.2 // closeness below which a piece is not worth showing
	backlogLimit  = 120 // changes from before the search, per app and check
	evidenceShare = 0.2 // a piece beyond the likeliest is evidence when Jev gives it this much
)

func searchable(c store.Change) bool {
	if c.Advisory != nil {
		return false
	}
	for _, k := range meaningKinds {
		if c.Kind == k {
			return true
		}
	}
	return false
}

// runtimeDeps are the runtimes and images the app runs, each once.
func runtimeDeps(sources []*source) []*dep {
	seen := map[string]bool{}
	var out []*dep
	for _, s := range sources {
		for _, d := range s.deps {
			k := d.item.DepKey()
			if (d.item.Kind == model.ItemKindRuntime || d.item.Kind == model.ItemKindImage) && !seen[k] {
				seen[k] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// findByMeaning looks for the code each change is about when no line names
// what changed: the app's code is searched in Pinecone by the change's own
// words, and Jev judges whether the closest pieces use what changed. The
// changes it finds go on to be judged like any other; the rest are
// recorded with Jev's answer. Changes it cannot search for now, because
// the index or Jev failed, are tried on a later check.
//
// isNew says which changes are judged for the first time; the others
// come from the backlog, judged before any search by meaning ran. deps are
// the names of the app's dependencies, whose code goes into the index first.
func (w *Watcher) findByMeaning(ctx context.Context, ws model.Workspace, ix *match.Index, sha string, all []store.Change,
	isNew map[int64]bool, byURL map[string]*source, deps []string, th decide.Thresholds, rep *Report) []candidate {
	// record keeps what became of a change that touches no code: decidedBy
	// names the model that judged the code found, when one did.
	record := func(c store.Change, searched bool, p float64, decidedBy string) {
		if !searched && !isNew[c.ID] {
			return // still waiting for its search
		}
		w.Store.SaveJudgment(ctx, store.Judgment{WorkspaceID: ws.ID, ChangeID: c.ID, Searched: searched, MeaningP: p, DecidedBy: decidedBy}, nil)
		if isNew[c.ID] {
			rep.Judged++
		}
	}
	if _, err := w.Meaning.Sync(ctx, ws, ix, sha, deps); err != nil {
		w.Log.Warn("triage: the code cannot be searched by meaning now", "workspace", ws.ID, "err", err)
		for _, c := range all {
			record(c, false, 0, "")
		}
		return nil
	}

	found := make([][]meaning.Found, len(all))
	searched := make([]bool, len(all))
	var stop atomic.Bool
	idx := make([]int, len(all))
	for i := range idx {
		idx[i] = i
	}
	parallel(ctx, 4, idx, func(i int) {
		s := byURL[all[i].SourceURL]
		if s == nil || stop.Load() {
			return
		}
		f, err := w.Meaning.Search(ctx, ws, meaningQuery(all[i], s.deps[0]), meaningPieces, meaningFloor)
		if err != nil {
			if meaning.IsQuota(err) && !stop.Swap(true) {
				w.Log.Warn("triage: Pinecone's monthly limit is used up; changes wait for their search", "err", err)
			} else if !meaning.IsQuota(err) {
				w.Log.Warn("triage: search by meaning failed", "change", all[i].ID, "err", err)
			}
			return
		}
		found[i], searched[i] = f, true
	})

	tc := decide.TouchCase{Changes: map[string]decide.CaseTouch{}}
	for i, c := range all {
		switch {
		case !searched[i]:
			record(c, false, 0, "")
		case len(found[i]) == 0:
			record(c, true, 0, "")
			rep.Searched++
		default:
			s := byURL[c.SourceURL]
			code := map[string]decide.CodePiece{}
			for j, f := range found[i] {
				code[pieceKey(j)] = decide.CodePiece{Location: f.Location(), Code: strings.Join(ix.Lines(f.File, f.From, f.To), "\n")}
			}
			k := baseCase(c, s.deps[0])
			tc.Changes[changeKey(i)] = decide.CaseTouch{Dependency: k.Dependency, Change: k.Change, Code: code}
		}
	}
	if len(tc.Changes) == 0 {
		return nil
	}
	answers, err := w.Decider.Touches(ctx, tc)
	if err != nil {
		w.Log.Warn("triage: judging the code found by meaning failed", "workspace", ws.ID, "err", err)
		for i, c := range all {
			if _, asked := tc.Changes[changeKey(i)]; asked {
				record(c, false, 0, "")
			}
		}
		return nil
	}
	var out []candidate
	for i, c := range all {
		ch, asked := answers[changeKey(i)]
		if _, was := tc.Changes[changeKey(i)]; !was {
			continue
		}
		rep.Searched++
		if !asked {
			record(c, false, 0, "")
			continue
		}
		p := decide.Touched(ch)
		if !th.Touch(ch) {
			record(c, true, p, ch.Model)
			continue
		}
		s := byURL[c.SourceURL]
		out = append(out, candidate{c: c, src: s, dep: s.deps[0], m: meaningMatch(ix, c, s.deps[0], found[i], ch, p)})
	}
	w.Log.Info("triage: searched by meaning", "workspace", ws.ID, "changes", len(all), "asked", len(tc.Changes), "found", len(out))
	return out
}

// dependencyWords are the names the app's dependencies are imported by,
// as far as their package names tell: stripe, react-stripe-js, setup-python.
func dependencyWords(sources []*source) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range sources {
		for _, d := range s.deps {
			if d.item.Kind != model.ItemKindLibrary {
				continue
			}
			name := strings.ToLower(d.item.Name)
			for _, w := range []string{name, name[strings.LastIndex(name, "/")+1:]} {
				if len(w) >= 3 && !seen[w] {
					seen[w] = true
					out = append(out, w)
				}
			}
		}
	}
	return out
}

func changeKey(i int) string { return fmt.Sprintf("c%d", i+1) }
func pieceKey(i int) string  { return string(rune('a' + i)) }

// meaningQuery is what a change is searched by: what changed, in its
// source's words, under the dependency's name.
func meaningQuery(c store.Change, d *dep) string {
	q := d.item.Label + ": " + c.Title
	if c.Summary != "" && c.Summary != c.Title {
		q += "\n" + c.Summary
	}
	q += "\n" + c.Quote
	if r := []rune(q); len(r) > 1500 {
		q = string(r[:1500])
	}
	return q
}

// meaningMatch makes the evidence of a change found by meaning: the line
// of each likely piece that shares most words with the change, marked as
// found by meaning, and the pieces in full for the verdict.
func meaningMatch(ix *match.Index, c store.Change, d *dep, found []meaning.Found, ch decide.Choice, p float64) matched {
	m := matched{Case: baseCase(c, d), foundBy: store.FoundByMeaning, touch: p}
	type pick struct {
		p float64
		f meaning.Found
	}
	picks := make([]pick, len(found))
	for i, f := range found {
		picks[i] = pick{ch.Probabilities[pieceKey(i)], f}
	}
	sort.SliceStable(picks, func(a, b int) bool { return picks[a].p > picks[b].p })
	words := changeWords(c, d)
	for i, pk := range picks {
		if i > 0 && pk.p < evidenceShare {
			break
		}
		lines := ix.Lines(pk.f.File, pk.f.From, pk.f.To)
		if len(lines) == 0 {
			continue
		}
		at := bestLine(lines, words)
		snippet := strings.TrimSpace(lines[at])
		if r := []rune(snippet); len(r) > 160 {
			snippet = string(r[:160]) + "…"
		}
		m.evidence = append(m.evidence, model.Evidence{File: pk.f.File, Line: pk.f.From + at, Snippet: snippet,
			Found: model.FoundByMeaning, Score: round2(pk.f.Score), Touch: round2(p)})
		m.Code = append(m.Code, decide.CodeLine{Location: pk.f.Location(), Code: strings.Join(lines, "\n")})
	}
	m.Search = fmt.Sprintf("No line names what changed. A search by meaning found this code, and Jev judged it %d%% likely to use what changed.",
		int(math.Round(p*100)))
	m.evidence = append(m.evidence, model.Evidence{Quote: c.Quote, URL: c.QuoteURL})
	return m
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// stopWords say nothing about which line a change is about.
var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true, "this": true, "now": true, "will": true,
	"are": true, "was": true, "has": true, "have": true, "not": true, "use": true, "uses": true, "used": true, "its": true,
	"into": true, "than": true, "when": true, "which": true, "you": true, "your": true, "can": true, "all": true, "any": true,
	"new": true, "also": true, "been": true, "but": true, "only": true, "should": true, "must": true, "may": true, "before": true,
	"after": true, "support": true, "supported": true, "version": true, "versions": true, "release": true, "released": true,
	"more": true, "longer": true, "instead": true, "default": true, "removed": true, "deprecated": true, "changes": true,
}

// words splits text into lower-case words of three letters or more, and
// version numbers such as 3.8. A dotted name counts whole, by its parts and
// by its last parts: stripe.Refund.create is also stripe, refund, create
// and refund.create.
func words(text string) []string {
	f := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '_'
	})
	var out []string
	add := func(w string) {
		digit := strings.ContainsAny(w, "0123456789")
		if (len(w) >= 3 || digit) && !stopWords[w] {
			out = append(out, w)
		}
	}
	for _, w := range f {
		w = strings.Trim(w, "._")
		if w == "" {
			continue
		}
		add(w)
		if !strings.Contains(w, ".") || strings.Trim(w, "0123456789.") == "" {
			continue // a version number stays whole
		}
		parts := strings.Split(w, ".")
		for i, part := range parts {
			add(part)
			if i > 0 && i < len(parts)-1 {
				add(strings.Join(parts[i:], "."))
			}
		}
	}
	return out
}

func changeWords(c store.Change, d *dep) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(strings.Join(append([]string{c.Title, c.Summary, c.Quote, c.Versions, d.item.Name, d.item.Label}, c.Symbols...), " ")) {
		out[w] = true
	}
	return out
}

// bestLine is the line of a piece that shares the most words with the
// change, a call before a plain mention, and imports and comments last; or
// its first line of code when none shares any.
func bestLine(lines []string, want map[string]bool) int {
	best, first := -1, -1
	top := 0.0
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if first < 0 && !commentLine(t) {
			first = i
		}
		n := 0
		seen := map[string]bool{}
		for _, w := range words(l) {
			if want[w] && !seen[w] {
				seen[w] = true
				n++
			}
		}
		if n == 0 {
			continue
		}
		score := float64(n)
		if strings.Contains(t, "(") {
			score += 0.5
		}
		if importLine.MatchString(t) || commentLine(t) {
			score -= 0.75 // names a thing without using it
		}
		if score > top {
			best, top = i, score
		}
	}
	if best < 0 {
		return max(first, 0)
	}
	return best
}

func commentLine(t string) bool {
	for _, p := range []string{"#", "//", "/*", "* ", "--", "<!--"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return t == "*"
}

// importLine matches a line that only brings a name in.
var importLine = regexp.MustCompile(`^(import\s|from\s+\S+\s+import\s|const\s+\w+\s*=\s*require\(|require\(|use\s)`)
