// Package api serves the JSON API under /api and board events over
// server-sent events at /api/events.
package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/discover"
	"github.com/njts/omnidelta/internal/fly"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/options"
	"github.com/njts/omnidelta/internal/store"
)

// maxBody caps request bodies; every request we accept is small.
const maxBody = 64 << 10

// Mapper maps a workspace's repo in the background.
type Mapper interface {
	// Start begins mapping ws, unless it is being mapped already.
	Start(ws model.Workspace) bool
}

// SourceFinder looks for the sources of a workspace's confirmed items in
// the background.
type SourceFinder interface {
	Start(workspaceID int64) bool
}

// Ticker starts whatever work is due, as the outside waker asks it to.
type Ticker interface {
	Now(ctx context.Context) bool
}

// Checker reads a workspace's sources and judges its changes in the
// background.
type Checker interface {
	Start(workspaceID int64) bool
}

// Owners tells whether the user owns a repo, which decides whether
// Omnidelta may ever write to it.
type Owners interface {
	Owns(ctx context.Context, owner, repo string) (bool, error)
}

// Fixes drafts a fix for a card and opens a draft pull request, in the
// background.
type Fixes interface {
	Start(cardID int64) bool
}

// Config is what the API needs. Mapper and Sources may be nil, and then
// repos are not mapped or their sources not looked for.
type Config struct {
	Store   *store.Store
	Hub     *Hub
	Mapper  Mapper
	Sources SourceFinder
	Ticker  Ticker          // nil: POST /api/tick answers 503
	Checker Checker         // nil: changes are not judged again on request
	Fixes   Fixes           // nil: cards in Do it are not worked on
	Busy    func() []string // the work in progress, which a restart would cut short; may be nil
	Owners  Owners          // nil: every new repo is report-only

	// Apps: the user's own repos (nil without GitHub), what applies
	// updates and deploys (nil when fixes are not drafted), and Fly.io.
	Repos   func(ctx context.Context) ([]github.UserRepo, error)
	Ship    Shipper
	Fly     *fly.Client
	Options *options.Live // the agent's settings; the defaults when nil
	Meaning bool          // the code can be searched by meaning: the Pinecone connector reaches the Sprite
	Decider string        // what decides on changes: "jev", "llm", or empty with neither
	Sprite  string        // the Sprite it runs on; empty when not on one
	// The services reached through Sprites connectors, as they were found at start.
	Connectors []string
	// The latest check of what Omnidelta can use, without checking again;
	// nil when connections are not reported.
	Connections func() Connections
	LivePage    LivePublisher // pushes the public page; nil without the Sprites token
	Log         *slog.Logger
	Version     string
}

// Server is the /api handler.
type Server struct {
	store      *store.Store
	hub        *Hub
	mapper     Mapper
	sources    SourceFinder
	ticker     Ticker
	checker    Checker
	fixes      Fixes
	busy       func() []string
	owners     Owners
	repos      func(ctx context.Context) ([]github.UserRepo, error)
	ship       Shipper
	fly        *fly.Client
	options    *options.Live
	meaning    bool
	decider    string
	sprite     string
	connectors []string
	conns      func() Connections
	livePage   LivePublisher

	repoCache repoCache
	log       *slog.Logger
	version   string
	mux       *http.ServeMux
}

