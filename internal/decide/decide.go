// Package decide asks the questions Omnidelta needs judged: whether a page
// is an official source for a dependency, and later what a change means for
// the code. Jev answers them; an LLM with structured output can stand in.
//
// Everything passed in may come from the web or from a repo, so it is
// treated as data: the deciders get it as state, never as instructions.
package decide

import (
	"context"
	"fmt"
	"sync"

	"github.com/njts/omnidelta/internal/model"
)

// Dependency is what a question is about.
type Dependency struct {
	Kind      string            `json:"kind"`      // runtime, service, platform, library, image or action
	Ecosystem string            `json:"ecosystem"` // npm, PyPI, Go, docker, runtime...
	Name      string            `json:"name"`
	Label     string            `json:"label"`
	Version   string            `json:"version,omitempty"`
	Links     map[string]string `json:"links,omitempty"` // what its registry lists: homepage, repository, changelog
}

// Candidate is a page that may be an official source of changes.
type Candidate struct {
	ID      string `json:"-"`
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	FoundBy string `json:"found_by"` // how it was found, such as "PyPI project URL Changelog"
}

// Answer is one judged probability.
type Answer struct {
	P     float64 // the probability of yes
	Model string  // what answered, such as jev-1.14.0
}

// Decider answers Omnidelta's questions.
type Decider interface {
	// Name says which decider this is, for the record of every decision.
	Name() string
	// OfficialSources returns, by candidate ID, the probability that each
	// candidate is an official source of changes for dep.
	OfficialSources(ctx context.Context, dep Dependency, cands []Candidate) (map[string]Answer, error)
	// Verdict judges what an upstream change means for the code shown.
	Verdict(ctx context.Context, c Case) (Choice, error)
	// Reachability judges, for each of a library's advisories, whether the
	// code shown reaches the vulnerability. Answers are keyed as the
	// advisories are.
	Reachability(ctx context.Context, c ReachCase) (map[string]Choice, error)
	// Touches judges, for each change no line names, which piece of the
	// code found for it by meaning uses what the change describes, if any.
	// Answers are keyed as the changes are; their options are the pieces'
	// keys and "none".
	Touches(ctx context.Context, c TouchCase) (map[string]Choice, error)
}

// TouchCase is changes that no line of code names, each with the pieces of
// code a search by meaning found for it.
type TouchCase struct {
	Changes map[string]CaseTouch `json:"changes"`
}

// CaseTouch is one change and the code found for it.
type CaseTouch struct {
	Dependency Dependency           `json:"dependency"`
	Change     CaseChange           `json:"change"`
	Code       map[string]CodePiece `json:"code"` // by piece key: a, b, c
}

// CodePiece is a few lines of the repo.
type CodePiece struct {
	Location string `json:"location"` // file:first-last
	Code     string `json:"code"`
}

// NoPiece is the Touches option for no piece using what changed.
const NoPiece = "none"

const touchInstructions = "Which piece of code in changes.%[1]s.code uses what changes.%[1]s.change describes, so that the " +
	"change can make it fail, behave differently or need editing? The pieces were found because their words are close in " +
	"meaning to the change, which proves nothing: answer none unless a piece uses the feature, call, setting, version or " +
	"behaviour that the change is about."

const touchNone = "No piece uses what the change is about: they only share words with it, or use other parts of the dependency."

func touchQuestion(key string) string { return fmt.Sprintf(touchInstructions, key) }

// touchCriteria are the options for one change: each piece, and none.
func touchCriteria(key string, t CaseTouch) map[string]string {
	out := map[string]string{NoPiece: touchNone}
	for p := range t.Code {
		out[p] = fmt.Sprintf("The code in changes.%s.code.%s uses what the change is about.", key, p)
	}
	return out
}

// Touched is the probability that some piece uses what changed: all but
// that of none.
func Touched(c Choice) float64 {
	p, ok := c.Probabilities[NoPiece]
	if !ok {
		return 0
	}
	return 1 - p
}

// ReachCase is a library's advisories, each with the lines of the repo
// that use what it names.
type ReachCase struct {
	Dependency Dependency              `json:"dependency"`
	InUse      []CodeLine              `json:"version_in_use,omitempty"`
	Advisories map[string]CaseAdvisory `json:"advisories"`
}

