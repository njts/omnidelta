// Package claude runs Claude Code in headless mode (claude -p) with the
// guards Omnidelta requires on every Sprite.
//
// Rules this package enforces:
//   - authenticate with exactly one credential, read from a file: a
//     subscription token (CLAUDE_CODE_OAUTH_TOKEN) or a Console API key
//     (ANTHROPIC_API_KEY); strip every other credential from the
//     environment, so nothing outranks or redirects the chosen one;
//   - never pass --bare: bare mode ignores CLAUDE_CODE_OAUTH_TOKEN;
//   - never load settings, hooks or MCP servers from the working directory.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// MaxInput is Claude Code's cap on piped stdin.
const MaxInput = 10 << 20

// GuardFlags keep a run from loading anything from the directory it runs
// in: no project settings, hooks, MCP servers or saved session.
func GuardFlags() []string {
	return []string{
		"--strict-mcp-config",
		"--setting-sources", "user",
		"--settings", `{"disableAllHooks":true}`,
		"--no-session-persistence",
	}
}

// blockedEnv are variables that would override the OAuth token or send
// requests elsewhere. They never reach a claude process.
var blockedEnv = map[string]bool{
	"ANTHROPIC_API_KEY":       true,
	"ANTHROPIC_AUTH_TOKEN":    true,
	"ANTHROPIC_BASE_URL":      true,
	"CLAUDE_CODE_OAUTH_TOKEN": true, // replaced with the credential from its file
	"CLAUDE_CODE_USE_BEDROCK": true,
	"CLAUDE_CODE_USE_VERTEX":  true,
	"CLAUDE_CODE_USE_FOUNDRY": true,
}

// Runner runs claude -p.
type Runner struct {
	Bin       string        // path to claude; "claude" when empty
	TokenFile string        // file holding CLAUDE_CODE_OAUTH_TOKEN
	KeyFile   string        // file holding a Console API key, used instead of TokenFile when set
	Model     string        // full model ID, e.g. "claude-haiku-5-5"
	ModelOf   func() string // the model as the settings name it now; Model when nil
	Timeout   time.Duration // per run; 3 minutes when zero
}

// model is the model for the next run.
func (r Runner) model() string {
	if r.ModelOf != nil {
		if m := r.ModelOf(); m != "" {
			return m
		}
	}
	return r.Model
}

// Credential reads the install's one Claude credential and returns it as
// the variable Claude Code reads it from: the API key when a key file is
// set, the subscription token otherwise.
func Credential(tokenFile, keyFile string) (string, error) {
	name, file, what := "CLAUDE_CODE_OAUTH_TOKEN", tokenFile, "Claude token"
	if keyFile != "" {
		name, file, what = "ANTHROPIC_API_KEY", keyFile, "Anthropic API key"
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read the %s: %w", what, err)
	}
	v := strings.TrimSpace(string(raw))
	if v == "" {
		return "", fmt.Errorf("the %s file is empty", what)
	}
	return name + "=" + v, nil
}

// Result is a finished run.
type Result struct {
	Structured json.RawMessage // the JSON that matched the schema
	Models     []string        // models that answered
	Duration   time.Duration
}

// ExtractArgs are the arguments for a tool-less run that must return JSON
// matching schema. The input arrives on stdin.
func (r Runner) ExtractArgs(prompt string, schema json.RawMessage) []string {
	args := []string{"-p", prompt, "--model", r.model(), "--tools", ""}
	args = append(args, GuardFlags()...)
	return append(args, "--output-format", "json", "--json-schema", string(schema))
}

// Env is parent without blocked variables, plus the one credential and the
// switches that stop auto-updates and non-essential traffic.
func (r Runner) Env(parent []string) ([]string, error) {
	cred, err := Credential(r.TokenFile, r.KeyFile)
	if err != nil {
		return nil, err
	}
	env := make([]string, 0, len(parent)+3)
	for _, kv := range parent {
		k, _, _ := strings.Cut(kv, "=")
		if !blockedEnv[k] {
			env = append(env, kv)
		}
	}
	return append(env,
		cred,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
	), nil
}

// output is the part of `claude -p --output-format json` we read.
type output struct {
	IsError    bool                       `json:"is_error"`
	Result     string                     `json:"result"`
	Structured json.RawMessage            `json:"structured_output"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
}

// Extract runs a tool-less claude -p in an empty directory with input on
// stdin and returns the JSON that matches schema.
func (r Runner) Extract(ctx context.Context, prompt string, input []byte, schema json.RawMessage) (Result, error) {
	if len(input) > MaxInput {
		return Result{}, fmt.Errorf("input is %d bytes; claude -p accepts at most %d", len(input), MaxInput)
	}
	if !json.Valid(schema) {
		return Result{}, errors.New("schema is not valid JSON")
	}
	env, err := r.Env(os.Environ())
	if err != nil {
		return Result{}, err
	}
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dir, err := os.MkdirTemp("", "omnidelta-claude-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)

	bin := r.Bin
	if bin == "" {
		bin = "claude"
	}
	cmd := exec.CommandContext(ctx, bin, r.ExtractArgs(prompt, schema)...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	start := time.Now()
	runErr := cmd.Run()
	res := Result{Duration: time.Since(start)}

	var out output
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		if runErr != nil {
			return res, fmt.Errorf("claude: %w: %s", runErr, firstLine(stderr.String(), stdout.String()))
		}
		return res, fmt.Errorf("claude: unreadable output: %w", err)
	}
	if runErr != nil || out.IsError {
		return res, fmt.Errorf("claude failed: %s", firstLine(out.Result, stderr.String()))
	}
	if len(out.Structured) == 0 || string(out.Structured) == "null" {
		return res, errors.New("claude returned no structured output")
	}
	res.Structured = out.Structured
	for m := range out.ModelUsage {
		res.Models = append(res.Models, m)
	}
	sort.Strings(res.Models)
	return res, nil
}

func firstLine(candidates ...string) string {
	for _, c := range candidates {
		if c = strings.TrimSpace(c); c != "" {
			line, _, _ := strings.Cut(c, "\n")
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	return "no output"
}
