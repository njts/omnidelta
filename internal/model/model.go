// Package model holds the types shared across Omnidelta: change kinds,
// verdicts, board columns, workspaces and cards.
package model

import (
	"fmt"
	"slices"
	"time"
)

// Kind is what sort of upstream change a card describes.
type Kind string

const (
	KindAPIChange   Kind = "api_change"
	KindDeprecation Kind = "deprecation"
	KindEndOfLife   Kind = "end_of_life"
	KindSecurity    Kind = "security"
	KindPricing     Kind = "pricing"
	KindFeature     Kind = "feature"
)

// Kinds lists every kind in display order.
var Kinds = []Kind{KindAPIChange, KindDeprecation, KindEndOfLife, KindSecurity, KindPricing, KindFeature}

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return slices.Contains(Kinds, k) }

// Label is the kind as shown on the board.
func (k Kind) Label() string {
	switch k {
	case KindAPIChange:
		return "API change"
	case KindDeprecation:
		return "Deprecation"
	case KindEndOfLife:
		return "End of life"
	case KindSecurity:
		return "Security"
	case KindPricing:
		return "Pricing"
	case KindFeature:
		return "Feature"
	}
	return string(k)
}

// Verdict is the decision about a change, made by the Decider (Jev).
type Verdict string

const (
	VerdictBreaking          Verdict = "breaking"
	VerdictActByDate         Verdict = "act_by_date"
	VerdictWorthImplementing Verdict = "worth_implementing"
	VerdictIgnore            Verdict = "ignore"
)

// Verdicts lists every verdict from most to least urgent.
var Verdicts = []Verdict{VerdictBreaking, VerdictActByDate, VerdictWorthImplementing, VerdictIgnore}

// Valid reports whether v is a known verdict.
func (v Verdict) Valid() bool { return slices.Contains(Verdicts, v) }

// Label is the verdict as shown on the board.
func (v Verdict) Label() string {
	switch v {
	case VerdictBreaking:
		return "Breaking"
	case VerdictActByDate:
		return "Act by date"
	case VerdictWorthImplementing:
		return "Worth implementing"
	case VerdictIgnore:
		return "Ignore"
	}
	return string(v)
}

// Column is a board column.
type Column string

const (
	ColumnNew       Column = "new"
	ColumnNeedsYou  Column = "needs_you"
	ColumnDoIt      Column = "do_it"
	ColumnInReview  Column = "in_review"
	ColumnDone      Column = "done"
	ColumnDismissed Column = "dismissed"
)

// Columns lists the board columns from left to right.
var Columns = []Column{ColumnNew, ColumnNeedsYou, ColumnDoIt, ColumnInReview, ColumnDone, ColumnDismissed}

// Valid reports whether c is a known column.
func (c Column) Valid() bool { return slices.Contains(Columns, c) }

// Label is the column heading.
func (c Column) Label() string {
	switch c {
	case ColumnNew:
		return "To do"
	case ColumnNeedsYou:
		return "Needs you"
	case ColumnDoIt:
		return "Updating"
	case ColumnInReview:
		return "In review"
	case ColumnDone:
		return "Done"
	case ColumnDismissed:
		return "Skipped"
	}
	return string(c)
}

// Severity applies to security items only.
type Severity string

const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

// Valid reports whether s is a known severity.
func (s Severity) Valid() bool {
	return slices.Contains([]Severity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}, s)
}

// Evidence ties a card to the code and to the source that justify it.
type Evidence struct {
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Snippet   string `json:"snippet,omitempty"`
	Quote     string `json:"quote,omitempty"`     // verbatim text from the source
	URL       string `json:"url,omitempty"`       // the source the quote comes from
	Highlight string `json:"highlight,omitempty"` // the part of Snippet to mark, such as the matched symbol

	// Code no name led to: a search by meaning found it, and Jev judged it
	// to use what changed.
	Found string  `json:"found,omitempty"` // "meaning" for such code
	Score float64 `json:"score,omitempty"` // how close in meaning the search found it, at most 1
	Touch float64 `json:"touch,omitempty"` // Jev's probability that the code uses what changed
}

// FoundByMeaning marks evidence a search by meaning found.
const FoundByMeaning = "meaning"

// Advisory is a known vulnerability in the version of a library in use, as
// a vulnerability database describes it.
type Advisory struct {
	ID        string   `json:"id"`                  // such as GHSA-35jh-r3h4-6jhm
	Aliases   []string `json:"aliases,omitempty"`   // the same vulnerability's other ids, CVE first
	Summary   string   `json:"summary"`             // verbatim from the database
	Severity  Severity `json:"severity,omitempty"`  // when the database rates it
	Fixed     string   `json:"fixed,omitempty"`     // the first version after the one in use that fixes it
	Published string   `json:"published,omitempty"` // YYYY-MM-DD
	URL       string   `json:"url"`
}

