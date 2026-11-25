// Package fly links apps to Fly.io and reads the user's Fly.io apps
// through the Machines API, with an org deploy token kept in the secrets
// folder. Deploys themselves run flyctl on a deploy worker (see
// workers.Deployer); this package never runs flyctl.
package fly

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Flyctl is the flyctl a deploy worker runs: a pinned release, checked
// against the checksum it was published with before it is used.
var Flyctl = struct{ Version, URL, SHA256 string }{
	Version: "0.5.17",
	URL:     "https://github.com/superfly/flyctl/releases/download/v0.5.17/flyctl_0.5.17_Linux_x86_64.tar.gz",
	SHA256:  "bccf8c989295a11d968fc9032fd385530ab1b024a2177aba8bbaf46ae544deb6",
}

// API is the Machines API.
var API = "https://api.machines.dev"

// Client reads the user's Fly.io apps.
type Client struct {
	HTTP      *http.Client
	TokenFile string // holds an org deploy token, from `fly tokens create org`
	Base      string // API when empty

	token string // used instead of TokenFile, to check a token before it is kept
}

// ErrNoToken means no Fly.io token is set up: nothing is deployed.
var ErrNoToken = errors.New("no Fly.io token: add one in Settings to deploy")

// Ready reports whether a token is set up.
func (c *Client) Ready() bool {
	t, err := c.Token()
	return err == nil && t != ""
}

// Token reads the token.
func (c *Client) Token() (string, error) {
	if c.token != "" {
		return c.token, nil
	}
	raw, err := os.ReadFile(c.TokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", fmt.Errorf("read the Fly.io token: %w", err)
	}
	t := strings.TrimSpace(string(raw))
	if t == "" {
		return "", ErrNoToken
	}
	return t, nil
}

// SaveToken stores a token in the secrets folder, readable only by the
// service.
func (c *Client) SaveToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, "\n\r") {
		return errors.New("that is not a Fly.io token")
	}
	return os.WriteFile(c.TokenFile, []byte(token+"\n"), 0o600)
}

// Auth is the Authorization header for a token: Fly's own tokens carry
// their scheme ("FlyV1 ..."), others are bearer tokens.
func Auth(token string) string {
	if strings.HasPrefix(token, "FlyV1 ") {
		return token
	}
	return "Bearer " + token
}

// App is one of the user's Fly.io apps.
type App struct {
	Name     string `json:"name"`
	Machines int    `json:"machines"`
}

// Apps lists the org's apps, by name.
func (c *Client) Apps(ctx context.Context, org string) ([]App, error) {
	var out struct {
		Apps []struct {
			Name         string `json:"name"`
			MachineCount int    `json:"machine_count"`
		} `json:"apps"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/v1/apps?org_slug="+url.QueryEscape(org), nil, &out); err != nil {
		return nil, err
	}
	apps := make([]App, 0, len(out.Apps))
	for _, a := range out.Apps {
		apps = append(apps, App{Name: a.Name, Machines: a.MachineCount})
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	return apps, nil
}

// Exists reports whether an app of that name exists anywhere on Fly.io the
// token can see; app names are global.
func (c *Client) Exists(ctx context.Context, name string) (bool, error) {
	code, err := c.call(ctx, http.MethodGet, "/v1/apps/"+url.PathEscape(name), nil, nil)
	if code == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

func (c *Client) call(ctx context.Context, method, p string, in, out any) (int, error) {
	token, err := c.Token()
	if err != nil {
		return 0, err
	}
	base := strings.TrimSuffix(c.Base, "/")
	if base == "" {
		base = API
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+p, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", Auth(token))
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("fly.io: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(b))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return resp.StatusCode, fmt.Errorf("fly.io answered HTTP %d: %s", resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("fly.io: %w", err)
		}
	}
	return resp.StatusCode, nil
}

var (
	nameRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$`)
	configRE = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// ValidName reports whether s can be a Fly.io app or org name. Names go
// into flyctl's arguments, so nothing else is accepted.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// ValidConfig reports whether s is a safe path to a fly.toml in a repo.
func ValidConfig(s string) bool {
	return s == "" || configRE.MatchString(s) && !strings.Contains(s, "..") && !strings.HasPrefix(s, "/")
}

// Name turns a repo's name into an app name: lowercase letters, digits and
// hyphens.
func Name(repo string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(repo) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 50 {
		s = strings.Trim(s[:50], "-")
	}
	if len(s) < 2 {
		s = "app-" + s
	}
	return s
}

// Config is a fly.toml in a repo and the app it deploys.
type Config struct {
	Path string // relative to the repo's root
	App  string
}

var appRE = regexp.MustCompile(`^\s*app\s*=\s*["']([a-z0-9][a-z0-9-]*[a-z0-9])["']`)

// FindConfigs lists the fly.toml files in a repo, the shallowest first,
// with the app each one names.
func FindConfigs(fsys fs.FS) []Config {
	var out []Config
	fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "vendor" || strings.Count(p, "/") >= 3) {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() != "fly.toml" {
			return nil
		}
		f, err := fsys.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(strings.TrimSpace(line), "[") {
				break // app is a top-level key
			}
			if m := appRE.FindStringSubmatch(line); m != nil {
				out = append(out, Config{Path: p, App: m[1]})
				break
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Count(out[i].Path, "/") < strings.Count(out[j].Path, "/") || path.Dir(out[i].Path) < path.Dir(out[j].Path) && strings.Count(out[i].Path, "/") == strings.Count(out[j].Path, "/")
	})
	return out
}

// Check reports whether token can list the org's apps, without keeping it.
func (c *Client) Check(ctx context.Context, org, token string) error {
	probe := &Client{HTTP: c.HTTP, Base: c.Base, TokenFile: ""}
	probe.token = token
	_, err := probe.Apps(ctx, org)
	return err
}
