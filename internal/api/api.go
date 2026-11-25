// Package api serves the JSON API under /api and board events over
// server-sent events at /api/events.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// maxBody caps request bodies; every request we accept is small.
const maxBody = 64 << 10

// Mapper maps a workspace's repo in the background.
type Mapper interface {
	// Start begins mapping ws, unless it is being mapped already.
	Start(ws model.Workspace) bool
}

// Server is the /api handler.
type Server struct {
	store   *store.Store
	hub     *Hub
	mapper  Mapper
	log     *slog.Logger
	version string
	mux     *http.ServeMux
}

// New builds the API handler. mapper may be nil, and then repos are not
// mapped.
func New(st *store.Store, hub *Hub, mapper Mapper, log *slog.Logger, version string) *Server {
	s := &Server{store: st, hub: hub, mapper: mapper, log: log, version: version, mux: http.NewServeMux()}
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
	s.mux.HandleFunc("POST /api/cards/{id}/move", s.moveCard)
	s.mux.HandleFunc("GET /api/attention", s.attention)
	s.mux.HandleFunc("GET /api/events", s.events)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, Health{OK: true, Version: s.version})
}

func (s *Server) meta(w http.ResponseWriter, _ *http.Request) {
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
	w.Header().Set("Cache-Control", "max-age=3600")
	writeJSON(w, http.StatusOK, m)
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
	ws, err := s.store.CreateWorkspace(r.Context(), owner, repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(Event{Type: EventTypeWorkspaceCreated, WorkspaceID: ws.ID, Workspace: &ws})
	// A new repo is mapped at once; one that failed before is tried again.
	if s.mapper != nil && (ws.MapState == model.MapStateNone || ws.MapState == model.MapStateFailed) {
		s.mapper.Start(ws)
	}
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) stack(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	items, err := s.store.StackItems(r.Context(), ws.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, Stack{Workspace: ws, Items: items})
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
	items, err := s.store.StackItems(r.Context(), ws.ID)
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
	c, err := s.store.MoveCard(r.Context(), id, req.Column)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "card not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.hub.Publish(Event{Type: EventTypeCardMoved, WorkspaceID: c.WorkspaceID, Card: &c})
	writeJSON(w, http.StatusOK, c)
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
