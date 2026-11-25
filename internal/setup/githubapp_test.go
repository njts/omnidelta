package setup

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/github"
)

func TestCreatingTheApp(t *testing.T) {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app-manifests/good-code/conversions" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"id":7,"slug":"omnidelta","name":"Omnidelta","html_url":"https://github.com/apps/omnidelta","owner":{"login":"njts"},"pem":%q,"client_secret":"x","webhook_secret":"y"}`, pemKey)
	}))
	defer gh.Close()
	saved := github.API
	github.API = gh.URL
	defer func() { github.API = saved }()

	dir := t.TempDir()
	g := &GitHubApp{Dir: dir, Holder: &github.AppHolder{}, HTTP: gh.Client(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/settings/github-app":
			g.Status(w, r)
		case "/setup/github-app/callback":
			g.Callback(w, r)
		}
	}))
	defer srv.Close()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Before: no app, and a manifest to create one.
	resp, _ := http.Get(srv.URL + "/api/settings/github-app")
	var st api.GitHubApp
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if st.Ready || !strings.HasPrefix(st.CreateURL, "https://github.com/settings/apps/new?state=") {
		t.Fatalf("status = %+v", st)
	}
	var m map[string]any
	json.Unmarshal([]byte(st.Manifest), &m)
	perms := m["default_permissions"].(map[string]any)
	if m["redirect_url"] != srv.URL+"/setup/github-app/callback" || m["public"] != false || perms["contents"] != "write" || perms["workflows"] != "write" || len(perms) != 5 {
		t.Errorf("manifest = %v", m)
	}
	u, _ := url.Parse(st.CreateURL)
	state := u.Query().Get("state")

	// A code with a state that was not made here is refused.
	resp, _ = noFollow.Get(srv.URL + "/setup/github-app/callback?code=good-code&state=forged")
	if loc := resp.Header.Get("Location"); loc != "/settings?github=expired" {
		t.Errorf("forged state went to %q", loc)
	}
	if _, err := os.Stat(filepath.Join(dir, "github_app.pem")); err == nil {
		t.Fatal("a forged callback saved a key")
	}

	// The real one saves the key, uses the app at once and goes on to install it.
	resp, _ = noFollow.Get(srv.URL + "/setup/github-app/callback?code=good-code&state=" + state)
	if loc := resp.Header.Get("Location"); loc != "https://github.com/apps/omnidelta/installations/new" {
		t.Errorf("went to %q", loc)
	}
	if a := g.Holder.Get(); a == nil || a.BotName() != "omnidelta[bot]" {
		t.Fatalf("app in use = %+v", a)
	}
	details, _ := os.ReadFile(filepath.Join(dir, "github_app.json"))
	if strings.Contains(string(details), "client_secret") || strings.Contains(string(details), "webhook_secret") {
		t.Error("secrets the app does not need were kept")
	}
	// The state works once.
	resp, _ = noFollow.Get(srv.URL + "/setup/github-app/callback?code=good-code&state=" + state)
	if loc := resp.Header.Get("Location"); loc != "/settings?github=expired" {
		t.Errorf("a reused state went to %q", loc)
	}
	// After: ready.
	resp, _ = http.Get(srv.URL + "/api/settings/github-app")
	st = api.GitHubApp{}
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if !st.Ready || st.Bot != "omnidelta[bot]" || st.Manifest != "" {
		t.Errorf("status after = %+v", st)
	}
}
