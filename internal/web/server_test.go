package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv, err := New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func do(t *testing.T, h http.Handler, method, target string, form url.Values, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestReposEmptyAndHealth(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No repos yet") {
		t.Fatalf("GET / = %d\n%s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'self'") {
		t.Errorf("CSP = %q", got)
	}
	if rec := do(t, srv, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz = %d", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/nope", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", rec.Code)
	}
}

func TestCreateWorkspaceAndBoard(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodPost, "/workspaces", url.Values{"repo": {"https://github.com/njts/omnidelta-demo"}}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/w/1" {
		t.Fatalf("POST /workspaces = %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = do(t, srv, http.MethodGet, "/w/1", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /w/1 = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, label := range []string{"njts/omnidelta-demo", "New", "Needs you", "Do it", "In review", "Done", "Dismissed", "/static/board.js"} {
		if !strings.Contains(body, label) {
			t.Errorf("board lacks %q", label)
		}
	}

	rec = do(t, srv, http.MethodGet, "/", nil, nil)
	if !strings.Contains(rec.Body.String(), `href="/w/1"`) {
		t.Error("repos page does not link the new workspace")
	}
	if rec := do(t, srv, http.MethodGet, "/w/99", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /w/99 = %d, want 404", rec.Code)
	}
}

func TestCreateWorkspaceRejectsBadInput(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodPost, "/workspaces", url.Values{"repo": {"https://gitlab.com/a/b"}}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a GitHub repo") {
		t.Fatalf("got %d\n%s", rec.Code, rec.Body)
	}
}

func TestMoveCard(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	c, err := st.InsertCard(ctx, model.Card{
		WorkspaceID: ws.ID, Title: "Draft PR: move to actions/upload-artifact v4",
		Kind: model.KindDeprecation, Verdict: model.VerdictBreaking, Confidence: 0.93,
		Evidence: []model.Evidence{{File: ".github/workflows/ci.yml", Line: 31}},
	})
	if err != nil {
		t.Fatal(err)
	}

	board := do(t, srv, http.MethodGet, "/w/1", nil, nil).Body.String()
	for _, want := range []string{"Draft PR: move to actions/upload-artifact v4", "93%", ".github/workflows/ci.yml:31", "Breaking"} {
		if !strings.Contains(board, want) {
			t.Errorf("board lacks %q", want)
		}
	}

	rec := do(t, srv, http.MethodPost, "/cards/1/move", url.Values{"column": {"do_it"}}, map[string]string{"Accept": "application/json"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("move = %d %s", rec.Code, rec.Body)
	}
	got, _ := st.Card(ctx, c.ID)
	if got.Column != model.ColumnDoIt {
		t.Fatalf("Column = %q, want do_it", got.Column)
	}

	rec = do(t, srv, http.MethodPost, "/cards/1/move", url.Values{"column": {"done"}}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/w/1" {
		t.Errorf("form move = %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(t, srv, http.MethodPost, "/cards/1/move", url.Values{"column": {"later"}}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad column = %d, want 400", rec.Code)
	}
	if rec := do(t, srv, http.MethodPost, "/cards/42/move", url.Values{"column": {"done"}}, nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing card = %d, want 404", rec.Code)
	}
}

func TestCrossSitePostRejected(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, http.MethodPost, "/workspaces", url.Values{"repo": {"njts/omnidelta-demo"}}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST = %d, want 403", rec.Code)
	}
}

func TestAllRepos(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "Upgrade jinja2 to 3.1.6", Kind: model.KindSecurity, Verdict: model.VerdictWorthImplementing, Confidence: 0.71, Severity: model.SeverityMedium})
	st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "New streaming API", Kind: model.KindFeature, Verdict: model.VerdictWorthImplementing, Confidence: 0.8})

	body := do(t, srv, http.MethodGet, "/all", nil, nil).Body.String()
	if !strings.Contains(body, "Upgrade jinja2 to 3.1.6") {
		t.Error("security card missing from all-repos view")
	}
	if strings.Contains(body, "New streaming API") {
		t.Error("feature card must not appear on the all-repos view")
	}
}
