package model

import "slices"

// ItemKind is what sort of thing a repo depends on.
type ItemKind string

const (
	ItemKindRuntime  ItemKind = "runtime"  // language runtimes, such as Python 3.8
	ItemKindService  ItemKind = "service"  // hosted APIs the code calls, such as Stripe
	ItemKindPlatform ItemKind = "platform" // where the code runs or is built, such as Fly.io
	ItemKindLibrary  ItemKind = "library"  // packages from a registry
	ItemKindImage    ItemKind = "image"    // container base images
	ItemKindAction   ItemKind = "action"   // GitHub Actions used by workflows
)

// ItemKinds lists every item kind in the order the stack is shown.
var ItemKinds = []ItemKind{ItemKindRuntime, ItemKindService, ItemKindPlatform, ItemKindLibrary, ItemKindImage, ItemKindAction}

// Valid reports whether k is a known item kind.
func (k ItemKind) Valid() bool { return slices.Contains(ItemKinds, k) }

// Label names a group of items of this kind.
func (k ItemKind) Label() string {
	switch k {
	case ItemKindRuntime:
		return "Runtimes"
	case ItemKindService:
		return "Services"
	case ItemKindPlatform:
		return "Platforms"
	case ItemKindLibrary:
		return "Libraries"
	case ItemKindImage:
		return "Container images"
	case ItemKindAction:
		return "CI actions"
	}
	return string(k)
}

// One names a single item of this kind.
func (k ItemKind) One() string {
	switch k {
	case ItemKindRuntime:
		return "Runtime"
	case ItemKindService:
		return "Service"
	case ItemKindPlatform:
		return "Platform"
	case ItemKindLibrary:
		return "Library"
	case ItemKindImage:
		return "Container image"
	case ItemKindAction:
		return "CI action"
	}
	return string(k)
}

// DefaultEcosystem is the ecosystem of an item of this kind when none is
// given. Libraries have none: their registry must be named.
func (k ItemKind) DefaultEcosystem() string {
	switch k {
	case ItemKindRuntime:
		return "runtime"
	case ItemKindService:
		return "service"
	case ItemKindPlatform:
		return "platform"
	case ItemKindImage:
		return "docker"
	case ItemKindAction:
		return "github-actions"
	}
	return ""
}

// ItemState is where an item stands on the confirm screen.
type ItemState string

const (
	ItemStateProposed  ItemState = "proposed"  // found by the mapper, not confirmed yet
	ItemStateConfirmed ItemState = "confirmed" // watched
	ItemStateRemoved   ItemState = "removed"   // not watched
)

// Valid reports whether s is a known item state.
func (s ItemState) Valid() bool {
	return s == ItemStateProposed || s == ItemStateConfirmed || s == ItemStateRemoved
}

// StackItem is one thing a repo depends on, with the lines that show it.
type StackItem struct {
	ID          int64      `json:"id"`
	WorkspaceID int64      `json:"workspaceId"`
	Kind        ItemKind   `json:"kind"`
	Ecosystem   string     `json:"ecosystem"`            // npm, PyPI, Go, docker, github-actions, runtime, platform, service or env
	Name        string     `json:"name"`                 // the registry or machine name, such as "lodash" or "nodejs"
	Label       string     `json:"label"`                // the name as shown, such as "Node.js"
	Version     string     `json:"version"`              // exact when pinned or locked
	Constraint  string     `json:"constraint,omitempty"` // the requirement as written, when it is not just Version
	Direct      bool       `json:"direct"`               // named by the repo itself, not only by a lockfile
	Dev         bool       `json:"dev"`                  // only used in development, tests or CI
	State       ItemState  `json:"state"`
	Added       bool       `json:"added"` // added by hand on the confirm screen
	Evidence    []Evidence `json:"evidence"`

	// Set when the stack is read back, from the dependency's discovery.
	Coverage     Coverage `json:"coverage,omitempty"`
	CoverageNote string   `json:"coverageNote,omitempty"` // why no source was found
	Sources      []Source `json:"sources,omitempty"`      // official and unsure sources
	EOLURL       string   `json:"eolUrl,omitempty"`       // where its end-of-life dates are read, for runtimes and images
}

// Key identifies an item within a workspace.
func (i StackItem) Key() string {
	return string(i.Kind) + "\x00" + i.Ecosystem + "\x00" + i.Name + "\x00" + i.Version
}

// MapState is how far mapping a workspace's repo has got.
type MapState string

const (
	MapStateNone    MapState = "none"    // never mapped
	MapStateMapping MapState = "mapping" // fetching and reading the repo
	MapStateMapped  MapState = "mapped"
	MapStateFailed  MapState = "failed"
)

// DepKey identifies the dependency an item is, whatever its version. Its
// sources are shared by every repo that depends on it.
func (i StackItem) DepKey() string { return i.Ecosystem + ":" + i.Name }

// Coverage says whether official sources were found for an item.
type Coverage string

const (
	CoverageLooking  Coverage = "looking"   // confirmed, sources not looked for yet
	CoverageWatched  Coverage = "watched"   // at least one official source
	CoverageUnsure   Coverage = "unsure"    // only sources whose officialness is unclear
	CoverageNotFound Coverage = "not_found" // no official source found
)

// SourceStatus is what the decider made of a candidate source.
type SourceStatus string

const (
	SourceStatusOfficial SourceStatus = "official"
	SourceStatusUnsure   SourceStatus = "unsure"
	SourceStatusRejected SourceStatus = "rejected"
)

// Source is a page judged as a possible official source of changes.
type Source struct {
	URL         string       `json:"url"`
	Kind        string       `json:"kind"` // releases, changelog, eol or page
	Title       string       `json:"title"`
	FoundBy     string       `json:"foundBy"` // how it was found, such as "PyPI project URL Changelog"
	Status      SourceStatus `json:"status"`
	Probability float64      `json:"probability"` // the decider's probability that it is official
	DecidedBy   string       `json:"decidedBy"`   // what judged it, such as jev-1.14.0
}
