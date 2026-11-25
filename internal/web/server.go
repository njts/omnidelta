// Package web serves the board: server-rendered HTML, a few lines of
// JavaScript for drag and drop, and styles that use only the design tokens.
package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/assets"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

//go:embed templates static
var files embed.FS

var funcs = template.FuncMap{
	"pct": func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"hl":  highlight,
	"date": func(v any) string {
		switch t := v.(type) {
		case time.Time:
			if t.IsZero() {
				return ""
			}
			return t.Format("2 Jan 2006")
		case *time.Time:
			if t == nil {
				return ""
			}
			return t.Format("2 Jan 2006")
		}
		return ""
	},
}

// Server is the board's HTTP handler.
type Server struct {
	store   *store.Store
	log     *slog.Logger
	pages   map[string]*template.Template
	handler http.Handler
}

// New builds the handler.
func New(st *store.Store, log *slog.Logger) (*Server, error) {
	s := &Server{store: st, log: log, pages: map[string]*template.Template{}}
	raw, err := fs.ReadFile(assets.FS, "mark-mono.svg")
	if err != nil {
		return nil, fmt.Errorf("read mark: %w", err)
	}
	mark := inlineMark(string(raw))
	// Go's built-in MIME table lacks .woff2; fonts must not be served as octet-stream with nosniff on.
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		return nil, err
	}
	for _, page := range []string{"repos", "board", "all", "error"} {
		t, err := template.New("layout.html").Funcs(funcs).Funcs(template.FuncMap{"mark": func() template.HTML { return mark }}).
			ParseFS(files, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		s.pages[page] = t
	}
	static, err := fs.Sub(files, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.repos)
	mux.HandleFunc("POST /workspaces", s.createWorkspace)
	mux.HandleFunc("GET /w/{id}", s.board)
	mux.HandleFunc("POST /cards/{id}/move", s.moveCard)
	mux.HandleFunc("GET /all", s.all)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets.FS)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.notFound(w, r) })

	// Reject cross-site form posts (CSRF) using the browser's Sec-Fetch-Site and Origin headers.
	s.handler = securityHeaders(http.NewCrossOriginProtection().Handler(mux))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	s.handler.ServeHTTP(rec, r)
	if r.URL.Path != "/healthz" {
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
	}
}

// ---- pages ----

type reposPage struct {
	Nav        string
	Workspaces []store.WorkspaceSummary
	Error      string
	Value      string
}

func (s *Server) repos(w http.ResponseWriter, r *http.Request) {
	ws, err := s.store.WorkspaceSummaries(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, http.StatusOK, "repos", reposPage{Nav: "repos", Workspaces: ws})
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	raw := r.PostFormValue("repo")
	owner, repo, err := github.ParseRepo(raw)
	if err != nil {
		ws, listErr := s.store.WorkspaceSummaries(r.Context())
		if listErr != nil {
			s.fail(w, r, listErr)
			return
		}
		s.render(w, http.StatusBadRequest, "repos", reposPage{Nav: "repos", Workspaces: ws, Error: err.Error(), Value: raw})
		return
	}
	ws, err := s.store.CreateWorkspace(r.Context(), owner, repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/w/"+strconv.FormatInt(ws.ID, 10), http.StatusSeeOther)
}

type boardColumn struct {
	Key   model.Column
	Label string
	Cards []model.Card
}

type boardPage struct {
	Nav       string
	Workspace model.Workspace
	Columns   []boardColumn
	Total     int
}

func (s *Server) board(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ws, err := s.store.Workspace(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards, err := s.store.Cards(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cols := make([]boardColumn, len(model.Columns))
	index := make(map[model.Column]int, len(model.Columns))
	for i, c := range model.Columns {
		cols[i] = boardColumn{Key: c, Label: c.Label()}
		index[c] = i
	}
	for _, c := range cards {
		i := index[c.Column]
		cols[i].Cards = append(cols[i].Cards, c)
	}
	s.render(w, http.StatusOK, "board", boardPage{Nav: "board", Workspace: ws, Columns: cols, Total: len(cards)})
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.Error(w, "card not found", http.StatusNotFound)
		return
	}
	to := model.Column(r.PostFormValue("column"))
	if !to.Valid() {
		http.Error(w, "unknown column", http.StatusBadRequest)
		return
	}
	c, err := s.store.MoveCard(r.Context(), id, to)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "card not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.log.Error("move card", "card", id, "err", err)
		http.Error(w, "could not move the card", http.StatusInternalServerError)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/w/"+strconv.FormatInt(c.WorkspaceID, 10), http.StatusSeeOther)
}

type allPage struct {
	Nav   string
	Cards []store.AttentionCard
}

func (s *Server) all(w http.ResponseWriter, r *http.Request) {
	cards, err := s.store.AttentionCards(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, http.StatusOK, "all", allPage{Nav: "all", Cards: cards})
}

// ---- helpers ----

type errorPage struct {
	Nav, Title, Message string
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusNotFound, "error", errorPage{Title: "Not found", Message: "Nothing lives at " + r.URL.Path + "."})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "path", r.URL.Path, "err", err)
	s.render(w, http.StatusInternalServerError, "error", errorPage{Title: "Something failed", Message: "The error is in the service log."})
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "layout.html", data); err != nil {
		s.log.Error("render", "page", page, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

var (
	svgAttr  = regexp.MustCompile(`\s(width|height|role|aria-label)="[^"]*"`)
	svgTitle = regexp.MustCompile(`<title>[^<]*</title>`)
)

// inlineMark turns the single-colour mark file into an inline, decorative
// SVG that takes the text colour and is sized by CSS.
func inlineMark(svg string) template.HTML {
	svg = svgTitle.ReplaceAllString(svgAttr.ReplaceAllString(svg, ""), "")
	svg = strings.Replace(svg, "<svg ", `<svg class="mark" aria-hidden="true" focusable="false" `, 1)
	return template.HTML(strings.TrimSpace(svg))
}

// highlight escapes s and wraps the first occurrence of match in <mark>.
func highlight(s, match string) template.HTML {
	i := -1
	if match != "" {
		i = strings.Index(s, match)
	}
	if i < 0 {
		return template.HTML(template.HTMLEscapeString(s))
	}
	return template.HTML(template.HTMLEscapeString(s[:i]) + "<mark>" + template.HTMLEscapeString(match) + "</mark>" +
		template.HTMLEscapeString(s[i+len(match):]))
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
