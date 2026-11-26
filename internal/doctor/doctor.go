// Package doctor checks, from inside the main Sprite, what Omnidelta can
// use: each connector, the Claude credential and the Sprites token. It
// makes one small call each. Only GitHub and Claude are required; without
// any other, Omnidelta falls back and says what it does instead.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/claude"
	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/pinecone"
)

// Status of one check.
type Status string

const (
	OK      Status = "ok"
	Missing Status = "missing" // not set up
	Fail    Status = "failing" // set up, but the call failed
)

// Result of one check.
type Result struct {
	Key      string // github, claude, typesafe, pinecone, tigris, exa, sprites or fly
	Name     string
	Role     string // what Omnidelta uses it for
	Required bool
	Status   Status
	Detail   string // what the call returned, or why it failed
	Fallback string // what Omnidelta does without it
	Via      string // ViaConnector or ViaSprite: how Omnidelta reaches it
}

// How Omnidelta reaches a service.
const (
	ViaConnector = "connector" // through a Sprites connector: its credential never reaches this Sprite
	ViaSprite    = "sprite"    // with a credential kept on this Sprite, as no connector can carry it
)

// Config says what to check.
type Config struct {
	Gateway          *gateway.Client
	Claude           claude.Runner
	SpritesTokenFile string
	SpritesAPI       string // "https://api.sprites.dev"
	MainSprite       string // the main Sprite's name, which connectors are granted to by prefix
	HTTP             *http.Client

	// Fly.io: whether a token is set up, and one call with it. Nil means
	// it is not checked.
	FlyReady func() bool
	FlyCheck func(ctx context.Context) (string, error)
}

// Checks are what is checked, in order.
var Checks = []Result{
	{Key: "github", Name: "GitHub", Required: true, Role: "Reads your repos, and opens draft pull requests on the ones you own.", Via: ViaConnector},
	{Key: "claude", Name: "Claude", Required: true, Role: "Reads release notes into changes, and drafts fixes.", Via: ViaSprite},
	{Key: "typesafe", Name: "TypeSafe AI (Jev)", Role: "Judges sources, verdicts and reachability, with a probability for each.",
		Fallback: "Claude answers the same questions.", Via: ViaConnector},
	{Key: "pinecone", Name: "Pinecone", Role: "Finds the code a change is about by meaning, when no line names what changed. Jev then judges what it finds.",
		Fallback: "Changes are found in the code by the names and versions they give.", Via: ViaConnector},
	{Key: "tigris", Name: "Tigris", Role: "Keeps page snapshots and test logs.", Fallback: "They are kept on the Sprite's disk.", Via: ViaConnector},
	{Key: "exa", Name: "Exa", Role: "Searches the web for official sources the registries do not name.",
		Fallback: "Sources come from registries, repos and known pages only.", Via: ViaConnector},
	{Key: "sprites", Name: "Sprites API token", Role: "Creates the worker Sprites that draft fixes and run tests.",
		Fallback: "Changes are judged, but no fix is drafted.", Via: ViaSprite},
	{Key: "fly", Name: "Fly.io token", Role: "Deploys apps to Fly.io, after an auto-update merges and with Deploy to Fly.io.",
		Fallback: "Nothing is deployed: auto-update stops at the merge.", Via: ViaSprite},
}

// Failed counts the required checks that did not pass, and the optional
// ones that are set up but fail.
func Failed(results []Result) int {
	n := 0
	for _, r := range results {
		if r.Status == Fail || r.Required && r.Status != OK {
			n++
		}
	}
	return n
}

// Run performs every check in order.
func Run(ctx context.Context, cfg Config) []Result {
	conns, connErr := cfg.Gateway.Connections(ctx)
	g := cfg.Gateway
	var out []Result
	for _, c := range Checks {
		r := c
		switch c.Key {
		case "claude":
			r.Status, r.Detail = checkClaude(ctx, cfg.Claude)
		case "sprites":
			r.Status, r.Detail = checkSprites(ctx, cfg)
		case "fly":
			if cfg.FlyReady == nil {
				continue
			}
			r.Status, r.Detail = checkFly(ctx, cfg)
		default:
			r.Status, r.Detail = connector(ctx, conns, connErr, c.Key, cfg.MainSprite, calls(g)[c.Key])
		}
		out = append(out, r)
	}
	return out
}

