// Package doctor checks, from inside the main Sprite, that every connector,
// the Claude token and the Sprites token work. It makes one small call each.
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
)

// Status of one check.
type Status string

const (
	OK   Status = "ok"
	Fail Status = "FAIL"
	Skip Status = "skip"
)

// Result of one check.
type Result struct {
	Name   string
	Status Status
	Detail string
}

// Config says what to check.
type Config struct {
	Gateway          *gateway.Client
	Claude           claude.Runner
	SpritesTokenFile string
	SpritesAPI       string // "https://api.sprites.dev"
	MainSprite       string // "omnidelta-main"
	HTTP             *http.Client
}

// need says whether a missing connector counts as a failure.
type need int

const (
	required need = iota
	optional      // a missing connector is reported but not counted as a failure
)

// Run performs every check in order.
func Run(ctx context.Context, cfg Config) []Result {
	var out []Result
	conns, err := cfg.Gateway.Connections(ctx)
	if err != nil {
		out = append(out, Result{"gateway", Fail, err.Error()})
	} else {
		out = append(out, Result{"gateway", OK, "connected: " + strings.Join(gateway.Providers(conns), ", ")})
	}

	connector := func(provider string, n need, hint string, call func(context.Context) (string, error)) {
		if _, ok := conns[provider]; !ok {
			if n == optional {
				out = append(out, Result{provider, Skip, "not connected (" + hint + ")"})
			} else {
				out = append(out, Result{provider, Fail, "not connected: " + hint})
			}
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		detail, err := call(cctx)
		if err != nil {
			out = append(out, Result{provider, Fail, err.Error()})
			return
		}
		out = append(out, Result{provider, OK, detail})
	}

	g := cfg.Gateway
	connector("typesafe", required, "add the TypeSafeAI connector", func(ctx context.Context) (string, error) {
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
		return "models: " + strings.Join(names, ", "), nil
	})
	connector("pinecone", required, "add the Pinecone connector", func(ctx context.Context) (string, error) {
		var r struct {
			Indexes []struct{ Name string } `json:"indexes"`
		}
		if err := g.JSON(ctx, "pinecone", http.MethodGet, "/indexes", nil, &r); err != nil {
			return "", err
		}
		return fmt.Sprintf("%d indexes", len(r.Indexes)), nil
	})
	connector("tigris", required, "add the Tigris connector", func(ctx context.Context) (string, error) {
		var r struct {
			Verified bool `json:"credential_verified"`
		}
		if err := g.JSON(ctx, "tigris", http.MethodGet, "/_sprites/verify", nil, &r); err != nil {
			return "", err
		}
		if !r.Verified {
			return "", errors.New("credential not verified")
		}
		return "credential verified", nil
	})
	connector("exa", required, "add the Exa connector", func(ctx context.Context) (string, error) {
		var r struct {
			Results []struct{ URL string } `json:"results"`
		}
		in := map[string]any{"query": "Fly.io Sprites documentation", "numResults": 1, "type": "auto", "stream": false}
		if err := g.JSON(ctx, "exa", http.MethodPost, "/search", in, &r); err != nil {
			return "", err
		}
		return fmt.Sprintf("search returned %d result", len(r.Results)), nil
	})
	connector("github", required, "add the GitHub connector with name prefix omnidelta-main", func(ctx context.Context) (string, error) {
		var r struct {
			Login string `json:"login"`
		}
		if err := g.JSON(ctx, "github", http.MethodGet, "/user", nil, &r); err != nil {
			return "", err
		}
		return "authorized", nil
	})
	connector("slack_bot", optional, "used for Slack alerts", func(context.Context) (string, error) { return "connected", nil })
	connector("agentmail", optional, "used for the email inbox", func(context.Context) (string, error) { return "connected", nil })

	out = append(out, checkClaude(ctx, cfg.Claude))
	out = append(out, checkSprites(ctx, cfg))
	return out
}

func checkClaude(ctx context.Context, r claude.Runner) Result {
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)
	res, err := r.Extract(ctx, "Set ok to true.", []byte("health check"), schema)
	if err != nil {
		return Result{"claude", Fail, err.Error()}
	}
	return Result{"claude", OK, fmt.Sprintf("%s answered in %.1fs", strings.Join(res.Models, ", "), res.Duration.Seconds())}
}

func checkSprites(ctx context.Context, cfg Config) Result {
	raw, err := os.ReadFile(cfg.SpritesTokenFile)
	if err != nil {
		return Result{"sprites", Fail, "read token: " + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.SpritesAPI+"/v1/sprites?prefix="+cfg.MainSprite, nil)
	if err != nil {
		return Result{"sprites", Fail, err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(raw)))
	resp, err := cfg.HTTP.Do(req)
	if err != nil {
		return Result{"sprites", Fail, err.Error()}
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return Result{"sprites", Fail, fmt.Sprintf("API answered HTTP %d", resp.StatusCode)}
	}
	return Result{"sprites", OK, "token accepted"}
}
