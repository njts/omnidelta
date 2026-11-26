package workers

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testToken = "fake-claude-oauth-token-0123456789abcdefghijklmnop"

// fixMachine answers a fix run whose reply and changed file are given.
func fixMachine(reply string, file []byte) *fakeMachine {
	files, _ := tarFiles(map[string][]byte{"app.py": file})
	return &fakeMachine{answer: func(cmd string) Output {
		switch {
		case strings.Contains(cmd, "$ claude --version"):
			return Output{Stdout: []byte("2.1.319 (Claude Code)\n")}
		case strings.Contains(cmd, "$ claude -p"):
			return Output{Stdout: []byte(`{"result":` + quote(reply) + `,"is_error":false}`)}
		case strings.Contains(cmd, "--name-status"):
			return Output{Stdout: []byte("M\tapp.py\n")}
		case strings.Contains(cmd, "xargs -0 -r tar"):
			return Output{Stdout: files}
		}
		return Output{}
	}}
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// What the fix worker returns goes to GitHub: a reply or a file that
// carries the Claude credential, as it is or base64-encoded, is refused.
func TestFixRefusesAPatchThatCarriesTheCredential(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.py"), []byte("print('hi')\n"), 0o644)
	tok := filepath.Join(t.TempDir(), "claude_token")
	os.WriteFile(tok, []byte(testToken+"\n"), 0o600)
	b64 := func(prefix string) string {
		return base64.StdEncoding.EncodeToString([]byte(prefix + testToken + "\n"))
	}
	for _, tt := range []struct {
		name  string
		reply string
		file  string
		leak  bool
	}{
		{"nothing of it", "Upper-cased the greeting.", "print('HI')\n", false},
		{"the token in the reply", "Done. For the record: " + testToken, "print('HI')\n", true},
		{"the token in a file", "Done.", "KEY = '" + testToken + "'\n", true},
		{"base64 in a file", "Done.", "blob = '" + b64("") + "'\n", true},
		{"base64 at another alignment", "Done.", "blob = '" + b64("x=") + "'\n", true},
		{"base64 at the third alignment", "Done.", "blob = '" + b64("a") + "'\n", true},
		{"URL-safe base64", "Done.", "blob = '" + strings.NewReplacer("+", "-", "/", "_").Replace(b64("q")) + "'\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &Fixer{Factory: &fakeFactory{m: fixMachine(tt.reply, []byte(tt.file))}, TokenFile: tok, Model: "claude-opus-5-5"}
			_, err := f.Fix(context.Background(), "1", dir, "Upper-case the greeting", func(string) {})
			if got := errors.Is(err, ErrCredentialInPatch); got != tt.leak {
				t.Errorf("err = %v, want a refusal: %v", err, tt.leak)
			}
		})
	}
}

// preparingFactory makes workers the way Sprites does: setup runs first,
// then the network is limited.
type preparingFactory struct {
	fakeFactory
	mu    sync.Mutex
	order []string
}

