package workers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

// ClaudeVersion is the Claude Code version fixes run with: the one whose
// refusal to read process files, and anything outside the repo, was checked
// with the fix worker's exact command. Change it only after checking a new
// version the same way.
const ClaudeVersion = "2.1.319"

// ErrClaudeVersion means a fix worker could not run the pinned Claude Code.
var ErrClaudeVersion = errors.New("the fix worker does not run the pinned Claude Code")

// ErrCredentialInPatch means what the fix worker returned holds the Claude
// credential it ran with, so none of it is used.
var ErrCredentialInPatch = errors.New("the fix worker's change or reply holds the Claude credential")

// ErrNotInRepo means the fix worker named a changed or deleted file that is
// not a clean path inside the repo.
var ErrNotInRepo = errors.New("the fix worker named a file outside the repo")

// ErrGitConfigChanged means the git configuration the change is read with
// changed while Claude Code ran.
var ErrGitConfigChanged = errors.New("the fix worker's git configuration changed while Claude Code ran")

// fixGitDir holds the fix worker's git repository, outside the folder Claude
// Code edits: a git configuration there could make git run commands, or
// report files that are not there, while the change is read.
const fixGitDir = "/home/sprite/.fix-git"

// gitEnv is what git runs with on a fix worker: the repository outside the
// edited folder, and no global or system configuration.
var gitEnv = append(append([]string{}, BaseEnv...),
	"GIT_DIR="+fixGitDir, "GIT_WORK_TREE="+RepoDir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")

// Fixer drafts code changes on fix workers.
type Fixer struct {
	Factory   Factory
	TokenFile string // holds the Claude token; read per run, passed with one command
	KeyFile   string // holds a Console API key, used instead of TokenFile when set
	Model     string
	Turns     int // the most turns a fix may take; 40 when zero
	// Options, when set, name the model and turns as the settings have them now.
	Options func() (model string, turns int)
	// ClaudeVersion, when set, is the only Claude Code version a fix runs
	// with: a worker with another is given this one before its network is
	// limited, and one that cannot have it is not used.
	ClaudeVersion string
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
	name := workerName("od-fix", id)
	var m Machine
	if p, ok := f.Factory.(Preparer); ok && f.ClaudeVersion != "" {
		m, err = p.NewPrepared(ctx, name, FixDomains, func(m Machine) error { return pinClaude(ctx, m, f.ClaudeVersion) })
	} else {
		m, err = f.Factory.New(ctx, name, FixDomains)
	}
	if err != nil {
		return Patch{}, err
	}
	defer m.Delete(context.WithoutCancel(ctx))
	if f.ClaudeVersion != "" {
		if v, err := claudeVersion(ctx, m); err != nil || v != f.ClaudeVersion {
			return Patch{}, fmt.Errorf("%w: it runs %q, not %s (%v)", ErrClaudeVersion, v, f.ClaudeVersion, err)
		}
	}

	progress("Copying the repo to the fix worker")
	if err := must(m.Run(ctx, BaseEnv, "", bytes.NewReader(repo), "bash", "-c", "mkdir -p "+RepoDir+" && tar -xzf - -C "+RepoDir)); err != nil {
		return Patch{}, fmt.Errorf("copy the repo: %w", err)
	}
	// A baseline commit, so the change is exactly what Claude did. Its
	// configuration is checked again before the change is read.
	base, err := m.Run(ctx, gitEnv, RepoDir, nil, "bash", "-c",
		`git init -q && git add -A && git -c user.name=omnidelta -c user.email=omnidelta@localhost commit -qm baseline && sha256sum "$GIT_DIR/config"`)
	if err := must(base, err); err != nil {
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
	now, err := m.Run(ctx, gitEnv, RepoDir, nil, "bash", "-c", `sha256sum "$GIT_DIR/config"`)
	if err != nil || now.Code != 0 || string(now.Stdout) != string(base.Stdout) {
		return Patch{}, ErrGitConfigChanged
	}
	patch := Patch{Notes: strings.TrimSpace(result.Result), Model: model}
	// -z lists each status and path as they are, NUL-separated: no quoting,
	// and no line that is not one of them.
	status, err := m.Run(ctx, gitEnv, RepoDir, nil, "bash", "-c", "git add -A && git diff --cached --name-status --no-renames -z")
	if err != nil || status.Code != 0 {
		return Patch{}, fmt.Errorf("list the change: %v %s", err, status.Stderr)
	}
	var changed []string
	fields := strings.Split(strings.TrimSuffix(string(status.Stdout), "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		st, file := fields[i], fields[i+1]
		switch {
		case !localName(file):
			return Patch{}, fmt.Errorf("%w: %q", ErrNotInRepo, file)
		case st == "D":
			patch.Deleted = append(patch.Deleted, file)
		default:
			changed = append(changed, file)
		}
	}
	if len(changed) == 0 && len(patch.Deleted) == 0 {
		return Patch{}, ErrNoChange
	}
	stat, _ := m.Run(ctx, gitEnv, RepoDir, nil, "git", "diff", "--cached", "--stat")
	patch.Stat = strings.TrimSpace(string(stat.Stdout))
	diff, _ := m.Run(ctx, gitEnv, RepoDir, nil, "git", "diff", "--cached")
	patch.Diff = firstBytes(string(diff.Stdout), 200<<10)
	files, err := m.Run(ctx, gitEnv, RepoDir, nil, "bash", "-c", "git diff --cached --name-only -z --no-renames --diff-filter=ACMRT | xargs -0 -r tar -czf - --")
	if err != nil || files.Code != 0 {
		return Patch{}, fmt.Errorf("read the changed files: %v %s", err, files.Stderr)
	}
	if patch.Files, err = untarFiles(files.Stdout, 16<<20); err != nil {
		return Patch{}, err
	}
	// The credential was in the environment Claude Code ran in. Whatever
	// it wrote goes to GitHub, so none of it may carry the credential.
	if _, secret, _ := strings.Cut(cred, "="); holds(patch, secret) {
		return Patch{}, ErrCredentialInPatch
	}
	return patch, nil
}

// pinClaude gives a new worker the Claude Code version fixes run with: the
// image's when it is that one, otherwise installed. It runs before the
// worker's network is limited, while the worker holds no repo and no token.
func pinClaude(ctx context.Context, m Machine, version string) error {
	if v, err := claudeVersion(ctx, m); err == nil && v == version {
		return nil
	}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, err := m.Run(ictx, BaseEnv, "", nil, "claude", "install", version)
	if err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("install Claude Code %s: %s", version, firstLines(string(out.Stderr)+string(out.Stdout), 3))
	}
	return nil
}

// claudeVersion is the version of Claude Code a worker runs.
func claudeVersion(ctx context.Context, m Machine) (string, error) {
	out, err := m.Run(ctx, BaseEnv, "", nil, "claude", "--version")
	if err != nil {
		return "", err
	}
	if out.Code != 0 {
		return "", fmt.Errorf("claude --version: exit %d", out.Code)
	}
	v, _, _ := strings.Cut(strings.TrimSpace(string(out.Stdout)), " ")
	return v, nil
}

// holds reports whether any part of the patch carries secret, as it is or
// base64-encoded.
func holds(p Patch, secret string) bool {
	if len(secret) < 8 {
		return false
	}
	forms := secretForms(secret)
	in := func(s string) bool {
		for _, f := range forms {
			if strings.Contains(s, f) {
				return true
			}
		}
		return false
	}
	if in(p.Notes) || in(p.Diff) || in(p.Stat) {
		return true
	}
	for name, b := range p.Files {
		if in(name) || in(string(b)) {
			return true
		}
	}
	return slices.ContainsFunc(p.Deleted, in)
}

// secretForms are the ways secret shows in text: as it is, and base64 in
// either alphabet at each of the three alignments a longer text can give it,
// without the characters its neighbours share.
func secretForms(secret string) []string {
	forms := []string{secret}
	for pad, skip := range []int{0, 2, 3} {
		enc := base64.StdEncoding.EncodeToString(append(make([]byte, pad), secret...))
		if len(enc)-4-skip < 8 {
			continue
		}
		core := enc[skip : len(enc)-4]
		forms = append(forms, core, strings.NewReplacer("+", "-", "/", "_").Replace(core))
	}
	return forms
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