// CaseAdvisory is one advisory, with the code that may reach it and, once
// judged, whether it does.
type CaseAdvisory struct {
	ID       string     `json:"id"`
	Summary  string     `json:"summary"`
	Details  string     `json:"details,omitempty"`
	Severity string     `json:"severity,omitempty"`
	Fixed    string     `json:"fixed_in,omitempty"`
	Symbols  []string   `json:"vulnerable_symbols,omitempty"`
	Code     []CodeLine `json:"code_evidence,omitempty"`
	Search   string     `json:"search,omitempty"`
	Reach    string     `json:"reach,omitempty"`
	ReachP   float64    `json:"reach_probability,omitempty"`
}

// Reachability options and what each means.
var reachCriteria = map[string]string{
	"reachable":     "The code shown uses what the advisory says is vulnerable, in a way the advisory describes.",
	"not_reachable": "The code does not use what the advisory says is vulnerable: the search found no such use, or the lines found use something else.",
	"unclear":       "The advisory does not say precisely enough what is vulnerable, or the code shown is not enough to tell.",
}

const reachInstructions = "Can the repository's code reach the vulnerability in advisories.%s? Judge from the advisory and its " +
	"code_evidence, the lines of the repository that use what the advisory names; search says what was looked for. " +
	"A library whose vulnerable functions are never used is installed but not reachable."

func reachQuestion(key string) string { return fmt.Sprintf(reachInstructions, key) }

// Case is an upstream change with the code it may touch.
type Case struct {
	Today      string     `json:"today"` // YYYY-MM-DD
	Change     CaseChange `json:"change"`
	Dependency Dependency `json:"dependency"`
	InUse      []CodeLine `json:"version_in_use,omitempty"` // where the repo pins the dependency
	Code       []CodeLine `json:"code_evidence,omitempty"`  // lines that use what changed
	Search     string     `json:"search,omitempty"`         // what was searched for, and how much was found

	// For an upgrade that fixes vulnerabilities: each one, and whether the
	// code reaches it.
	Advisories []CaseAdvisory `json:"advisories,omitempty"`
}

// CaseChange is the change itself, as its source announced it.
type CaseChange struct {
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary,omitempty"`
	Quote    string   `json:"quote"` // verbatim from the source
	Source   string   `json:"source"`
	Deadline string   `json:"deadline,omitempty"`
	Versions string   `json:"versions,omitempty"`
	Symbols  []string `json:"symbols,omitempty"`
}

// CodeLine is one line of the repo.
type CodeLine struct {
	Location string `json:"location"` // file:line
	Code     string `json:"code"`
}

// Choice is a judged choice among options.
type Choice struct {
	Answer        string             // the most probable option
	P             float64            // its probability: below the threshold, a person decides
	Probabilities map[string]float64 // every option's probability
	Model         string
}

// Verdict options and what each means.
var verdictCriteria = map[string]string{
	"breaking":           "The repository's code fails now, or will fail once this change applies to the version it uses.",
	"act_by_date":        "The code works today but must change before a stated date, or a stated date has already passed.",
	"worth_implementing": "Nothing breaks and no date applies, but acting removes a real risk or gives the code something it would use.",
	"ignore":             "The change does not affect the code shown.",
}

const verdictInstructions = "How should the team that owns this repository treat this upstream change? " +
	"Judge only from the change and the code evidence given."

// VerdictNeedsYou reports whether a choice is too unsure to act on alone.
func (t Thresholds) VerdictNeedsYou(c Choice) bool { return c.P < t.Verdict }

// Reach turns a reachability answer into what a card shows: below the
// threshold it is unclear, whatever the answer.
func (t Thresholds) Reach(c Choice) string {
	if c.P < t.Reachability || c.Answer == "" {
		return "unclear"
	}
	return c.Answer
}

// Thresholds turn probabilities into decisions. They are starting values,
// to be tuned on our own data: Jev's confidence is not calibrated.
type Thresholds struct {
	OfficialYes  float64 // at or above: the source is watched
	OfficialNo   float64 // at or below: the source is rejected
	Verdict      float64 // below: the card waits in Needs you
	Reachability float64 // below: whether the code reaches an advisory is unclear
	Meaning      float64 // code found by meaning counts at or above
}

// DefaultThresholds follow Jev's documentation: 0.7 and 0.3 for yes-or-no
// questions, and about 0.67 for routing a choice to a person.
var DefaultThresholds = Thresholds{OfficialYes: 0.7, OfficialNo: 0.3, Verdict: 0.67, Reachability: 0.67, Meaning: 0.7}

