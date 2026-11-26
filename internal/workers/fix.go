package workers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/claude"
)

// FixDomains are all a fix worker may reach: Claude Code, with a
// subscription token or an API key, needs only the API.
var FixDomains = []string{"api.anthropic.com"}

// ErrNoChange means Claude made no change to the repo.
var ErrNoChange = errors.New("the fix worker changed nothing")

// Fixer drafts code changes on fix workers.
type Fixer struct {
	Factory   Factory
	TokenFile string // holds the Claude token; read per run, passed with one command
	KeyFile   string // holds a Console API key, used instead of TokenFile when set
	Model     string
	Turns     int // the most turns a fix may take; 40 when zero
	// Options, when set, name the model and turns as the settings have them now.
	Options func() (model string, turns int)
}

// options are the model and turns for the next fix.
func (f *Fixer) options() (string, int) {
	model, turns := f.Model, f.Turns
	if f.Options != nil {
		model, turns = f.Options()
	}
	if turns == 0 {
		turns = 40
	}
	return model, turns
}

// Patch is a change to a repo.
type Patch struct {
	Files   map[string][]byte // the new content of each added or changed file
	Deleted []string
	Diff    string // the unified diff, for review
	Stat    string // the diff's summary by file
	Notes   string // what Claude said it did
	Model   string
}

// Changed lists every path the patch touches.
func (p Patch) Changed() []string {
	out := make([]string, 0, len(p.Files)+len(p.Deleted))
	for f := range p.Files {
		out = append(out, f)
	}
	return append(out, p.Deleted...)
}

// maxRepo is the largest packed repo a worker takes: a command's input is
// at most 10 MiB.
const maxRepo = 9 << 20

// Fix runs Claude Code on a fix worker with prompt, in a copy of the repo at
// dir, and returns what it changed. progress hears each step.
func (f *Fixer) Fix(ctx context.Context, id, dir, prompt string, progress func(string)) (Patch, error) {
	cred, err := claude.Credential(f.TokenFile, f.KeyFile)
	if err != nil {
		return Patch{}, err
	}
	repo, err := tarDir(dir, maxRepo)
	if err != nil {
		return Patch{}, err
	}
	progress("Starting a fix worker")
	m, err := f.Factory.New(ctx, workerName("od-fix", id), FixDomains)
	if err != nil {
		return Patch{}, err
	}
	defer m.Delete(context.WithoutCancel(ctx))

	progress("Copying the repo to the fix worker")
	if err := must(m.Run(ctx, BaseEnv, "", bytes.NewReader(repo), "bash", "-c", "mkdir -p "+RepoDir+" && tar -xzf - -C "+RepoDir)); err != nil {
		return Patch{}, fmt.Errorf("copy the repo: %w", err)
	}
	// A baseline commit, so the change is exactly what Claude did.
	if err := must(m.Run(ctx, BaseEnv, RepoDir, nil, "bash", "-c",
		"git init -q && git add -A && git -c user.name=omnidelta -c user.email=omnidelta@localhost commit -qm baseline")); err != nil {
		return Patch{}, fmt.Errorf("baseline commit: %w", err)
	}

	progress("Claude is drafting the change")
	env := append(append([]string{}, BaseEnv...), cred, "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	model, turns := f.options()
	out, err := m.Run(runCtx, env, RepoDir, nil, "claude", ClaudeArgs(prompt, model, turns)...)
	if err != nil {
		return Patch{}, err
	}
	var result struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	if json.Unmarshal(out.Stdout, &result) != nil || out.Code != 0 || result.IsError {
		return Patch{}, fmt.Errorf("Claude Code stopped (exit %d): %s", out.Code, firstLines(string(out.Stderr)+string(out.Stdout), 4))
	}

	progress("Reading the change")
	patch := Patch{Notes: strings.TrimSpace(result.Result), Model: model}
	status, err := m.Run(ctx, BaseEnv, RepoDir, nil, "bash", "-c", "git add -A && git diff --cached --name-status --no-renames")
	if err != nil || status.Code != 0 {
		return Patch{}, fmt.Errorf("list the change: %v %s", err, status.Stderr)
	}
	var changed []string
	for _, line := range strings.Split(strings.TrimSpace(string(status.Stdout)), "\n") {
		st, file, ok := strings.Cut(line, "\t")
		switch {
		case !ok:
		case st == "D":
			patch.Deleted = append(patch.Deleted, file)
		default:
			changed = append(changed, file)
		}
	}
	if len(changed) == 0 && len(patch.Deleted) == 0 {
		return Patch{}, ErrNoChange
	}
	stat, _ := m.Run(ctx, BaseEnv, RepoDir, nil, "git", "diff", "--cached", "--stat")
	patch.Stat = strings.TrimSpace(string(stat.Stdout))
	diff, _ := m.Run(ctx, BaseEnv, RepoDir, nil, "git", "diff", "--cached")
	patch.Diff = firstBytes(string(diff.Stdout), 200<<10)
	files, err := m.Run(ctx, BaseEnv, RepoDir, nil, "bash", "-c", "git diff --cached --name-only -z --no-renames --diff-filter=ACMRT | xargs -0 -r tar -czf - --")
	if err != nil || files.Code != 0 {
		return Patch{}, fmt.Errorf("read the changed files: %v %s", err, files.Stderr)
	}
	if patch.Files, err = untarFiles(files.Stdout, 16<<20); err != nil {
		return Patch{}, err
	}
	return patch, nil
}

// ClaudeArgs are the fix worker's Claude Code flags: file tools only, no
// shell, edits accepted without asking, and nothing loaded from the repo:
// no project settings, hooks or MCP servers. Never --bare, which ignores
// the subscription token.
func ClaudeArgs(prompt, model string, turns int) []string {
	return []string{
		"-p", prompt,
		"--model", model,
		"--tools", "Read,Edit,Write,Glob,Grep",
		"--permission-mode", "acceptEdits",
		"--strict-mcp-config",
		"--setting-sources", "user",
		"--settings", `{"disableAllHooks":true}`,
		"--no-session-persistence",
		"--output-format", "json",
		"--max-turns", strconv.Itoa(turns),
	}
}

func must(out Output, err error) error {
	if err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("exit %d: %s", out.Code, firstLines(string(out.Stderr), 4))
	}
	return nil
}

func workerName(prefix, id string) string {
	var r [3]byte
	rand.Read(r[:])
	return fmt.Sprintf("%s-%s-%s", prefix, id, hex.EncodeToString(r[:]))
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " / ")
}

func firstBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n[diff cut]"
}