// Reach is whether a repo's code reaches a vulnerability.
type Reach string

const (
	ReachReachable    Reach = "reachable"
	ReachNotReachable Reach = "not_reachable"
	ReachUnclear      Reach = "unclear"
)

// Finding is one advisory on a security card, with whether the code
// reaches it and the lines that show it.
type Finding struct {
	ID        string     `json:"id"`
	Aliases   []string   `json:"aliases,omitempty"`
	Summary   string     `json:"summary"`
	Severity  Severity   `json:"severity,omitempty"`
	Fixed     string     `json:"fixed,omitempty"`
	URL       string     `json:"url"`
	Reach     Reach      `json:"reach"`
	ReachP    float64    `json:"reachP"`             // the decider's probability for Reach; 0 when nobody judged it
	Search    string     `json:"search,omitempty"`   // what was searched for in the code, and how much was found
	Evidence  []Evidence `json:"evidence,omitempty"` // the lines that use what the advisory names
	DecidedBy string     `json:"decidedBy,omitempty"`
}

// SeverityRank orders severities, unrated lowest.
func SeverityRank(s Severity) int {
	return slices.Index([]Severity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}, s) + 1
}

// Location is "file:line", "file", or "" when the evidence has no file.
func (e Evidence) Location() string {
	switch {
	case e.File == "":
		return ""
	case e.Line > 0:
		return fmt.Sprintf("%s:%d", e.File, e.Line)
	default:
		return e.File
	}
}

// Workspace is one watched GitHub repo with its own board.
type Workspace struct {
	ID         int64     `json:"id"`
	Owner      string    `json:"owner"`
	Repo       string    `json:"repo"`
	CreatedAt  time.Time `json:"createdAt"`
	MapState   MapState  `json:"mapState"`
	MapError   string    `json:"mapError,omitempty"` // why the last mapping failed
	ReportOnly bool      `json:"reportOnly"`         // the user does not own the repo: nothing is ever written to it

	// As an app: whether Omnidelta looks after it, whether it applies
	// updates on its own, and the Fly.io app it runs as.
	Watching    bool       `json:"watching"`
	AutoUpdate  bool       `json:"autoUpdate"`
	FlyApp      string     `json:"flyApp,omitempty"`
	FlyConfig   string     `json:"flyConfig,omitempty"`   // the repo's fly.toml, when it has one
	FlySource   string     `json:"flySource,omitempty"`   // how the link was made: fly.toml, name, chosen or launched
	CommitSHA   string     `json:"commitSha,omitempty"`   // the commit the stack was mapped from
	MappedAt    *time.Time `json:"mappedAt,omitempty"`    // when the stack was last mapped
	ConfirmedAt *time.Time `json:"confirmedAt,omitempty"` // when you last confirmed the stack
}

// FullName is "owner/repo".
func (w Workspace) FullName() string { return w.Owner + "/" + w.Repo }

// URL is the repo's GitHub page.
func (w Workspace) URL() string { return "https://github.com/" + w.FullName() }

// Card is one change that touches a workspace's code.
type Card struct {
	ID          int64      `json:"id"`
	WorkspaceID int64      `json:"workspaceId"`
	Title       string     `json:"title"` // leads with the work done, e.g. "Draft PR: upgrade lodash to 4.17.21"
	Summary     string     `json:"summary"`
	Kind        Kind       `json:"kind"`
	Verdict     Verdict    `json:"verdict"`
	Confidence  float64    `json:"confidence"` // 0..1, the Decider's probability for Verdict
	Deadline    *time.Time `json:"deadline,omitempty"`
	Severity    Severity   `json:"severity,omitempty"` // security items only
	Column      Column     `json:"column"`
	Evidence    []Evidence `json:"evidence"`
	SourceURL   string     `json:"sourceUrl"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`

	// How the verdict was reached, when a decider made the card.
	Probabilities map[string]float64 `json:"probabilities,omitempty"` // every verdict's probability
	DecidedBy     string             `json:"decidedBy,omitempty"`     // such as jev-1.14.0

	Dependency string    `json:"dependency,omitempty"` // the dependency key the change belongs to, such as PyPI:openai
	Target     string    `json:"target,omitempty"`     // the version the change arrives in, or the upgrade goes to
	Findings   []Finding `json:"findings,omitempty"`   // a security card's advisories, most severe first
	Work       *Work     `json:"work,omitempty"`       // the latest attempt to fix it
}

