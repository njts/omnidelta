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
}

// Connections is the answer of GET /api/settings/connections.
type Connections struct {
	Items     []Connection `json:"items"`
	Ready     bool         `json:"ready"` // every required connection works
	CheckedAt time.Time    `json:"checkedAt"`
}
