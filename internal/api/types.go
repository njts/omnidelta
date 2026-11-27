package api

import (
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// The TypeScript client types are generated from this file and from
// internal/model (make types). Change the Go structs, never the generated file.

// Health is the answer of GET /api/health.
type Health struct {
	OK      bool     `json:"ok"`
	Version string   `json:"version"`
	Busy    []string `json:"busy,omitempty"` // work a restart would cut short, such as "drafting fixes"
}

// ErrorResponse is the body of every error answer.
type ErrorResponse struct {
	Error string `json:"error"`
}

// Label is a value with the text the interface shows for it.
type Label struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	One   string `json:"one,omitempty"` // the singular, where Label names a group
}

// Meta is the answer of GET /api/meta: the labels for every enum, in display order.
type Meta struct {
	Columns   []Label `json:"columns"`
	Kinds     []Label `json:"kinds"`
	Verdicts  []Label `json:"verdicts"`
	ItemKinds []Label `json:"itemKinds"`
}

// WorkspaceSummary is a workspace with counts of its open cards.
type WorkspaceSummary struct {
	Workspace model.Workspace `json:"workspace"`
	Open      int             `json:"open"`     // every card not done or dismissed
	Breaking  int             `json:"breaking"` // open cards with the breaking verdict
	Dated     int             `json:"dated"`    // open cards with a date to act by
	Security  int             `json:"security"` // open security cards that affect the code
}

// CreateWorkspaceRequest is the body of POST /api/workspaces.
type CreateWorkspaceRequest struct {
	Repo string `json:"repo"` // github.com/owner/repo, owner/repo or a clone URL
}

// Column is one board column with its cards, in board order.
type Column struct {
	Key   model.Column `json:"key"`
	Label string       `json:"label"`
	Cards []model.Card `json:"cards"`
}

// Board is the answer of GET /api/workspaces/{id}/board.
type Board struct {
	Workspace model.Workspace `json:"workspace"`
	Columns   []Column        `json:"columns"`
}

// MoveCardRequest is the body of POST /api/cards/{id}/move.
type MoveCardRequest struct {
	Column model.Column `json:"column"`
}

// Stack is the answer of GET /api/workspaces/{id}/stack: what the repo
// depends on, in the order the confirm screen shows it.
type Stack struct {
	Workspace model.Workspace   `json:"workspace"`
	Items     []model.StackItem `json:"items"`
}

// AddItemRequest is the body of POST /api/workspaces/{id}/stack/items.
type AddItemRequest struct {
	Kind      model.ItemKind `json:"kind"`
	Name      string         `json:"name"`
	Version   string         `json:"version"`
	Ecosystem string         `json:"ecosystem"` // required for libraries: npm, PyPI, Go and so on
}

// Change is one change an official source announced, with the verbatim
// quote it was read from. The answer of GET /api/workspaces/{id}/changes is
// a list of them, newest first.
type Change struct {
	ID         int64      `json:"id"`
	Kind       model.Kind `json:"kind"`
	Title      string     `json:"title"`
	Summary    string     `json:"summary"`
	Quote      string     `json:"quote"`
	QuoteURL   string     `json:"quoteUrl"`
	Deadline   string     `json:"deadline,omitempty"` // YYYY-MM-DD
	Versions   string     `json:"versions,omitempty"`
	Symbols    []string   `json:"symbols"`
	Source     string     `json:"source"` // the source it was read from
	Entry      string     `json:"entry"`  // the release, changelog version or page it was in
	EntryURL   string     `json:"entryUrl"`
	Dependency []string   `json:"dependency"` // the watched items the source belongs to
}

// GitHubApp is the answer of GET /api/settings/github-app: who opens pull
// requests, and how to give Omnidelta its own GitHub App when it has none.
type GitHubApp struct {
	Ready       bool   `json:"ready"`                 // an app is set up
	Name        string `json:"name,omitempty"`        // such as Omnidelta
	Bot         string `json:"bot,omitempty"`         // such as omnidelta[bot]
	InstallURL  string `json:"installUrl,omitempty"`  // where to choose the repos it may write to
	SettingsURL string `json:"settingsUrl,omitempty"` // where to change its name, logo and colour
	CreateURL   string `json:"createUrl,omitempty"`   // where the creation form posts, with a one-time state
	Manifest    string `json:"manifest,omitempty"`    // the form's manifest field
	Owner       string `json:"owner,omitempty"`       // the account that owns it, or would
}

// TickResponse is the answer of POST /api/tick.
type TickResponse struct {
	Started bool `json:"started"` // false when a tick ran less than a minute ago
}

