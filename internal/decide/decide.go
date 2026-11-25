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
}

// Case is an upstream change with the code it may touch.
type Case struct {
	Today      string     `json:"today"` // YYYY-MM-DD
	Change     CaseChange `json:"change"`
	Dependency Dependency `json:"dependency"`
	InUse      []CodeLine `json:"version_in_use,omitempty"` // where the repo pins the dependency
	Code       []CodeLine `json:"code_evidence,omitempty"`  // lines that use what changed
	Search     string     `json:"search,omitempty"`         // what was searched for, and how much was found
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

// Thresholds turn probabilities into decisions. They are starting values,
// to be tuned on our own data: Jev's confidence is not calibrated.
type Thresholds struct {
	OfficialYes float64 // at or above: the source is watched
	OfficialNo  float64 // at or below: the source is rejected
	Verdict     float64 // below: the card waits in Needs you
}

// DefaultThresholds follow Jev's documentation: 0.7 and 0.3 for yes-or-no
// questions, and about 0.67 for routing a choice to a person.
var DefaultThresholds = Thresholds{OfficialYes: 0.7, OfficialNo: 0.3, Verdict: 0.67}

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
// Choice, or ignore at 0.9.
type Fake struct {
	ByURL  map[string]float64
	P      float64
	Choice *Choice
	Err    error
	Calls  int
	Cases  []Case

	mu sync.Mutex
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
