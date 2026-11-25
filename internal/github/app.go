package github

import (
	"bytes"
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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// API is GitHub's REST API, called directly when acting as the app.
var API = "https://api.github.com"

// App is Omnidelta's own GitHub App. Pull requests and commits made with it
// show as <slug>[bot], not as the person who set Omnidelta up.
type App struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	HTMLURL string `json:"html_url"`
	Owner   string `json:"owner"`

	key *rsa.PrivateKey
}

// The app's files in the secrets folder, readable by their owner only.
const (
	appFile = "github_app.json"
	keyFile = "github_app.pem"
)

var (
	// ErrNoApp means no Omnidelta app is set up.
	ErrNoApp = errors.New("github: no Omnidelta app is set up")
	// ErrNotInstalled means the app is not installed on the repo.
	ErrNotInstalled = errors.New("github: the Omnidelta app is not installed on this repo")
)

// BotName is how GitHub shows the app's work.
func (a *App) BotName() string { return a.Slug + "[bot]" }

// InstallURL is where the owner picks the repos the app may write to.
func (a *App) InstallURL() string {
	return "https://github.com/apps/" + url.PathEscape(a.Slug) + "/installations/new"
}

// SettingsURL is where the owner changes the app's name, logo and colour.
func (a *App) SettingsURL() string {
	return "https://github.com/settings/apps/" + url.PathEscape(a.Slug)
}

// LoadApp reads the app from the secrets folder.
func LoadApp(dir string) (*App, error) {
	b, err := os.ReadFile(filepath.Join(dir, appFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoApp
	}
	if err != nil {
		return nil, err
	}
	var a App
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("github app: %w", err)
	}
	pemBytes, err := os.ReadFile(filepath.Join(dir, keyFile))
	if err != nil {
		return nil, fmt.Errorf("github app key: %w", err)
	}
	if a.key, err = parseKey(pemBytes); err != nil {
		return nil, err
	}
	if a.ID == 0 || a.Slug == "" {
		return nil, errors.New("github app: the saved details are incomplete")
	}
	return &a, nil
}

func parseKey(b []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("github app key: not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github app key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github app key: not an RSA key")
	}
	return rk, nil
}

// Conversion is GitHub's answer once an app made from a manifest exists.
type Conversion struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	HTMLURL string `json:"html_url"`
	PEM     string `json:"pem"`
	Owner   struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// ConvertManifest exchanges the code GitHub returns after creating an app
// from a manifest for the app's details and private key. A code works once,
// within an hour, and needs no other credential.
func ConvertManifest(ctx context.Context, hc *http.Client, api, code string) (Conversion, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api+"/app-manifests/"+url.PathEscape(code)+"/conversions", nil)
	if err != nil {
		return Conversion{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return Conversion{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Conversion{}, fmt.Errorf("github: finishing the app: HTTP %d: %s", resp.StatusCode, firstLine(string(body)))
	}
	var c Conversion
	if err := json.Unmarshal(body, &c); err != nil {
		return Conversion{}, err
	}
	if c.ID == 0 || c.PEM == "" {
		return Conversion{}, errors.New("github: the new app came back without its key")
	}
	return c, nil
}

// SaveApp writes the app's details and private key to the secrets folder,
// readable by their owner only. Nothing else from the conversion is kept.
func SaveApp(dir string, c Conversion) (*App, error) {
	key, err := parseKey([]byte(c.PEM))
	if err != nil {
		return nil, err
	}
	a := &App{ID: c.ID, Slug: c.Slug, Name: c.Name, HTMLURL: c.HTMLURL, Owner: c.Owner.Login, key: key}
	details, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, keyFile), []byte(c.PEM), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, appFile), details, 0o600); err != nil {
		return nil, err
	}
	return a, nil
}

// jwt is the app's own short-lived proof of identity, signed with its key.
func (a *App) jwt(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.ID, 10)})
	if err != nil {
		return "", err
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// InstallationToken returns a token that acts as the app on owner/repo
// only, with write access to its contents, pull requests and issues, for an
// hour. It is never stored.
func (a *App) InstallationToken(ctx context.Context, hc *http.Client, api, owner, repo string) (string, error) {
	jwt, err := a.jwt(time.Now())
	if err != nil {
		return "", err
	}
	var inst struct {
		ID          int64             `json:"id"`
		Permissions map[string]string `json:"permissions"`
	}
	status, err := callJSON(ctx, hc, http.MethodGet, api+repoPath(owner, repo)+"/installation", "Bearer "+jwt, nil, &inst)
	if status == http.StatusNotFound {
		return "", ErrNotInstalled
	}
	if err != nil {
		return "", err
	}
	var tok struct {
		Token string `json:"token"`
	}
	perms := map[string]string{"contents": "write", "pull_requests": "write", "issues": "write"}
	// Changing a CI workflow file needs its own permission; it is asked
	// for only when the installation has granted it.
	if inst.Permissions["workflows"] == "write" {
		perms["workflows"] = "write"
	}
	body := map[string]any{
		"repositories": []string{repo},
		"permissions":  perms,
	}
	if _, err := callJSON(ctx, hc, http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", api, inst.ID), "Bearer "+jwt, body, &tok); err != nil {
		return "", err
	}
	if tok.Token == "" {
		return "", errors.New("github: no installation token")
	}
	return tok.Token, nil
}

// callJSON sends a JSON request straight to GitHub and decodes a 2xx answer.
func callJSON(ctx context.Context, hc *http.Client, method, u, auth string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", auth)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return resp.StatusCode, &StatusError{Status: resp.StatusCode, Body: firstLine(string(snippet))}
	}
	if out == nil {
		_, err := io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, err
	}
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
}

// StatusError is a non-2xx answer from GitHub itself.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("github: HTTP %d: %s", e.Status, e.Body) }

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// AppHolder holds the app, which can appear while the service runs, once
// it is set up from the Settings page.
type AppHolder struct{ p atomic.Pointer[App] }

// Get returns the app, or nil when none is set up.
func (h *AppHolder) Get() *App {
	if h == nil {
		return nil
	}
	return h.p.Load()
}

// Set makes a the app used from now on.
func (h *AppHolder) Set(a *App) { h.p.Store(a) }
