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

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// maxBody caps request bodies; every request we accept is small.
const maxBody = 64 << 10

// Server is the /api handler.
type Server struct {
	store   *store.Store
	hub     *Hub
	log     *slog.Logger
	version string
	mux     *http.ServeMux
}

// New builds the API handler.
func New(st *store.Store, hub *Hub, log *slog.Logger, version string) *Server {
	s := &Server{store: st, hub: hub, log: log, version: version, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /api/health", s.health)
	s.mux.HandleFunc("GET /api/meta", s.meta)
	s.mux.HandleFunc("GET /api/workspaces", s.listWorkspaces)
	s.mux.HandleFunc("POST /api/workspaces", s.createWorkspace)
	s.mux.HandleFunc("GET /api/workspaces/{id}", s.getWorkspace)
	s.mux.HandleFunc("GET /api/workspaces/{id}/board", s.board)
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
	writeJSON(w, http.StatusCreated, ws)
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
