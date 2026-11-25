package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const schema = `{"type":"object","properties":{"version":{"type":"string"}},"required":["version"]}`

func tokenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude_token")
	if err := os.WriteFile(p, []byte("sk-ant-oat-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeClaude writes a script that prints out and exits with code.
func fakeClaude(t *testing.T, out string, code int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake")
	}
	p := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF'\n" + out + "\nEOF\nexit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestArgsCarryGuardsAndNeverBare(t *testing.T) {
	r := Runner{Model: "claude-haiku-5-5"}
	args := r.ExtractArgs("prompt", json.RawMessage(schema))
	if slices.Contains(args, "--bare") {
		t.Fatal("--bare must never be passed: it ignores CLAUDE_CODE_OAUTH_TOKEN")
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--strict-mcp-config", "--setting-sources user", `--settings {"disableAllHooks":true}`, "--no-session-persistence", "--output-format json", "--model claude-haiku-5-5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %q", want, args)
		}
	}
	i := slices.Index(args, "--tools")
	if i < 0 || args[i+1] != "" {
		t.Errorf(`want --tools "" (no built-in tools), got %q`, args)
	}
}

func TestEnvStripsCompetingCredentials(t *testing.T) {
	r := Runner{TokenFile: tokenFile(t)}
	env, err := r.Env([]string{
		"PATH=/usr/bin",
		"ANTHROPIC_API_KEY=sk-ant-api",
		"ANTHROPIC_AUTH_TOKEN=x",
		"ANTHROPIC_BASE_URL=https://evil.example",
		"CLAUDE_CODE_OAUTH_TOKEN=stale",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL":
			t.Errorf("%s reached the claude environment", k)
		case "CLAUDE_CODE_OAUTH_TOKEN":
			if v != "sk-ant-oat-test" {
				t.Errorf("token = %q, want the file's token", v)
			}
		}
	}
	if !slices.Contains(env, "PATH=/usr/bin") || !slices.Contains(env, "DISABLE_AUTOUPDATER=1") {
		t.Errorf("env = %q", env)
	}
}

func TestEnvRejectsEmptyToken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "empty")
	os.WriteFile(p, []byte("\n"), 0o600)
	if _, err := (Runner{TokenFile: p}).Env(nil); err == nil {
		t.Fatal("empty token accepted")
	}
}

func TestExtract(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		code    int
		wantErr string
		want    string
	}{
		{name: "ok", out: `{"is_error":false,"result":"","structured_output":{"version":"4.18.1"},"modelUsage":{"claude-haiku-5-5":{}}}`, want: `{"version":"4.18.1"}`},
		{name: "is_error", out: `{"is_error":true,"result":"Not logged in"}`, code: 1, wantErr: "Not logged in"},
		{name: "no structured output", out: `{"is_error":false,"result":"I can't"}`, wantErr: "no structured output"},
		{name: "garbage", out: `not json`, code: 2, wantErr: "claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Runner{Bin: fakeClaude(t, tt.out, tt.code), TokenFile: tokenFile(t), Model: "claude-haiku-5-5"}
			res, err := r.Extract(context.Background(), "p", []byte("input"), json.RawMessage(schema))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(res.Structured) != tt.want {
				t.Errorf("Structured = %s, want %s", res.Structured, tt.want)
			}
			if len(res.Models) != 1 || res.Models[0] != "claude-haiku-5-5" {
				t.Errorf("Models = %v", res.Models)
			}
		})
	}
}

func TestExtractRejectsOversizedInput(t *testing.T) {
	r := Runner{TokenFile: tokenFile(t)}
	if _, err := r.Extract(context.Background(), "p", make([]byte, MaxInput+1), json.RawMessage(schema)); err == nil {
		t.Fatal("oversized input accepted")
	}
}