// New builds the API handler.
func New(c Config) *Server {
	s := &Server{store: c.Store, hub: c.Hub, mapper: c.Mapper, sources: c.Sources, ticker: c.Ticker, checker: c.Checker, fixes: c.Fixes, busy: c.Busy, owners: c.Owners, repos: c.Repos, ship: c.Ship, fly: c.Fly, options: cmp.Or(c.Options, &options.Live{}), meaning: c.Meaning, decider: c.Decider, sprite: c.Sprite, connectors: c.Connectors, conns: c.Connections, livePage: c.LivePage, log: c.Log, version: c.Version, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /api/health", s.health)
	s.mux.HandleFunc("GET /api/meta", s.meta)
	s.mux.HandleFunc("GET /api/workspaces", s.listWorkspaces)
	s.mux.HandleFunc("POST /api/workspaces", s.createWorkspace)
	s.mux.HandleFunc("GET /api/workspaces/{id}", s.getWorkspace)
	s.mux.HandleFunc("GET /api/workspaces/{id}/board", s.board)
	s.mux.HandleFunc("GET /api/workspaces/{id}/stack", s.stack)
	s.mux.HandleFunc("POST /api/workspaces/{id}/map", s.mapStack)
	s.mux.HandleFunc("POST /api/workspaces/{id}/stack/items", s.addItem)
	s.mux.HandleFunc("POST /api/workspaces/{id}/stack/confirm", s.confirmStack)
	s.mux.HandleFunc("PATCH /api/items/{id}", s.setItemState)
	s.mux.HandleFunc("PATCH /api/items/{id}/source", s.setSourceStatus)
	s.mux.HandleFunc("POST /api/workspaces/{id}/sources/refresh", s.refreshSources)
	s.mux.HandleFunc("GET /api/workspaces/{id}/changes", s.changes)
	s.mux.HandleFunc("POST /api/workspaces/{id}/changes/judge", s.judgeAgain)
	s.mux.HandleFunc("POST /api/tick", s.tick)
	s.mux.HandleFunc("POST /api/cards/{id}/move", s.moveCard)
	s.mux.HandleFunc("POST /api/cards/{id}/fix", s.fixCard)
	s.mux.HandleFunc("GET /api/attention", s.attention)
	s.mux.HandleFunc("GET /api/apps", s.listApps)
	s.mux.HandleFunc("GET /api/apps/{owner}/{repo}", s.getApp)
	s.mux.HandleFunc("PATCH /api/apps/{owner}/{repo}", s.changeApp)
	s.mux.HandleFunc("POST /api/apps/{owner}/{repo}/deploy", s.deployApp)
	s.mux.HandleFunc("POST /api/apps/{owner}/{repo}/launch", s.launchApp)
	s.mux.HandleFunc("GET /api/updates", s.updates)
	s.mux.HandleFunc("GET /api/live", s.live)
	s.mux.HandleFunc("GET /api/settings/live", s.liveSettings)
	s.mux.HandleFunc("PUT /api/settings/live", s.setLiveSettings)
	s.mux.HandleFunc("POST /api/settings/live/public", s.setLivePublic)
	s.mux.HandleFunc("GET /api/activity", s.activity)
	s.mux.HandleFunc("GET /api/agent", s.agent)
	s.mux.HandleFunc("GET /api/settings/agent", s.getAgentSettings)
	s.mux.HandleFunc("PUT /api/settings/agent", s.setAgentSettings)
	s.mux.HandleFunc("GET /api/fly/apps", s.flyApps)
	s.mux.HandleFunc("GET /api/settings/fly", s.getFly)
	s.mux.HandleFunc("PUT /api/settings/fly", s.setFly)
	s.mux.HandleFunc("GET /api/events", s.events)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	h := Health{OK: true, Version: s.version}
	if s.busy != nil {
		h.Busy = s.busy()
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) meta(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "max-age=3600")
	writeJSON(w, http.StatusOK, MetaOf())
}

// MetaOf is the label of every enum, in display order: the answer of GET /api/meta.
func MetaOf() Meta {
	m := Meta{}
	for _, c := range model.Columns {
		m.Columns = append(m.Columns, Label{Key: string(c), Label: c.Label()})
	}
	for _, k := range model.Kinds {
		m.Kinds = append(m.Kinds, Label{Key: string(k), Label: k.Label()})
	}
	for _, v := range model.Verdicts {
		m.Verdicts = append(m.Verdicts, Label{Key: string(v), Label: v.Label()})
	}
	for _, k := range model.ItemKinds {
		m.ItemKinds = append(m.ItemKinds, Label{Key: string(k), Label: k.Label(), One: k.One()})
	}
	return m
}

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	sums, err := s.store.WorkspaceSummaries(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]WorkspaceSummary, 0, len(sums))
	for _, ws := range sums {
		out = append(out, WorkspaceSummary{Workspace: ws.Workspace, Open: ws.Open, Breaking: ws.Breaking, Dated: ws.Dated, Security: ws.Security})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var req CreateWorkspaceRequest
	if !readJSON(w, r, &req) {
		return
	}
	owner, repo, err := github.ParseRepo(req.Repo)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.addWorkspace(r.Context(), owner, repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, ws)
}

