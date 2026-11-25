package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

func newAPI(t *testing.T) (*Server, *store.Store, *Hub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hub := NewHub()
	return New(Config{Store: st, Hub: hub, Mapper: &fakeMapper{}, Sources: &fakeSources{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"}), st, hub
}

// fakeSources records which workspaces had their sources looked for.
type fakeSources struct{ started []int64 }

func (f *fakeSources) Start(id int64) bool {
	f.started = append(f.started, id)
	return true
}

// fakeMapper records which workspaces were sent for mapping.
type fakeMapper struct{ started []int64 }

func (f *fakeMapper) Start(ws model.Workspace) bool {
	f.started = append(f.started, ws.ID)
	return true
}

func call(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %T: %v\n%s", v, err, rec.Body)
	}
	return v
}

func addCard(t *testing.T, st *store.Store, ws int64, c model.Card) model.Card {
	t.Helper()
	c.WorkspaceID = ws
	out, err := st.InsertCard(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHealthAndMeta(t *testing.T) {
	srv, _, _ := newAPI(t)
	if h := decode[Health](t, call(t, srv, http.MethodGet, "/api/health", "")); !h.OK || h.Version != "test" {
		t.Errorf("health = %+v", h)
	}
	m := decode[Meta](t, call(t, srv, http.MethodGet, "/api/meta", ""))
	if len(m.Columns) != 6 || m.Columns[1].Key != "needs_you" || m.Columns[1].Label != "Needs you" {
		t.Errorf("columns = %+v", m.Columns)
	}
	if len(m.Verdicts) != 4 || m.Verdicts[1].Label != "Act by date" || len(m.Kinds) != 6 {
		t.Errorf("meta = %+v", m)
	}
}

func TestCreateAndListWorkspaces(t *testing.T) {
	srv, _, hub := newAPI(t)
	events, cancel := hub.Subscribe()
	defer cancel()

	rec := call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"https://github.com/njts/omnidelta-demo"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	ws := decode[model.Workspace](t, rec)
	if ws.ID == 0 || ws.Owner != "njts" || ws.Repo != "omnidelta-demo" {
		t.Fatalf("workspace = %+v", ws)
	}
	if e := <-events; e.Type != EventTypeWorkspaceCreated || e.WorkspaceID != ws.ID {
		t.Errorf("event = %+v", e)
	}

	list := decode[[]WorkspaceSummary](t, call(t, srv, http.MethodGet, "/api/workspaces", ""))
	if len(list) != 1 || list[0].Workspace.ID != ws.ID || list[0].Open != 0 {
		t.Fatalf("list = %+v", list)
	}

	for name, body := range map[string]string{
		"not github":     `{"repo":"https://gitlab.com/a/b"}`,
		"not json":       `repo=njts/x`,
		"unknown fields": `{"repo":"njts/x","admin":true}`,
		"two values":     `{"repo":"njts/x"}{"repo":"njts/y"}`,
	} {
		rec := call(t, srv, http.MethodPost, "/api/workspaces", body)
		if rec.Code != http.StatusBadRequest || decode[ErrorResponse](t, rec).Error == "" {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := call(t, srv, http.MethodGet, "/api/workspaces/99", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing workspace = %d", rec.Code)
	}
}

func TestBoard(t *testing.T) {
	srv, st, _ := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	addCard(t, st, ws.ID, model.Card{Title: "Upgrade lodash to 4.17.21", Kind: model.KindSecurity, Verdict: model.VerdictWorthImplementing,
		Confidence: 0.97, Severity: model.SeverityHigh,
		Evidence: []model.Evidence{{File: "web/src/receipt.js", Line: 6, Snippet: "_.template(", Highlight: "_.template"}}})
	addCard(t, st, ws.ID, model.Card{Title: "x/text advisory does not reach this code", Kind: model.KindSecurity,
		Verdict: model.VerdictIgnore, Confidence: 0.89, Column: model.ColumnDismissed})

	rec := call(t, srv, http.MethodGet, "/api/workspaces/1/board", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"cards":null`) {
		t.Error("empty columns must be [] not null")
	}
	b := decode[Board](t, rec)
	if len(b.Columns) != 6 || b.Columns[0].Key != model.ColumnNew || b.Columns[5].Label != "Dismissed" {
		t.Fatalf("columns = %+v", b.Columns)
	}
	if len(b.Columns[0].Cards) != 1 || b.Columns[0].Cards[0].Evidence[0].Highlight != "_.template" {
		t.Errorf("new column = %+v", b.Columns[0].Cards)
	}
	if len(b.Columns[5].Cards) != 1 {
		t.Errorf("dismissed column = %+v", b.Columns[5].Cards)
	}
	if rec := call(t, srv, http.MethodGet, "/api/workspaces/abc/board", ""); rec.Code != http.StatusNotFound {
		t.Errorf("bad id = %d", rec.Code)
	}
}

func TestMoveCard(t *testing.T) {
	srv, st, hub := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	c := addCard(t, st, ws.ID, model.Card{Title: "Move the API off Python 3.8", Kind: model.KindEndOfLife,
		Verdict: model.VerdictActByDate, Confidence: 0.93})
	events, cancel := hub.Subscribe()
	defer cancel()

	rec := call(t, srv, http.MethodPost, "/api/cards/1/move", `{"column":"do_it"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("move = %d %s", rec.Code, rec.Body)
	}
	if got := decode[model.Card](t, rec); got.Column != model.ColumnDoIt || got.ID != c.ID {
		t.Errorf("moved card = %+v", got)
	}
	select {
	case e := <-events:
		if e.Type != EventTypeCardMoved || e.Card == nil || e.Card.Column != model.ColumnDoIt || e.WorkspaceID != ws.ID {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event published")
	}

	for name, tc := range map[string]struct {
		target, body string
		want         int
	}{
		"unknown column": {"/api/cards/1/move", `{"column":"later"}`, http.StatusBadRequest},
		"missing card":   {"/api/cards/42/move", `{"column":"done"}`, http.StatusNotFound},
		"bad id":         {"/api/cards/x/move", `{"column":"done"}`, http.StatusNotFound},
	} {
		if rec := call(t, srv, http.MethodPost, tc.target, tc.body); rec.Code != tc.want {
			t.Errorf("%s = %d, want %d", name, rec.Code, tc.want)
		}
	}
}

func TestAttention(t *testing.T) {
	srv, st, _ := newAPI(t)
	ws, _ := st.CreateWorkspace(context.Background(), "njts", "omnidelta-demo")
	addCard(t, st, ws.ID, model.Card{Title: "Upgrade Jinja2 to 3.1.4", Kind: model.KindSecurity, Verdict: model.VerdictWorthImplementing, Confidence: 0.8})
	addCard(t, st, ws.ID, model.Card{Title: "New streaming API", Kind: model.KindFeature, Verdict: model.VerdictWorthImplementing, Confidence: 0.8})
	got := decode[[]AttentionCard](t, call(t, srv, http.MethodGet, "/api/attention", ""))
	if len(got) != 1 || got[0].Card.Title != "Upgrade Jinja2 to 3.1.4" || got[0].Workspace != "njts/omnidelta-demo" {
		t.Fatalf("attention = %+v", got)
	}
}

func TestUnknownEndpoint(t *testing.T) {
	srv, _, _ := newAPI(t)
	rec := call(t, srv, http.MethodGet, "/api/nope", "")
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("unknown endpoint = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestEventStream(t *testing.T) {
	srv, st, _ := newAPI(t)
	ws, _ := st.CreateWorkspace(context.Background(), "njts", "omnidelta-demo")
	addCard(t, st, ws.ID, model.Card{Title: "t", Kind: model.KindFeature, Verdict: model.VerdictIgnore, Confidence: 0.5})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Scan() // "retry: 3000"

	go func() {
		r, _ := http.Post(ts.URL+"/api/cards/1/move", "application/json", bytes.NewBufferString(`{"column":"done"}`))
		if r != nil {
			r.Body.Close()
		}
	}()
	var event, data string
	for lines.Scan() {
		line := lines.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
		if event != "" && data != "" {
			break
		}
	}
	if event != string(EventTypeCardMoved) {
		t.Fatalf("event = %q (err %v)", event, lines.Err())
	}
	var e Event
	if err := json.Unmarshal([]byte(data), &e); err != nil || e.Card == nil || e.Card.Column != model.ColumnDone {
		t.Fatalf("data = %s (%v)", data, err)
	}
}
