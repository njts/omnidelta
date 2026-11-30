package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/store"
)

func newHandler(t *testing.T, app fstest.MapFS) http.Handler {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h, err := New(Config{Store: st, Hub: api.NewHub(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test", App: app})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(h http.Handler, target string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var builtApp = fstest.MapFS{
	"index.html":       {Data: []byte(`<!doctype html><div id="root"></div>`)},
	"static/app-1.js":  {Data: []byte(`console.log("app")`)},
	"static/app-1.css": {Data: []byte(`body{}`)},
}

func TestRoutes(t *testing.T) {
	h := newHandler(t, builtApp)
	tests := []struct {
		path, wantType, wantBody string
		wantCode                 int
	}{
		{"/", "text/html; charset=utf-8", `<div id="root">`, 200},
		{"/w/1", "text/html; charset=utf-8", `<div id="root">`, 200}, // app route, served by index.html
		{"/static/app-1.js", "text/javascript; charset=utf-8", "console.log", 200},
		{"/static/missing.js", "text/plain; charset=utf-8", "404", 404},
		{"/assets/tokens.css", "text/css; charset=utf-8", "--color-accent", 200},
		{"/assets/fonts/IBMPlexSans-Regular-Latin1.woff2", "font/woff2", "", 200},
		{"/assets/mark-mono.svg", "image/svg+xml", "<svg", 200},
		{"/api/health", "application/json", `"ok":true`, 200},
		{"/healthz", "text/plain; charset=utf-8", "ok", 200},
	}
	for _, tt := range tests {
		rec := get(h, tt.path, nil)
		if rec.Code != tt.wantCode || rec.Header().Get("Content-Type") != tt.wantType || !strings.Contains(rec.Body.String(), tt.wantBody) {
			t.Errorf("GET %s = %d %q %.40q", tt.path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
	if cc := get(h, "/static/app-1.js", nil).Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("hashed bundle Cache-Control = %q", cc)
	}
	if cc := get(h, "/w/1", nil).Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("index Cache-Control = %q", cc)
	}
	if csp := get(h, "/", nil).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("CSP = %q", csp)
	}
}

func TestAppNotBuilt(t *testing.T) {
	h := newHandler(t, fstest.MapFS{".gitkeep": {}})
	rec := get(h, "/", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make web") {
		t.Errorf("not built = %d %s", rec.Code, rec.Body)
	}
	if rec := get(h, "/api/health", nil); rec.Code != http.StatusOK {
		t.Errorf("the API must work without the app: %d", rec.Code)
	}
}

func TestCrossSiteWriteRejected(t *testing.T) {
	h := newHandler(t, builtApp)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(`{"repo":"njts/omnidelta-demo"}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST = %d, want 403", rec.Code)
	}
}

func TestLiveServesThePageAndItsDataAlone(t *testing.T) {
	dir := t.TempDir()
	app := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><html lang="en"><body><div id="root"></div></body></html>`)}}
	h, err := NewLive(dir, app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/live.json"); rec.Code != http.StatusNotFound {
		t.Errorf("before a push: %d, want 404", rec.Code)
	}
	if err := os.WriteFile(filepath.Join(dir, "live.json"), []byte(`{"apps":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := get("/live.json"); rec.Code != http.StatusOK || rec.Body.String() != `{"apps":[]}` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("live.json: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
	}
	if rec := get("/"); !strings.Contains(rec.Body.String(), `<html data-mode="live" lang="en">`) || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("page: %q, CSP %q", rec.Body, rec.Header().Get("Content-Security-Policy"))
	}
	// The read-only copy of the app reads the published data, and nothing else.
	if err := os.WriteFile(filepath.Join(dir, "live.json"), []byte(`{"agent":{"apps":1,"version":"v1"},"apps":[],"log":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := get("/api/agent"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":"v1"`) {
		t.Errorf("/api/agent: %d %q", rec.Code, rec.Body)
	}
	if rec := get("/api/updates?closed=1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"upToDate":[]`) {
		t.Errorf("/api/updates: %d %q", rec.Code, rec.Body)
	}
	if rec := get("/api/meta"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"verdicts"`) {
		t.Errorf("/api/meta: %d %q", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/apps", "/api/settings/connections", "/api/workspaces", "/api/events"} {
		if rec := get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s on the public page: %d, want 404", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/cards/1/move", strings.NewReader(`{"column":"done"}`)))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("a change on the public page: %d, want 405", rec.Code)
	}
	// Media beside the data is served by plain name; nothing else in the folder is.
	if err := os.MkdirAll(filepath.Join(dir, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "media", "demo.mp4"), []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := get("/media/demo.mp4"); rec.Code != http.StatusOK || rec.Body.String() != "video" {
		t.Errorf("/media/demo.mp4: %d %q", rec.Code, rec.Body)
	}
	for _, path := range []string{"/media/missing.mp4", "/media/notes.txt", "/media/.hidden.mp4"} {
		if rec := get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
	if rec := get("/app/updates"); !strings.Contains(rec.Body.String(), `data-mode="live"`) {
		t.Errorf("/app/updates: %d, want the page", rec.Code)
	}
}