// ItemStateRequest is the body of PATCH /api/items/{id}.
type ItemStateRequest struct {
	State model.ItemState `json:"state"`
}

// SourceStatusRequest is the body of PATCH /api/items/{id}/source: the
// owner's word on one of the item's sources.
type SourceStatusRequest struct {
	URL    string             `json:"url"`
	Status model.SourceStatus `json:"status"` // official or rejected
}

// AttentionCard is a card on the all-repos view, with its repo name.
type AttentionCard struct {
	Card      model.Card `json:"card"`
	Workspace string     `json:"workspace"` // owner/repo
}

// EventType names a board event.
type EventType string

const (
	EventTypeWorkspaceCreated EventType = "workspace.created"
	EventTypeWorkspaceUpdated EventType = "workspace.updated" // mapping progress, or the stack confirmed
	EventTypeStackUpdated     EventType = "stack.updated"     // an item added, confirmed or removed
	EventTypeChangesFound     EventType = "changes.found"     // sources were read and changes listed
	EventTypeCardCreated      EventType = "card.created"
	EventTypeCardUpdated      EventType = "card.updated"
	EventTypeCardMoved        EventType = "card.moved"
)

// Event is one message on GET /api/events (server-sent events). The SSE
// event name is Type; the data is this struct as JSON.
type Event struct {
	Type        EventType        `json:"type"`
	WorkspaceID int64            `json:"workspaceId"`
	Card        *model.Card      `json:"card,omitempty"`
	Workspace   *model.Workspace `json:"workspace,omitempty"`
	Item        *model.StackItem `json:"item,omitempty"`
}

// ConnectionStatus says whether something Omnidelta uses works.
type ConnectionStatus string

const (
	ConnectionStatusOK      ConnectionStatus = "ok"
	ConnectionStatusMissing ConnectionStatus = "missing" // not set up
	ConnectionStatusFailing ConnectionStatus = "failing" // set up, but the check failed
)

// Connection is one service or credential Omnidelta uses.
type Connection struct {
	Key      string           `json:"key"`
	Name     string           `json:"name"`
	Role     string           `json:"role"` // what Omnidelta uses it for
	Required bool             `json:"required"`
	Status   ConnectionStatus `json:"status"`
	Detail   string           `json:"detail"`             // what the check found
	Fallback string           `json:"fallback,omitempty"` // what Omnidelta does without it
	Via      string           `json:"via,omitempty"`      // "connector": through a Sprites connector; "sprite": a credential kept on this Sprite
}

// Connections is the answer of GET /api/settings/connections.
type Connections struct {
	Items     []Connection `json:"items"`
	Ready     bool         `json:"ready"` // every required connection works
	CheckedAt time.Time    `json:"checkedAt"`
}

// Repo is one of the user's GitHub repos.
type Repo struct {
	Owner         string    `json:"owner"`
	Name          string    `json:"name"`
	Private       bool      `json:"private"`
	Fork          bool      `json:"fork"`
	Archived      bool      `json:"archived"`
	Description   string    `json:"description,omitempty"`
	Language      string    `json:"language,omitempty"`
	DefaultBranch string    `json:"defaultBranch"`
	PushedAt      time.Time `json:"pushedAt"`
	URL           string    `json:"url"`
}

// App is a repo as an app Omnidelta can look after.
type App struct {
	Repo      Repo             `json:"repo"`
	Workspace *model.Workspace `json:"workspace,omitempty"` // set once it was ever watched
	Updates   int              `json:"updates"`             // open updates: to apply, to decide on, or in progress
	NeedsYou  int              `json:"needsYou"`            // those waiting for the user's call
	Working   bool             `json:"working"`             // an update or a deploy is running now
	Deploy    *model.Deploy    `json:"deploy,omitempty"`    // the latest deploy
}

// FlyStatus says whether Omnidelta can deploy to Fly.io.
type FlyStatus struct {
	Ready bool   `json:"ready"` // a token is set up
	Org   string `json:"org"`
}

// Apps is the answer of GET /api/apps.
type Apps struct {
	Apps    []App     `json:"apps"`              // the user's own repos, most recently pushed first
	Others  []App     `json:"others"`            // repos of others, watched in report-only mode
	Problem string    `json:"problem,omitempty"` // why the repo list could not be read
	Fly     FlyStatus `json:"fly"`
}

// AppChange is the body of PATCH /api/apps/{owner}/{repo}. Fields left out
// are not changed.
type AppChange struct {
	Watching   *bool   `json:"watching,omitempty"`
	AutoUpdate *bool   `json:"autoUpdate,omitempty"`
	FlyApp     *string `json:"flyApp,omitempty"` // "" unlinks
}