// addWorkspace adds owner/repo, or returns it when it is known, checks who
// owns it, and maps it. A repo the user does not own, or whose owner cannot
// be told, is watched in report-only mode; a repo seen before keeps its
// mode when the check fails.
func (s *Server) addWorkspace(ctx context.Context, owner, repo string) (model.Workspace, error) {
	ws, err := s.store.CreateWorkspace(ctx, owner, repo)
	if err != nil {
		return ws, err
	}
	reportOnly, known := true, false
	if s.owners != nil {
		owned, err := s.owners.Owns(ctx, owner, repo)
		if err != nil {
			s.log.Warn("could not tell who owns the repo", "repo", owner+"/"+repo, "err", err)
		} else {
			reportOnly, known = !owned, true
		}
	}
	if (known || ws.MapState == model.MapStateNone) && reportOnly != ws.ReportOnly {
		if ws, err = s.store.SetReportOnly(ctx, ws.ID, reportOnly); err != nil {
			return ws, err
		}
	}
	s.hub.Publish(Event{Type: EventTypeWorkspaceCreated, WorkspaceID: ws.ID, Workspace: &ws})
	// A new repo is mapped at once; one that failed before is tried again.
	if s.mapper != nil && (ws.MapState == model.MapStateNone || ws.MapState == model.MapStateFailed) {
		s.mapper.Start(ws)
	}
	return ws, nil
}

func (s *Server) stack(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	items, err := s.stackItems(r, ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, Stack{Workspace: ws, Items: items})
}

// stackItems reads a workspace's items with their sources: confirmed items
// the repo names get their dependency's coverage, or "looking" until it is
// known. Rejected sources are left out.
func (s *Server) stackItems(r *http.Request, workspaceID int64) ([]model.StackItem, error) {
	items, err := s.store.StackItems(r.Context(), workspaceID)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, it := range items {
		if it.State == model.ItemStateConfirmed && it.Direct {
			keys = append(keys, it.DepKey())
		}
	}
	found, err := s.store.Discoveries(r.Context(), keys)
	if err != nil {
		return nil, err
	}
	for i, it := range items {
		if product := discover.EOLProduct(it); product != "" {
			items[i].EOLURL = "https://endoflife.date/" + product
		}
		if it.State != model.ItemStateConfirmed || !it.Direct {
			continue
		}
		d, ok := found[it.DepKey()]
		if !ok {
			items[i].Coverage = model.CoverageLooking
			continue
		}
		items[i].Coverage, items[i].CoverageNote = d.Coverage, d.Note
		for _, src := range d.Sources {
			if src.Status != model.SourceStatusRejected {
				items[i].Sources = append(items[i].Sources, src)
			}
		}
	}
	return items, nil
}

// changes lists what the official sources of a workspace's watched items
// announced, as read so far.
func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	items, err := s.stackItems(r, ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	deps := map[string][]string{} // source URL → labels of the items it serves
	var urls []string
	for _, it := range items {
		for _, src := range it.Sources {
			if src.Status != model.SourceStatusOfficial {
				continue
			}
			if _, seen := deps[src.URL]; !seen {
				urls = append(urls, src.URL)
			}
			if !slices.Contains(deps[src.URL], it.Label) {
				deps[src.URL] = append(deps[src.URL], it.Label)
			}
		}
	}
	found, err := s.store.Changes(r.Context(), urls)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]Change, 0, len(found))
	for _, c := range found {
		ch := Change{ID: c.ID, Kind: c.Kind, Title: c.Title, Summary: c.Summary, Quote: c.Quote, QuoteURL: c.QuoteURL,
			Versions: c.Versions, Symbols: c.Symbols, Source: c.SourceURL, Entry: c.EntryTitle, EntryURL: c.EntryURL,
			Dependency: deps[c.SourceURL]}
		if ch.Symbols == nil {
			ch.Symbols = []string{}
		}
		if c.Deadline != nil {
			ch.Deadline = c.Deadline.Format("2006-01-02")
		}
		out = append(out, ch)
	}
	writeJSON(w, http.StatusOK, out)
}