func connector(ctx context.Context, conns map[string]gateway.Connection, connErr error, provider, sprite string, call func(context.Context) (string, error)) (Status, string) {
	if connErr != nil {
		return Fail, "the connectors could not be listed: " + connErr.Error()
	}
	if _, ok := conns[provider]; !ok {
		return Missing, fmt.Sprintf("Not connected. Add it under Sprites, Connectors in the Fly dashboard, with the access policy name prefix %s.", sprite)
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	detail, err := call(cctx)
	if err != nil {
		return Fail, err.Error()
	}
	return OK, detail
}

// calls are the one small request made to each connector.
func calls(g *gateway.Client) map[string]func(context.Context) (string, error) {
	return map[string]func(context.Context) (string, error){
		"github": func(ctx context.Context) (string, error) {
			var r struct {
				Login string `json:"login"`
			}
			if err := g.JSON(ctx, "github", http.MethodGet, "/user", nil, &r); err != nil {
				return "", err
			}
			return "Signed in as " + r.Login + ".", nil
		},
		"typesafe": func(ctx context.Context) (string, error) {
			var r struct {
				Models []struct{ Name string } `json:"models"`
			}
			if err := g.JSON(ctx, "typesafe", http.MethodGet, "/v1/models", nil, &r); err != nil {
				return "", err
			}
			var names []string
			for _, m := range r.Models {
				names = append(names, m.Name)
			}
			return "Models: " + strings.Join(names, ", ") + ".", nil
		},
		"pinecone": func(ctx context.Context) (string, error) {
			c := pinecone.NewClient(g)
			st, err := c.Stats(ctx)
			if err != nil {
				return "", err
			}
			if !st.Exists {
				return fmt.Sprintf("Connected. The index %s is made at the next check.", c.Name()), nil
			}
			apps := "apps"
			if len(st.Namespaces) == 1 {
				apps = "app"
			}
			return fmt.Sprintf("Index %s holds %s pieces of code from %d %s.", c.Name(), thousands(st.Total), len(st.Namespaces), apps), nil
		},
		"tigris": func(ctx context.Context) (string, error) {
			var r struct {
				Verified bool `json:"credential_verified"`
			}
			if err := g.JSON(ctx, "tigris", http.MethodGet, "/_sprites/verify", nil, &r); err != nil {
				return "", err
			}
			if !r.Verified {
				return "", errors.New("the credential is not verified")
			}
			return "Credential verified.", nil
		},
		"exa": func(ctx context.Context) (string, error) {
			var r struct {
				Results []struct{ URL string } `json:"results"`
			}
			in := map[string]any{"query": "Fly.io Sprites documentation", "numResults": 1, "type": "auto", "stream": false}
			if err := g.JSON(ctx, "exa", http.MethodPost, "/search", in, &r); err != nil {
				return "", err
			}
			return fmt.Sprintf("A test search returned %d result.", len(r.Results)), nil
		},
	}
}

func checkClaude(ctx context.Context, r claude.Runner) (Status, string) {
	if r.TokenFile == "" && r.KeyFile == "" {
		return Missing, "No credential. Put a subscription token (from claude setup-token) in secrets/claude_token, or a Console API key in secrets/anthropic_api_key: one, not both."
	}
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)
	res, err := r.Extract(ctx, "Set ok to true.", []byte("health check"), schema)
	if err != nil {
		// Claude's own words, such as a usage limit and when it resets, as a sentence.
		msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), "claude failed: "))
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
		return Fail, msg
	}
	kind := "subscription token"
	if r.KeyFile != "" {
		kind = "API key"
	}
	return OK, fmt.Sprintf("%s answered in %.1fs, with the %s.", strings.Join(res.Models, ", "), res.Duration.Seconds(), kind)
}

func checkFly(ctx context.Context, cfg Config) (Status, string) {
	if !cfg.FlyReady() {
		return Missing, "No token. Create one with fly tokens create org, and add it here."
	}
	detail, err := cfg.FlyCheck(ctx)
	if err != nil {
		return Fail, err.Error()
	}
	return OK, detail
}

func checkSprites(ctx context.Context, cfg Config) (Status, string) {
	raw, err := os.ReadFile(cfg.SpritesTokenFile)
	if errors.Is(err, os.ErrNotExist) || err == nil && strings.TrimSpace(string(raw)) == "" {
		return Missing, "No token. Put a Sprites token in secrets/sprites_token."
	}
	if err != nil {
		return Fail, "read the token: " + err.Error()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.SpritesAPI+"/v1/sprites?prefix="+cfg.MainSprite, nil)
	if err != nil {
		return Fail, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(raw)))
	resp, err := cfg.HTTP.Do(req)
	if err != nil {
		return Fail, err.Error()
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return Fail, fmt.Sprintf("The Sprites API answered HTTP %d.", resp.StatusCode)
	}
	return OK, "Token accepted."
}

// thousands writes n with a comma between each group of three digits, as the pages do.
func thousands(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
