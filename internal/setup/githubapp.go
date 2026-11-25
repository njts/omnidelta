// Package setup gets an install ready. It creates Omnidelta's own GitHub App
// from a manifest, so pull requests come from the app rather than from the
// person who runs Omnidelta.
package setup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/github"
)

// Homepage is the app's homepage on GitHub.
const Homepage = "https://github.com/njts/omnidelta"

// GitHubApp creates the app and reports on it.
type GitHubApp struct {
	Dir    string // the secrets folder, where the app's key is kept
	Holder *github.AppHolder
	HTTP   *http.Client
	Owner  func(ctx context.Context) (string, error) // the connector's account, which will own the app
	Log    *slog.Logger

	mu     sync.Mutex
	states map[string]time.Time
}

// stateTTL is how long a creation started here may take to come back.
const stateTTL = time.Hour

func (g *GitHubApp) newState() string {
	var b [16]byte
	rand.Read(b[:])
	s := hex.EncodeToString(b[:])
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.states == nil {
		g.states = map[string]time.Time{}
	}
	for k, t := range g.states {
		if time.Since(t) > stateTTL {
			delete(g.states, k)
		}
	}
	g.states[s] = time.Now()
	return s
}

// takeState accepts a state once, if it was made here and is recent.
func (g *GitHubApp) takeState(s string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.states[s]
	delete(g.states, s)
	return ok && time.Since(t) <= stateTTL
}

// Manifest is what GitHub creates the app from: a private app owned by the
// account Omnidelta acts for, that may write code, CI workflows, pull
// requests and labels to the repos it is installed on, and nothing else.
func Manifest(base string) map[string]any {
	return map[string]any{
		"name":         "Omnidelta",
		"url":          Homepage,
		"description":  "Watches what your code depends on and drafts pull requests for the upstream changes that touch it.",
		"public":       false,
		"redirect_url": base + "/setup/github-app/callback",
		"setup_url":    base + "/settings?github=installed",
		"hook_attributes": map[string]any{
			"url":    base + "/api/github/events",
			"active": false,
		},
		"default_permissions": map[string]string{
			"contents":      "write",
			"pull_requests": "write",
			"issues":        "write",
			"workflows":     "write", // updates often change CI workflow files
			"metadata":      "read",
		},
		"default_events": []string{},
	}
}

// baseURL is the address GitHub sends the browser back to: this server as
// the browser reached it.
func baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || strings.HasSuffix(hostOnly(r.Host), ".sprites.app") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func hostOnly(h string) string {
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
		return h[:i]
	}
	return h
}

// Status answers GET /api/settings/github-app.
func (g *GitHubApp) Status(w http.ResponseWriter, r *http.Request) {
	out := api.GitHubApp{}
	if a := g.Holder.Get(); a != nil {
		out = api.GitHubApp{Ready: true, Name: a.Name, Bot: a.BotName(), InstallURL: a.InstallURL(), SettingsURL: a.SettingsURL(), Owner: a.Owner}
	} else {
		manifest, err := json.Marshal(Manifest(baseURL(r)))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out.Manifest = string(manifest)
		out.CreateURL = "https://github.com/settings/apps/new?state=" + url.QueryEscape(g.newState())
		if g.Owner != nil {
			if login, err := g.Owner(r.Context()); err == nil {
				out.Owner = login
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

// Callback finishes the app GitHub created: it exchanges the code for the
// app's key, keeps the key in the secrets folder, starts using the app at
// once, and sends the browser on to choose the repos it may write to.
func (g *GitHubApp) Callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !g.takeState(q.Get("state")) || q.Get("code") == "" {
		http.Redirect(w, r, "/settings?github=expired", http.StatusSeeOther)
		return
	}
	conv, err := github.ConvertManifest(r.Context(), g.HTTP, github.API, q.Get("code"))
	if err != nil {
		g.Log.Error("github app: finish", "err", err)
		http.Redirect(w, r, "/settings?github=failed", http.StatusSeeOther)
		return
	}
	app, err := github.SaveApp(g.Dir, conv)
	if err != nil {
		g.Log.Error("github app: keep the key", "err", err)
		http.Redirect(w, r, "/settings?github=failed", http.StatusSeeOther)
		return
	}
	g.Holder.Set(app)
	g.Log.Info("github app created", "app", app.Slug, "owner", app.Owner)
	http.Redirect(w, r, app.InstallURL(), http.StatusSeeOther)
}