// judgeAgain drops the cards made from changes that nobody has moved, and
// judges the workspace's changes again.
func (s *Server) judgeAgain(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if s.checker == nil {
		writeError(w, http.StatusServiceUnavailable, "judging changes is not available on this server")
		return
	}
	if _, err := s.store.ForgetJudgments(r.Context(), ws.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.checker.Start(ws.ID)
	s.hub.Publish(Event{Type: EventTypeCardUpdated, WorkspaceID: ws.ID})
	writeJSON(w, http.StatusAccepted, ws)
}

// tick starts whatever work is due. The outside waker calls it every hour,
// which is also what wakes a paused Sprite.
func (s *Server) tick(w http.ResponseWriter, r *http.Request) {
	if s.ticker == nil {
		writeError(w, http.StatusServiceUnavailable, "no scheduled work on this server")
		return
	}
	// A person asking for a check now gets one, whenever the last ran.
	if f, ok := s.ticker.(forcer); ok && r.URL.Query().Get("force") != "" {
		go f.Force(context.WithoutCancel(r.Context()))
		writeJSON(w, http.StatusAccepted, TickResponse{Started: true})
		return
	}
	writeJSON(w, http.StatusAccepted, TickResponse{Started: s.ticker.Now(context.WithoutCancel(r.Context()))})
}

// refreshSources forgets the sources of a workspace's confirmed items and
// looks for them again.
func (s *Server) refreshSources(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if s.sources == nil {
		writeError(w, http.StatusServiceUnavailable, "looking for sources is not available on this server")
		return
	}
	items, err := s.store.StackItems(r.Context(), ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var keys []string
	for _, it := range items {
		if it.State == model.ItemStateConfirmed && it.Direct {
			keys = append(keys, it.DepKey())
		}
	}
	if err := s.store.ForgetDiscoveries(r.Context(), keys); err != nil {
		s.fail(w, r, err)
		return
	}
	s.findSources(ws.ID)
	s.hub.Publish(Event{Type: EventTypeStackUpdated, WorkspaceID: ws.ID})
	writeJSON(w, http.StatusAccepted, ws)
}

// findSources starts looking for the sources of a workspace's confirmed items.
func (s *Server) findSources(workspaceID int64) {
	if s.sources != nil {
		s.sources.Start(workspaceID)
	}
}

func (s *Server) mapStack(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if s.mapper == nil {
		writeError(w, http.StatusServiceUnavailable, "mapping is not available on this server")
		return
	}
	s.mapper.Start(ws)
	writeJSON(w, http.StatusAccepted, ws)
}

func (s *Server) addItem(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	var req AddItemRequest
	if !readJSON(w, r, &req) {
		return
	}
	it := model.StackItem{WorkspaceID: ws.ID, Kind: req.Kind, Name: strings.TrimSpace(req.Name),
		Version: strings.TrimSpace(req.Version), Ecosystem: strings.TrimSpace(req.Ecosystem)}
	switch {
	case !it.Kind.Valid():
		writeError(w, http.StatusBadRequest, "unknown kind")
		return
	case it.Name == "":
		writeError(w, http.StatusBadRequest, "a name is required")
		return
	case it.Kind == model.ItemKindLibrary && it.Ecosystem == "":
		writeError(w, http.StatusBadRequest, "a library needs its registry, such as npm or PyPI")
		return
	}
	added, err := s.store.AddStackItem(r.Context(), it)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "workspace not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.Publish(Event{Type: EventTypeStackUpdated, WorkspaceID: ws.ID, Item: &added})
	if ws.ConfirmedAt != nil {
		s.findSources(ws.ID)
	}
	writeJSON(w, http.StatusCreated, added)
}

func (s *Server) setItemState(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	var req ItemStateRequest
	if !readJSON(w, r, &req) {
		return
	}
	if !req.State.Valid() {
		writeError(w, http.StatusBadRequest, "unknown state")
		return
	}
	it, err := s.store.SetStackItemState(r.Context(), id, req.State)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(Event{Type: EventTypeStackUpdated, WorkspaceID: it.WorkspaceID, Item: &it})
	if it.State == model.ItemStateConfirmed {
		s.findSources(it.WorkspaceID)
	}
	writeJSON(w, http.StatusOK, it)
}

// setSourceStatus records the owner's word on one of an item's sources:
// official, so it is read from now on, or rejected. Every app with the same
// dependency sees it.
func (s *Server) setSourceStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	var req SourceStatusRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Status != model.SourceStatusOfficial && req.Status != model.SourceStatusRejected {
		writeError(w, http.StatusBadRequest, "a source can be marked official or rejected")
		return
	}
	it, err := s.store.StackItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.store.SetSourceStatus(r.Context(), it.DepKey(), req.URL, req.Status)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "the item has no such source")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.stackItems(r, it.WorkspaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, x := range items {
		if x.ID == it.ID {
			it = x
		}
	}
	s.hub.Publish(Event{Type: EventTypeStackUpdated, WorkspaceID: it.WorkspaceID, Item: &it})
	if req.Status == model.SourceStatusOfficial && s.checker != nil {
		s.checker.Start(it.WorkspaceID) // read it now, not at the next check
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) confirmStack(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if ws.MapState != model.MapStateMapped {
		writeError(w, http.StatusConflict, "the repo has not been mapped yet")
		return
	}
	ws, err := s.store.ConfirmStack(r.Context(), ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.findSources(ws.ID)
	items, err := s.stackItems(r, ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(Event{Type: EventTypeWorkspaceUpdated, WorkspaceID: ws.ID, Workspace: &ws})
	writeJSON(w, http.StatusOK, Stack{Workspace: ws, Items: items})
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if ok {
		writeJSON(w, http.StatusOK, ws)
	}
}

func (s *Server) board(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	cards, err := s.store.Cards(r.Context(), ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b := Board{Workspace: ws, Columns: make([]Column, len(model.Columns))}
	index := make(map[model.Column]int, len(model.Columns))
	for i, c := range model.Columns {
		b.Columns[i] = Column{Key: c, Label: c.Label(), Cards: []model.Card{}}
		index[c] = i
	}
	for _, c := range cards {
		i := index[c.Column]
		b.Columns[i].Cards = append(b.Columns[i].Cards, c)
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "card not found")
		return
	}
	var req MoveCardRequest
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Column.Valid() {
		writeError(w, http.StatusBadRequest, "unknown column")
		return
	}
	// An upgrade shows as one row or card, so a move takes the other
	// changes of the upgrade with it. Do it is the exception: the fix
	// gathers them itself, into one pull request.
	var c model.Card
	var others []int64
	var err error
	if req.Column == model.ColumnDoIt {
		c, err = s.store.MoveCard(r.Context(), id, req.Column)
	} else {
		c, others, err = s.store.MoveUpgrade(r.Context(), id, req.Column)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "card not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(Event{Type: EventTypeCardMoved, WorkspaceID: c.WorkspaceID, Card: &c})
	for _, o := range others {
		if oc, err := s.store.Card(r.Context(), o); err == nil {
			s.hub.Publish(Event{Type: EventTypeCardMoved, WorkspaceID: oc.WorkspaceID, Card: &oc})
		}
	}
	// A card put in Do it gets its fix drafted, unless one is open already
	// or the repo is not the user's. A pull request closed without merging
	// counts as no fix.
	if req.Column == model.ColumnDoIt && s.fixes != nil && (c.Work == nil || c.Work.State == "failed" || c.Work.PRState == "closed") {
		if ws, err := s.store.Workspace(r.Context(), c.WorkspaceID); err == nil && !ws.ReportOnly {
			s.fixes.Start(c.ID)
		}
	}
	writeJSON(w, http.StatusOK, c)
}

// fixCard drafts a fix for a card again, for example after a failed run.
func (s *Server) fixCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "card not found")
		return
	}
	c, err := s.store.Card(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "card not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.fixes == nil {
		writeError(w, http.StatusServiceUnavailable, "drafting fixes is not available on this server")
		return
	}
	ws, err := s.store.Workspace(r.Context(), c.WorkspaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ws.ReportOnly {
		writeError(w, http.StatusConflict, "this repo is watched in report-only mode: Omnidelta never writes to a repo you do not own")
		return
	}
	if c.Work != nil && c.Work.State == "running" {
		writeError(w, http.StatusConflict, "a fix for this card is being drafted")
		return
	}
	s.fixes.Start(c.ID)
	writeJSON(w, http.StatusAccepted, c)
}

// clock is a ticker that can say when it last ticked and how often it ticks.
type clock interface {
	Last() time.Time
	Period() time.Duration
}

// forcer is a ticker that can tick at once, whenever it last did.
type forcer interface {
	Force(ctx context.Context)
}

// checkedKey is where the server keeps when sources were last read on schedule.
const checkedKey = "agent.checked_at"

func (s *Server) getAgentSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.options.Get())
}

// setAgentSettings keeps the agent's settings and puts them to work at once.
func (s *Server) setAgentSettings(w http.ResponseWriter, r *http.Request) {
	var req model.AgentSettings
	if !readJSON(w, r, &req) {
		return
	}
	if err := req.Valid(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetAgentSettings(r.Context(), req); err != nil {
		s.fail(w, r, err)
		return
	}
	s.options.Set(req)
	s.log.Info("agent settings changed", "paused", req.Paused, "check_hours", req.CheckHours, "reader", req.ReaderModel, "fixer", req.FixModel, "jev", req.JevModel)
	writeJSON(w, http.StatusOK, req)
}

// stops says what does not happen while a required connection fails.
var stops = map[string]string{
	"github": "No repo is read and no pull request opens.",
	"claude": "No release note is read and no fix is drafted.",
}

// problems are, from the last check, the connections that stop work: a
// required one that does not work, or any that is set up and fails.
func problems(c Connections) []Problem {
	out := []Problem{}
	for _, it := range c.Items {
		if it.Status == ConnectionStatusOK || !it.Required && it.Status != ConnectionStatusFailing {
			continue
		}
		effect := stops[it.Key]
		if effect == "" && it.Fallback != "" {
			effect = "Meanwhile: " + it.Fallback
		}
		out = append(out, Problem{Name: it.Name, Status: it.Status, Detail: it.Detail, Effect: effect})
	}
	return out
}

// agent answers what the agent watches, when it checks, what it is doing,
// and what it did in the last seven days.
func (s *Server) agent(w http.ResponseWriter, r *http.Request) {
	f, err := s.store.Agent(r.Context(), time.Now().Add(-7*24*time.Hour))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := s.agentOf(r.Context(), f)
	if s.conns != nil {
		out.Problems = problems(s.conns())
	}
	if s.busy != nil {
		if b := s.busy(); b != nil {
			out.Busy = b
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// agentOf is the agent's answer for f: what it watches, its week, how it
// works and when it checks next. Problems and the work in progress are the
// caller's to add.
func (s *Server) agentOf(ctx context.Context, f store.AgentFacts) Agent {
	out := Agent{Apps: f.Apps, Dependencies: f.Dependencies, Sources: f.Sources, Busy: []string{},
		Week: AgentWeek{Checked: f.Checked, Read: f.Read, Changes: f.Changes, Compared: f.Compared, ByName: f.ByName,
			Searched: f.Searched, ByMeaning: f.ByMeaning, Judged: f.Judged, Updates: f.Updates,
			Drafted: f.Drafted, Merged: f.Merged, Deployed: f.Deployed},
		Meaning: Meaning{Connected: s.meaning, Pieces: f.Pieces, Apps: f.IndexedApps}, Decider: s.decider,
		Sprite: s.sprite, Connectors: append([]string{}, s.connectors...), Workers: s.fixes != nil, Version: s.version, Problems: []Problem{}}
	if !f.LastFetch.IsZero() {
		out.LastCheck = f.LastFetch.UTC().Format(time.RFC3339)
	}
	opts := s.options.Get()
	out.Paused, out.CheckHours = opts.Paused, opts.CheckHours
	out.Meaning.On = s.meaning && opts.MeaningSearch
	// The next check: a period after the last one on schedule, or after the last tick.
	if v, _ := s.store.Setting(ctx, checkedKey); v != "" && !opts.Paused {
		if at, err := time.Parse(time.RFC3339, v); err == nil {
			out.NextCheck = at.Add(time.Duration(opts.CheckHours) * time.Hour).UTC().Format(time.RFC3339)
		}
	} else if c, ok := s.ticker.(clock); ok && !c.Last().IsZero() && !opts.Paused {
		out.NextCheck = c.Last().Add(c.Period()).UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) attention(w http.ResponseWriter, r *http.Request) {
	cards, err := s.store.AttentionCards(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]AttentionCard, 0, len(cards))
	for _, c := range cards {
		out = append(out, AttentionCard{Card: c.Card, Workspace: c.Workspace})
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- helpers ----

func (s *Server) workspace(w http.ResponseWriter, r *http.Request) (model.Workspace, bool) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "workspace not found")
		return model.Workspace{}, false
	}
	ws, err := s.store.Workspace(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return model.Workspace{}, false
	}
	if err != nil {
		s.fail(w, r, err)
		return model.Workspace{}, false
	}
	return ws, true
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("api request failed", "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "something failed; the error is in the service log")
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body: more than one value")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{Error: msg})
}