// Touch reads a Touches answer: whether Jev is sure enough that some piece
// of the code found uses what changed. A search by meaning always finds
// something, so code it finds counts only at the threshold; below it the
// change is recorded as not touching the code, with Jev's probability.
func (t Thresholds) Touch(c Choice) bool {
	yes := t.Meaning
	if yes == 0 {
		yes = DefaultThresholds.Meaning
	}
	return Touched(c) >= yes
}

// Official classifies a probability that a source is official.
func (t Thresholds) Official(p float64) model.SourceStatus {
	switch {
	case p >= t.OfficialYes:
		return model.SourceStatusOfficial
	case p <= t.OfficialNo:
		return model.SourceStatusRejected
	}
	return model.SourceStatusUnsure
}

const officialInstructions = "Is the page at candidates.%s.url an official source of changes for this dependency: " +
	"its release notes, changelog, deprecation notices, end-of-life schedule, pricing changes or security advisories, " +
	"published by the people who make it, on their own site, repository or community forum? Pages written by others, " +
	"such as third-party forums, news sites, personal blogs, aggregators or mirrors, are not official."

func officialQuestion(id string) string { return fmt.Sprintf(officialInstructions, id) }

// candidateIDs names candidates without an ID c1, c2... in order, for the
// questions. Callers that set IDs get answers under their own IDs.
func candidateIDs(cands []Candidate) []Candidate {
	out := make([]Candidate, len(cands))
	for i, c := range cands {
		if c.ID == "" {
			c.ID = fmt.Sprintf("c%d", i+1)
		}
		out[i] = c
	}
	return out
}

// Fake answers from a table, for tests. Unknown URLs get P; verdicts are
// Choice, or ignore at 0.9; an advisory is reachable at 0.9 when code
// evidence came with it, and not reachable at 0.9 otherwise, unless Reach
// names its id.
type Fake struct {
	ByURL  map[string]float64
	P      float64
	Choice *Choice
	Reach  map[string]Choice // by advisory id
	Err    error
	Calls  int
	Cases  []Case
	Reachs []ReachCase

	// Touch answers Touches; without it, no piece uses what changed, at 0.9.
	Touch  func(CaseTouch) Choice
	Touchs []TouchCase

	mu sync.Mutex
}

func (f *Fake) Touches(_ context.Context, c TouchCase) (map[string]Choice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	f.Touchs = append(f.Touchs, c)
	if f.Err != nil {
		return nil, f.Err
	}
	out := map[string]Choice{}
	for k, t := range c.Changes {
		ch := Choice{Answer: NoPiece, P: 0.9, Probabilities: map[string]float64{NoPiece: 0.9}}
		if f.Touch != nil {
			ch = f.Touch(t)
		}
		ch.Model = "fake"
		out[k] = ch
	}
	return out, nil
}

func (f *Fake) Reachability(_ context.Context, c ReachCase) (map[string]Choice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	f.Reachs = append(f.Reachs, c)
	if f.Err != nil {
		return nil, f.Err
	}
	out := map[string]Choice{}
	for k, a := range c.Advisories {
		ch, ok := f.Reach[a.ID]
		switch {
		case ok:
		case len(a.Code) > 0:
			ch = Choice{Answer: "reachable", P: 0.9, Probabilities: map[string]float64{"reachable": 0.9, "not_reachable": 0.05, "unclear": 0.05}}
		default:
			ch = Choice{Answer: "not_reachable", P: 0.9, Probabilities: map[string]float64{"reachable": 0.05, "not_reachable": 0.9, "unclear": 0.05}}
		}
		ch.Model = "fake"
		out[k] = ch
	}
	return out, nil
}

func (f *Fake) Verdict(_ context.Context, c Case) (Choice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	f.Cases = append(f.Cases, c)
	if f.Err != nil {
		return Choice{}, f.Err
	}
	if f.Choice != nil {
		return *f.Choice, nil
	}
	return Choice{Answer: "ignore", P: 0.9, Probabilities: map[string]float64{"ignore": 0.9}, Model: "fake"}, nil
}

func (f *Fake) Name() string { return "fake" }

func (f *Fake) OfficialSources(_ context.Context, _ Dependency, cands []Candidate) (map[string]Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.Err != nil {
		return nil, f.Err
	}
	out := map[string]Answer{}
	for _, c := range cands {
		p, ok := f.ByURL[c.URL]
		if !ok {
			p = f.P
		}
		out[c.ID] = Answer{P: p, Model: "fake"}
	}
	return out, nil
}