// Work is an attempt to draft, test and propose a fix for a card.
type Work struct {
	ID       int64  `json:"id"`
	State    string `json:"state"` // running, done or failed
	Step     string `json:"step"`  // what it is doing, or did last
	Error    string `json:"error,omitempty"`
	PRURL    string `json:"prUrl,omitempty"`
	PRNumber int    `json:"prNumber,omitempty"`
	PRState  string `json:"prState,omitempty"` // open, merged or closed, as last seen; empty before it is checked
	// TestsPassed is set when tests ran: whether every job passed after
	// the change. Auto-update merges only on true.
	TestsPassed *bool      `json:"testsPassed,omitempty"`
	MergedSHA   string     `json:"mergedSha,omitempty"`
	Tests       string     `json:"tests,omitempty"` // how the tests went, in a sentence
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// DeployKind is why an app was deployed.
type DeployKind string

const (
	DeployKindUpdate DeployKind = "update" // after auto-update merged a change
	DeployKindLaunch DeployKind = "launch" // its first deploy, from Deploy to Fly.io
	DeployKindManual DeployKind = "manual" // the user asked for it
)

// DeployState is how far a deploy got.
type DeployState string

const (
	DeployStateRunning DeployState = "running"
	DeployStateDone    DeployState = "done"
	DeployStateFailed  DeployState = "failed"
)

// Deploy is one release of an app to Fly.io.
type Deploy struct {
	ID          int64       `json:"id"`
	WorkspaceID int64       `json:"workspaceId"`
	CardID      int64       `json:"cardId,omitempty"` // the update it ships, if any
	Kind        DeployKind  `json:"kind"`
	State       DeployState `json:"state"`
	Step        string      `json:"step"`
	Error       string      `json:"error,omitempty"`
	FlyApp      string      `json:"flyApp"`
	SHA         string      `json:"sha,omitempty"`
	URL         string      `json:"url,omitempty"`   // where the app answers
	PRURL       string      `json:"prUrl,omitempty"` // a launch's pull request with the Fly.io files
	StartedAt   time.Time   `json:"startedAt"`
	FinishedAt  *time.Time  `json:"finishedAt,omitempty"`
}

// ActivityKind is what Omnidelta did.
type ActivityKind string

const (
	ActivityKindFound    ActivityKind = "found"    // it found updates for an app
	ActivityKindDrafted  ActivityKind = "drafted"  // it opened a pull request
	ActivityKindMerged   ActivityKind = "merged"   // a pull request was merged
	ActivityKindDeployed ActivityKind = "deployed" // an app was deployed
	ActivityKindFailed   ActivityKind = "failed"   // an update or a deploy did not go through
)

// Activity is one thing Omnidelta did, for the activity list.
type Activity struct {
	At          time.Time    `json:"at"`
	WorkspaceID int64        `json:"workspaceId"`
	App         string       `json:"app"` // owner/repo
	Kind        ActivityKind `json:"kind"`
	Subject     string       `json:"subject"` // what it was about, short: "openai 1.0.0"
	Detail      string       `json:"detail,omitempty"`
	CardID      int64        `json:"cardId,omitempty"`
	URL         string       `json:"url,omitempty"`
}

// Open reports whether the card is still on the active part of the board.
func (c Card) Open() bool { return c.Column != ColumnDone && c.Column != ColumnDismissed }

// Upgrade names the upgrade the card is part of, which a person sees as one
// update and a run handles in one pull request: the changes of a dependency
// that arrive in the same version or, where no version is known, that got
// the same verdict, as when several sources report one change. It is ""
// for a change of no known dependency, which stands alone.
func (c Card) Upgrade() string {
	switch {
	case c.Dependency == "":
		return ""
	case c.Target != "":
		return c.Dependency + "|" + c.Target
	}
	return c.Dependency + "||" + string(c.Verdict)
}

// AutoApplies reports whether Auto-update may apply the card on its own: a
// confident verdict that asks for action, which puts the card in New, of a
// kind in kinds. store.NextAutoUpdate picks its cards by the same rule.
func (c Card) AutoApplies(kinds []Kind) bool {
	switch c.Verdict {
	case VerdictBreaking, VerdictActByDate, VerdictWorthImplementing:
		return c.Column == ColumnNew && slices.Contains(kinds, c.Kind)
	}
	return false
}

// NeedsAttention reports whether the card belongs on the all-repos view:
// open, not ignored, and breaking, dated or security.
func (c Card) NeedsAttention() bool {
	if !c.Open() || c.Verdict == VerdictIgnore {
		return false
	}
	return c.Verdict == VerdictBreaking || c.Verdict == VerdictActByDate || c.Deadline != nil || c.Kind == KindSecurity
}