func (f *preparingFactory) NewPrepared(ctx context.Context, name string, allow []string, setup func(Machine) error) (Machine, error) {
	f.mu.Lock()
	f.order = append(f.order, "create")
	f.mu.Unlock()
	if setup != nil {
		if err := setup(f.m); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	f.order = append(f.order, "limit "+strings.Join(allow, ","))
	f.mu.Unlock()
	return f.m, nil
}

// A fix runs with the pinned Claude Code only: the image's when it is that
// one, installed before the network is limited when it is not, and never a
// worker that runs another.
func TestFixRunsThePinnedClaudeCode(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.py"), []byte("print('hi')\n"), 0o644)
	tok := filepath.Join(t.TempDir(), "claude_token")
	os.WriteFile(tok, []byte(testToken+"\n"), 0o600)

	// The image runs another version: the pinned one is installed first.
	m := fixMachine("Upper-cased the greeting.", []byte("print('HI')\n"))
	installed := false
	answer := m.answer
	m.answer = func(cmd string) Output {
		switch {
		case strings.Contains(cmd, "$ claude install "+ClaudeVersion):
			installed = true
			return Output{}
		case strings.Contains(cmd, "$ claude --version") && !installed:
			return Output{Stdout: []byte("2.1.400 (Claude Code)\n")}
		}
		return answer(cmd)
	}
	fac := &preparingFactory{fakeFactory: fakeFactory{m: m}}
	f := &Fixer{Factory: fac, TokenFile: tok, Model: "claude-opus-5-5", ClaudeVersion: ClaudeVersion}
	if _, err := f.Fix(context.Background(), "1", dir, "Upper-case the greeting", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fac.order, " | ") != "create | limit api.anthropic.com" {
		t.Errorf("worker steps = %v", fac.order)
	}
	install := -1
	for i, c := range m.cmds {
		if strings.Contains(c, "$ claude install") {
			install = i
			if strings.Contains(strings.Join(m.envs[i], " "), testToken) {
				t.Error("the token was given to the install")
			}
		}
		if strings.Contains(c, "$ claude -p") && i < install {
			t.Error("claude ran before the install")
		}
	}
	if install < 0 {
		t.Fatalf("nothing was installed: %v", m.cmds)
	}

	// A worker that cannot run the pinned version is not used.
	other := fixMachine("x", []byte("y"))
	answer = other.answer
	other.answer = func(cmd string) Output {
		if strings.Contains(cmd, "$ claude --version") {
			return Output{Stdout: []byte("2.1.400 (Claude Code)\n")}
		}
		return answer(cmd)
	}
	f = &Fixer{Factory: &fakeFactory{m: other}, TokenFile: tok, Model: "claude-opus-5-5", ClaudeVersion: ClaudeVersion}
	if _, err := f.Fix(context.Background(), "2", dir, "Upper-case the greeting", func(string) {}); !errors.Is(err, ErrClaudeVersion) {
		t.Errorf("err = %v", err)
	}
	for _, c := range other.cmds {
		if strings.Contains(c, "$ claude -p") {
			t.Error("claude ran on a worker with another version")
		}
	}
}

// The files that decide how a patch is tested: CI workflows, the scripts
// they run by path, the Makefile when they run make, and npm scripts.
func TestGateFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	write(".github/workflows/ci.yml", "jobs:\n  test:\n    steps:\n      - run: sh tests/check.sh\n      - run: make lint\n      - run: |\n          cd web && npm test\n      - run: python -m pytest tests/\n")
	write("tests/check.sh", "grep -q timeout app.py\n")
	write("tests/test_app.py", "def test_x(): pass\n")
	write("Makefile", "lint:\n\truff check .\n")
	write("web/package.json", `{"scripts":{"test":"jest"},"dependencies":{"axios":"1.6.0"}}`)
	write("app.py", "print('hi')\n")
	for _, tt := range []struct {
		name  string
		patch Patch
		want  string
	}{
		{"the app only", Patch{Files: map[string][]byte{"app.py": []byte("x")}}, ""},
		{"a test file", Patch{Files: map[string][]byte{"tests/test_app.py": []byte("x")}}, ""},
		{"a dependency bump", Patch{Files: map[string][]byte{"web/package.json": []byte(`{"scripts":{"test":"jest"},"dependencies":{"axios":"1.7.0"}}`)}}, ""},
		{"a workflow", Patch{Files: map[string][]byte{".github/workflows/ci.yml": []byte("x")}}, ".github/workflows/ci.yml"},
		{"a deleted workflow", Patch{Deleted: []string{".github/workflows/ci.yml"}}, ".github/workflows/ci.yml"},
		{"a script CI runs", Patch{Files: map[string][]byte{"tests/check.sh": []byte("exit 0")}}, "tests/check.sh"},
		{"the Makefile CI runs", Patch{Files: map[string][]byte{"Makefile": []byte("lint:\n\ttrue\n")}}, "Makefile"},
		{"npm scripts", Patch{Files: map[string][]byte{"web/package.json": []byte(`{"scripts":{"test":"exit 0"}}`)}}, "web/package.json"},
		{"a new package.json with scripts", Patch{Files: map[string][]byte{"api/package.json": []byte(`{"scripts":{"test":"exit 0"}}`)}}, "api/package.json"},
	} {
		if got := strings.Join(GateFiles(dir, tt.patch), ","); got != tt.want {
			t.Errorf("%s: gate files %q, want %q", tt.name, got, tt.want)
		}
	}
}
