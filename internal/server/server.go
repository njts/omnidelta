// Package server composes the HTTP handler: the JSON API, the brand assets,
// the web app, and the middleware every response passes through.
package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/njts/omnidelta/assets"
	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/fly"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/options"
	"github.com/njts/omnidelta/internal/setup"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/ui"
)

// Config is what the handler needs.
type Config struct {
	Store      *store.Store
	Hub        *api.Hub
	Mapper     api.Mapper                                       // nil when repos are not mapped
	Sources    api.SourceFinder                                 // nil when sources are not looked for
	Ticker     api.Ticker                                       // nil when no work is scheduled
	Checker    api.Checker                                      // nil when changes are not judged
	Fixes      api.Fixes                                        // nil when fixes are not drafted
	Busy       func() []string                                  // the work in progress; nil when not reported
	Owners     api.Owners                                       // tells repos the user owns; nil without the GitHub connector
	Repos      func(context.Context) ([]github.UserRepo, error) // the user's own repos; nil without GitHub
	Ship       api.Shipper                                      // applies updates and deploys; nil when fixes are not drafted
	Fly        *fly.Client
	Options    *options.Live      // the agent's settings; the defaults when nil
	Meaning    bool               // the Pinecone connector reaches the Sprite
	Decider    string             // what decides on changes: "jev", "llm" or empty
	Sprite     string             // the Sprite it runs on; empty when not on one
	Connectors []string           // the services reached through Sprites connectors
	LivePage   api.LivePublisher  // pushes the public page; nil without the Sprites token
	Setup      *setup.GitHubApp   // creates Omnidelta's GitHub App; nil without the GitHub connector
	Conns      *setup.Connections // checks what Omnidelta can use; nil when not reported
	Log        *slog.Logger
	Version    string
	App        fs.FS // the built web app; ui.Built() in production
}

// lastCheck reads the latest check of the connections without checking
// again; nil without checks.
func lastCheck(c *setup.Connections) func() api.Connections {
	if c == nil {
		return nil
	}
	return c.Last
}

// New returns the full handler.
func New(c Config) (http.Handler, error) {
	// Go's built-in MIME table lacks .woff2; with nosniff, a font served as octet-stream may not load.
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", api.New(api.Config{Store: c.Store, Hub: c.Hub, Mapper: c.Mapper, Sources: c.Sources, Ticker: c.Ticker, Checker: c.Checker, Fixes: c.Fixes, Log: c.Log,
		Version: c.Version, Busy: c.Busy, Owners: c.Owners, Repos: c.Repos, Ship: c.Ship, Fly: c.Fly, Options: c.Options, Meaning: c.Meaning, Decider: c.Decider,
		Sprite: c.Sprite, Connectors: c.Connectors, Connections: lastCheck(c.Conns), LivePage: c.LivePage}))
	if c.Conns != nil {
		mux.HandleFunc("GET /api/settings/connections", c.Conns.Status)
		mux.HandleFunc("POST /api/settings/connections/check", c.Conns.Check)
	}
	if c.Setup != nil {
		mux.HandleFunc("GET /api/settings/github-app", c.Setup.Status)
		mux.HandleFunc("GET /setup/github-app/callback", c.Setup.Callback)
	}
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets.FS)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.Handle("/", ui.Handler(c.App))
	// Cross-origin protection rejects cross-site writes using Sec-Fetch-Site and Origin.
	return logRequests(c.Log, securityHeaders(http.NewCrossOriginProtection().Handler(mux))), nil
}

// NewLive is the public page's server, on a Sprite of its own: the app as
// that page, the data the agent last wrote to dir, the brand files and a
// health check. It has no API, no credentials and nothing else to serve.
func NewLive(dir string, app fs.FS, log *slog.Logger) (http.Handler, error) {
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live.json", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join(dir, "live.json"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"Nothing is published yet."}` + "\n"))
			return
		}
		w.Write(b)
	})
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets.FS)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	// The read-only copy of the app, under /app, reads the published data
	// through the paths the app uses, so the same screens show it. Nothing
	// else is answered, and nothing can be changed.
	published := func(pick func(api.Live) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var live api.Live
			b, err := os.ReadFile(filepath.Join(dir, "live.json"))
			if err == nil {
				err = json.Unmarshal(b, &live)
			}
			if err != nil {
				writeLiveJSON(w, http.StatusNotFound, map[string]string{"error": "Nothing is published yet."})
				return
			}
			writeLiveJSON(w, http.StatusOK, pick(live))
		}
	}
	mux.HandleFunc("GET /api/meta", func(w http.ResponseWriter, _ *http.Request) { writeLiveJSON(w, http.StatusOK, api.MetaOf()) })
	mux.HandleFunc("GET /api/agent", published(func(l api.Live) any { return l.Agent }))
	mux.HandleFunc("GET /api/updates", published(func(l api.Live) any {
		return api.Updates{Apps: l.Apps, UpToDate: []string{}, Watching: len(l.Apps)}
	}))
	mux.HandleFunc("GET /api/activity", published(func(l api.Live) any { return l.Log }))
	mux.HandleFunc("GET /api/live", published(func(l api.Live) any { return l }))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeLiveJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "This is a read-only copy: nothing here can be changed."})
			return
		}
		writeLiveJSON(w, http.StatusNotFound, map[string]string{"error": "This read-only copy does not show that."})
	})
	// Media the owner puts beside the page's data, such as a video of the
	// app, is served as it is, by plain file name only.
	mux.HandleFunc("GET /media/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		switch strings.ToLower(filepath.Ext(name)) {
		case ".mp4", ".webm", ".png", ".jpg", ".jpeg":
		default:
			http.NotFound(w, r)
			return
		}
		if name != filepath.Base(name) || strings.HasPrefix(name, ".") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "media", name))
	})
	mux.Handle("/", ui.Live(app))
	return logRequests(log, securityHeaders(mux)), nil
}

// writeLiveJSON answers with v as JSON, never cached: the published data changes every hour.
func writeLiveJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://github.com")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path != "/healthz" {
			log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

// statusRecorder notes the status code. Unwrap lets http.ResponseController
// reach the real writer, so server-sent events can flush through it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