// Update is one open card, with what a list row shows of it.
type Update struct {
	Card    model.Card `json:"card"`
	Name    string     `json:"name"`              // the dependency, as the stack names it
	Current string     `json:"current,omitempty"` // the version in use
}

// AppUpdates is one app's open updates.
type AppUpdates struct {
	Workspace model.Workspace `json:"workspace"`
	Updates   []Update        `json:"updates"`
	Working   bool            `json:"working"`
	Deploy    *model.Deploy   `json:"deploy,omitempty"`
	// Closed lists the updates done or skipped lately, newest first, when
	// asked for with ?closed=1: the board shows them.
	Closed []Update `json:"closed,omitempty"`
}

// Updates is the answer of GET /api/updates. With ?closed=1, Apps also
// holds watched apps whose updates are all closed.
type Updates struct {
	Apps     []AppUpdates `json:"apps"`     // watched apps with open updates, the most urgent first
	UpToDate []string     `json:"upToDate"` // watched apps with none, as owner/repo
	Watching int          `json:"watching"`
}

// FlyApp is one of the user's Fly.io apps.
type FlyApp struct {
	Name     string `json:"name"`
	Machines int    `json:"machines"`
}

// FlySettings is the body of PUT /api/settings/fly. The token is never sent
// back.
type FlySettings struct {
	Org   string `json:"org"`
	Token string `json:"token,omitempty"`
}

// Agent is the answer of GET /api/agent: what the agent watches, when it
// checks, what it is doing, and the work it did in the last seven days.
type Agent struct {
	Apps         int       `json:"apps"`                // watched
	Dependencies int       `json:"dependencies"`        // confirmed, across watched apps
	Sources      int       `json:"sources"`             // official or unsure sources they are watched through
	LastCheck    string    `json:"lastCheck,omitempty"` // RFC 3339: when sources were last read
	NextCheck    string    `json:"nextCheck,omitempty"` // RFC 3339: when the next check is due, while the Sprite is awake
	Busy         []string  `json:"busy"`                // work in progress, such as "drafting fixes"
	Paused       bool      `json:"paused"`              // the agent starts nothing on its own
	CheckHours   int       `json:"checkHours"`          // hours between checks of every source
	Week         AgentWeek `json:"week"`
	Meaning      Meaning   `json:"meaning"`
	Decider      string    `json:"decider"`          // what decides on changes: "jev", "llm" (Claude standing in for Jev), or empty
	Sprite       string    `json:"sprite,omitempty"` // the Sprite it runs on; empty when not on one
	Connectors   []string  `json:"connectors"`       // the services it reaches through Sprites connectors
	Workers      bool      `json:"workers"`          // fixes are drafted and tested on worker Sprites
	Version      string    `json:"version"`          // the running release, or a commit
	Problems     []Problem `json:"problems"`         // connections that stop work, from the last check
}

// Problem is a connection that stops part of the agent's work.
type Problem struct {
	Name   string           `json:"name"`   // such as Claude
	Status ConnectionStatus `json:"status"` // failing, or missing
	Detail string           `json:"detail"` // what the check found
	Effect string           `json:"effect"` // what does not happen until it works
}

// AgentWeek is the agent's work in the last seven days.
type AgentWeek struct {
	Checked   int `json:"checked"`   // sources fetched
	Read      int `json:"read"`      // releases, changelog sections and pages read
	Changes   int `json:"changes"`   // changes found in them
	Compared  int `json:"compared"`  // changes checked against an app's code
	ByName    int `json:"byName"`    // found in the code by a name or version they give
	Searched  int `json:"searched"`  // searched for by meaning, no line naming them
	ByMeaning int `json:"byMeaning"` // found so, Jev judging that the code uses what changed
	Judged    int `json:"judged"`    // judged by Jev, or the model standing in for it
	Updates   int `json:"updates"`   // judged to touch the code
	Drafted   int `json:"drafted"`   // fixes drafted and tested
	Merged    int `json:"merged"`
	Deployed  int `json:"deployed"`
}

// Meaning is the search of the apps' code by meaning, in Pinecone.
type Meaning struct {
	Connected bool `json:"connected"` // the Pinecone connector reaches the Sprite
	On        bool `json:"on"`        // connected, and the settings have it on
	Pieces    int  `json:"pieces"`    // pieces of code in the index, across watched apps
	Apps      int  `json:"apps"`      // watched apps with code in it
}
