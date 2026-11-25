package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	return k, string(p)
}

func TestJWTVerifiesWithTheAppKey(t *testing.T) {
	k, _ := testKey(t)
	a := &App{ID: 42, key: k}
	now := time.Unix(1_800_000_000, 0)
	tok, err := a.jwt(now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt = %q", tok)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&k.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	var claims struct {
		Iat, Exp int64
		Iss      string
	}
	b, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(b, &claims)
	if claims.Iss != "42" || claims.Iat != now.Unix()-60 || claims.Exp != now.Unix()+540 {
		t.Errorf("claims = %+v", claims)
	}
}

func TestSaveAndLoadApp(t *testing.T) {
	_, p := testKey(t)
	dir := t.TempDir()
	if _, err := LoadApp(dir); !errors.Is(err, ErrNoApp) {
		t.Errorf("no app yet: err = %v", err)
	}
	c := Conversion{ID: 7, Slug: "omnidelta", Name: "Omnidelta", HTMLURL: "https://github.com/apps/omnidelta", PEM: p}
	c.Owner.Login = "njts"
	if _, err := SaveApp(dir, c); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{keyFile, appFile} {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, err %v", f, fi.Mode().Perm(), err)
		}
	}
	details, _ := os.ReadFile(filepath.Join(dir, appFile))
	if strings.Contains(string(details), "PRIVATE KEY") {
		t.Error("the key is in the details file")
	}
	a, err := LoadApp(dir)
	if err != nil || a.ID != 7 || a.BotName() != "omnidelta[bot]" || a.Owner != "njts" ||
		a.InstallURL() != "https://github.com/apps/omnidelta/installations/new" {
		t.Errorf("loaded = %+v, err %v", a, err)
	}
}

// fakeGitHub plays both sides: the connector, acting as the owner, and the
// REST API, answering as the app.
type fakeHub struct {
	mu        sync.Mutex
	installed bool
	workflows bool     // the installation granted the Workflows permission
	asApp     []string // requests made with the installation token
	asOwner   []string // requests made through the connector
	tokenReq  map[string]any
}

func appServer(t *testing.T, f *fakeHub) (*Client, *httptest.Server) {
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"connections":[{"id":"g","provider":"github","gateway_base_url":%q}]}`, srv.URL+"/gw")
	})
	mux.HandleFunc("GET /gw/user", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"login":"njts"}`) })
	mux.HandleFunc("GET /gw/repos/njts/omnidelta-demo", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"default_branch":"main","owner":{"login":"njts"},"permissions":{"push":true}}`)
	})
	mux.HandleFunc("/gw/repos/njts/omnidelta-demo/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asOwner = append(f.asOwner, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/gw"))
		f.mu.Unlock()
		io.WriteString(w, `{"sha":"abc","number":2,"html_url":"https://github.com/njts/omnidelta-demo/pull/2"}`)
	})
	mux.HandleFunc("GET /api/repos/njts/omnidelta-demo/installation", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
			http.Error(w, "need the app's JWT", http.StatusUnauthorized)
			return
		}
		if !f.installed {
			http.NotFound(w, r)
			return
		}
		if f.workflows {
			io.WriteString(w, `{"id":99,"permissions":{"contents":"write","workflows":"write"}}`)
			return
		}
		io.WriteString(w, `{"id":99}`)
	})
	mux.HandleFunc("POST /api/app/installations/99/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&f.tokenReq)
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"token":"ghs_installation"}`)
	})
	mux.HandleFunc("/api/repos/njts/omnidelta-demo/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token ghs_installation" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.asApp = append(f.asApp, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api"))
		f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/labels") && !strings.Contains(r.URL.Path, "/issues/") {
			http.Error(w, `{"message":"Validation Failed","errors":[{"code":"already_exists"}]}`, http.StatusUnprocessableEntity)
			return
		}
		io.WriteString(w, `{"sha":"abc","number":2,"html_url":"https://github.com/njts/omnidelta-demo/pull/2"}`)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}}, srv
}

func TestWriterActsAsTheAppWhenInstalled(t *testing.T) {
	saved := API
	t.Cleanup(func() { setAPI(saved) })
	k, _ := testKey(t)
	app := &App{ID: 7, Slug: "omnidelta", Name: "Omnidelta", key: k}
	f := &fakeHub{installed: true}
	c, srv := appServer(t, f)
	setAPI(srv.URL + "/api")
	ctx := context.Background()

	w, err := c.ForOwnedRepo(ctx, "njts", "omnidelta-demo", app, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if w.As != "omnidelta[bot]" || w.App != app || w.Note != "" {
		t.Fatalf("writer as %q, note %q", w.As, w.Note)
	}
	if _, err := w.CreateDraftPR(ctx, "t", "omnidelta/x", "b"); err != nil {
		t.Fatal(err)
	}
	if err := w.AddLabel(ctx, 2); err != nil {
		t.Fatalf("an existing label must not fail: %v", err)
	}
	if len(f.asApp) != 3 || len(f.asOwner) != 0 {
		t.Errorf("as app %v, through the connector %v", f.asApp, f.asOwner)
	}
	repos, _ := f.tokenReq["repositories"].([]any)
	perms, _ := f.tokenReq["permissions"].(map[string]any)
	if len(repos) != 1 || repos[0] != "omnidelta-demo" || perms["contents"] != "write" || len(perms) != 3 {
		t.Errorf("token request = %v", f.tokenReq)
	}
}

func TestWriterFallsBackWhenTheAppIsNotInstalled(t *testing.T) {
	saved := API
	t.Cleanup(func() { setAPI(saved) })
	k, _ := testKey(t)
	f := &fakeHub{installed: false}
	c, srv := appServer(t, f)
	setAPI(srv.URL + "/api")
	w, err := c.ForOwnedRepo(context.Background(), "njts", "omnidelta-demo", &App{ID: 7, Slug: "omnidelta", Name: "Omnidelta", key: k}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if w.As != "njts" || w.App != nil || !strings.Contains(w.Note, "install the Omnidelta app on njts/omnidelta-demo") {
		t.Fatalf("writer as %q, note %q", w.As, w.Note)
	}
	w.CreateDraftPR(context.Background(), "t", "h", "b")
	if len(f.asOwner) != 1 || len(f.asApp) != 0 {
		t.Errorf("through the connector %v, as app %v", f.asOwner, f.asApp)
	}
	// Without an app at all, the owner's connector writes.
	w, _ = c.ForOwnedRepo(context.Background(), "njts", "omnidelta-demo", nil, srv.Client())
	if w.As != "njts" || w.Note != "" {
		t.Errorf("writer as %q, note %q", w.As, w.Note)
	}
}

func setAPI(u string) { API = u }

func TestTokensAskForWorkflowsOnlyWhenGranted(t *testing.T) {
	saved := API
	t.Cleanup(func() { setAPI(saved) })
	k, _ := testKey(t)
	f := &fakeHub{installed: true, workflows: true}
	c, srv := appServer(t, f)
	setAPI(srv.URL + "/api")
	if _, err := c.ForOwnedRepo(context.Background(), "njts", "omnidelta-demo", &App{ID: 7, Slug: "omnidelta", Name: "Omnidelta", key: k}, srv.Client()); err != nil {
		t.Fatal(err)
	}
	perms, _ := f.tokenReq["permissions"].(map[string]any)
	if perms["workflows"] != "write" || len(perms) != 4 {
		t.Errorf("token request = %v", f.tokenReq)
	}
	if !Forbidden(&StatusError{Status: 403}) || Forbidden(&StatusError{Status: 404}) {
		t.Error("Forbidden")
	}
}
