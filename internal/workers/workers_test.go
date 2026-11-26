package workers

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/workspace"
)

// fakeMachine records commands and answers the ones the workers send.
type fakeMachine struct {
	mu      sync.Mutex
	cmds    []string
	envs    [][]string
	stdins  []string // what small inputs carried, such as a token
	deleted int
	answer  func(cmd string) Output
}

func (f *fakeMachine) Run(_ context.Context, env []string, dir string, stdin io.Reader, name string, args ...string) (Output, error) {
	in := ""
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		if len(b) < 1024 {
			in = string(b)
		}
	}
	cmd := strings.TrimSpace(dir + "$ " + name + " " + strings.Join(args, " "))
	f.mu.Lock()
	f.cmds = append(f.cmds, cmd)
	f.envs = append(f.envs, env)
	f.stdins = append(f.stdins, in)
	f.mu.Unlock()
	if f.answer != nil {
		return f.answer(cmd), nil
	}
	return Output{}, nil
}

func (f *fakeMachine) Delete(context.Context) error {
	f.mu.Lock()
	f.deleted++
	f.mu.Unlock()
	return nil
}

type fakeFactory struct {
	m     *fakeMachine
	names []string
	allow [][]string
}

func (f *fakeFactory) New(_ context.Context, name string, allow []string) (Machine, error) {
	f.names = append(f.names, name)
	f.allow = append(f.allow, allow)
	return f.m, nil
}

func demoRepo(t *testing.T) string {
	t.Helper()
	f, err := os.Open("../mapper/testdata/demo.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dir := t.TempDir()
	if _, err := workspace.Extract(f, dir, workspace.DefaultLimits); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPlanFromCI(t *testing.T) {
	dir := demoRepo(t)
	jobs := PlanFromCI(dir, []string{"api/crumb/products.py", "api/requirements.txt"})
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	j := jobs[0]
	if j.Name != "api" || j.Dir != "api" || j.Python != "3.8" ||
		strings.Join(j.Steps, " | ") != "pip install -r requirements-dev.txt | python -m pytest --junitxml=junit.xml" {
		t.Errorf("api job = %+v", j)
	}
	if all := PlanFromCI(dir, []string{"api/x.py", "web/src/receipt.js", "worker/main.go"}); len(all) != 3 {
		t.Errorf("jobs for three folders = %d", len(all))
	}
	// Without workflows, the files decide.
	os.RemoveAll(filepath.Join(dir, ".github"))
	guessed := PlanFromCI(dir, []string{"worker/main.go"})
	if len(guessed) != 1 || guessed[0].Dir != "worker" || guessed[0].Steps[0] != "go test ./..." {
		t.Errorf("guessed = %+v", guessed)
	}
}

func TestFixKeepsTheTokenToOneCommandAndDeletesTheWorker(t *testing.T) {
	dir := demoRepo(t)
	tok := filepath.Join(t.TempDir(), "claude_token")
	os.WriteFile(tok, []byte("fake-claude-token-7f3a\n"), 0o600)
	files, _ := tarFiles(map[string][]byte{"api/crumb/products.py": []byte("client.chat.completions.create(\n")})
	m := &fakeMachine{answer: func(cmd string) Output {
		switch {
		case strings.Contains(cmd, "$ claude -p"):
			return Output{Stdout: []byte(`{"result":"Moved products.py to the client API and updated the tests.","is_error":false}`)}
		case strings.Contains(cmd, "--name-status"):
			return Output{Stdout: []byte("M\x00api/crumb/products.py\x00D\x00api/old.py\x00")}
		case strings.Contains(cmd, "--stat"):
			return Output{Stdout: []byte(" api/crumb/products.py | 4 ++--\n")}
		case strings.Contains(cmd, "xargs -0 -r tar"):
			return Output{Stdout: files}
		case strings.HasSuffix(cmd, "git diff --cached"):
			return Output{Stdout: []byte("diff --git a/api/crumb/products.py b/api/crumb/products.py\n")}
		}
		return Output{}
	}}
	fac := &fakeFactory{m: m}
	f := &Fixer{Factory: fac, TokenFile: tok, Model: "claude-opus-5-5"}
	var steps []string
	patch, err := f.Fix(context.Background(), "12", dir, "Move off openai.ChatCompletion.create", func(s string) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	if string(patch.Files["api/crumb/products.py"]) != "client.chat.completions.create(\n" || !slices.Equal(patch.Deleted, []string{"api/old.py"}) ||
		patch.Notes == "" || !strings.HasPrefix(patch.Diff, "diff --git") {
		t.Errorf("patch = %+v", patch)
	}
	if len(fac.names) != 1 || !strings.HasPrefix(fac.names[0], "od-fix-12-") || !slices.Equal(fac.allow[0], []string{"api.anthropic.com"}) {
		t.Errorf("worker %v with network %v", fac.names, fac.allow)
	}
	if m.deleted != 1 {
		t.Errorf("worker deleted %d times", m.deleted)
	}
	withToken := 0
	for i, env := range m.envs {
		for _, kv := range env {
			if strings.Contains(kv, "fake-claude-token-7f3a") {
				withToken++
				if !strings.Contains(m.cmds[i], "$ claude -p") {
					t.Errorf("the token went to %q", m.cmds[i])
				}
			}
			if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
				t.Error("an API key was set: it would outrank the token")
			}
		}
		if strings.Contains(m.cmds[i], "fake-claude-token-7f3a") {
			t.Errorf("the token is in a command line: %q", m.cmds[i])
		}
	}
	if withToken != 1 {
		t.Errorf("the token was passed to %d commands, want 1", withToken)
	}
	claude := ""
	for _, c := range m.cmds {
		if strings.Contains(c, "$ claude -p") {
			claude = c
		}
	}
	for _, flag := range []string{"--tools Read,Edit,Write,Glob,Grep", "--strict-mcp-config", "--setting-sources user", `--settings {"disableAllHooks":true}`, "--no-session-persistence"} {
		if !strings.Contains(claude, flag) {
			t.Errorf("claude runs without %s: %s", flag, claude)
		}
	}
	if strings.Contains(claude, "--bare") || strings.Contains(claude, "Bash") {
		t.Errorf("claude runs with --bare or a shell: %s", claude)
	}
	if len(steps) < 4 {
		t.Errorf("progress = %v", steps)
	}
}

func TestFixWithNoChange(t *testing.T) {
	tok := filepath.Join(t.TempDir(), "t")
	os.WriteFile(tok, []byte("x"), 0o600)
	m := &fakeMachine{answer: func(cmd string) Output {
		if strings.Contains(cmd, "$ claude -p") {
			return Output{Stdout: []byte(`{"result":"Nothing to change.","is_error":false}`)}
		}
		return Output{}
	}}
	_, err := (&Fixer{Factory: &fakeFactory{m: m}, TokenFile: tok}).Fix(context.Background(), "1", demoRepo(t), "x", func(string) {})
	if err != ErrNoChange || m.deleted != 1 {
		t.Errorf("err %v, deleted %d", err, m.deleted)
	}
}

func TestTestRunsBeforeAndAfterWithoutSecrets(t *testing.T) {
	dir := demoRepo(t)
	m := &fakeMachine{answer: func(cmd string) Output {
		if strings.Contains(cmd, "venv-api-before") {
			return Output{Stdout: []byte("1 failed, 11 passed"), Code: 1}
		}
		return Output{Stdout: []byte("12 passed")}
	}}
	fac := &fakeFactory{m: m}
	patch := Patch{Files: map[string][]byte{"api/crumb/products.py": []byte("x")}, Deleted: []string{"api/old.py"}}
	before, after := Plan(dir, patch)
	res, err := (&Tester{Factory: fac}).Test(context.Background(), "12", dir, patch, before, after, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Before) != 1 || res.Before[0].Passed || !res.After[0].Passed || !res.Passed() {
		t.Errorf("results = %+v", res)
	}
	if !slices.Contains(fac.allow[0], "pypi.org") || slices.Contains(fac.allow[0], "api.anthropic.com") {
		t.Errorf("test worker network = %v", fac.allow[0])
	}
	applied := false
	for i, c := range m.cmds {
		for _, kv := range m.envs[i] {
			if strings.Contains(kv, "TOKEN") || strings.Contains(kv, "KEY") {
				t.Errorf("the test worker got %q", kv)
			}
		}
		if strings.Contains(c, "rm -f -- '/home/sprite/repo/api/old.py'") {
			applied = true
		}
		if strings.Contains(c, "uv venv") && !strings.Contains(c, "--python '3.8'") {
			t.Errorf("the job did not get CI's Python: %s", c)
		}
	}
	if !applied || m.deleted != 1 {
		t.Errorf("patch applied %v, worker deleted %d", applied, m.deleted)
	}
}

func TestPlanRunsTheChangeOnTheCIItBrings(t *testing.T) {
	dir := demoRepo(t)
	ci, err := os.ReadFile(filepath.Join(dir, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ci), `python-version: "3.8"`) {
		t.Fatalf("the demo's CI changed:\n%s", ci)
	}
	newer := strings.Replace(string(ci), `python-version: "3.8"`, `python-version: "3.12"`, 1)
	patch := Patch{Files: map[string][]byte{"api/requirements-dev.txt": []byte("pytest==9.0.3\n"), ".github/workflows/ci.yml": []byte(newer)}}
	before, after := Plan(dir, patch)
	py := func(jobs []Job, name string) string {
		for _, j := range jobs {
			if j.Name == name {
				return j.Python
			}
		}
		return "none"
	}
	if py(before, "api") != "3.8" || py(after, "api") != "3.12" {
		t.Errorf("api runs on %s before and %s after", py(before, "api"), py(after, "api"))
	}

	// A patch that deletes the workflow leaves the tests to the files.
	_, after = Plan(dir, Patch{Files: map[string][]byte{"api/app.py": []byte("x")}, Deleted: []string{".github/workflows/ci.yml"}})
	if len(after) != 1 || after[0].Name != "tests in api" {
		t.Errorf("after the workflow is gone: %+v", after)
	}
}

// stalled is a machine whose commands run until they are stopped.
type stalled struct{ fakeMachine }

func (s *stalled) Run(ctx context.Context, env []string, dir string, stdin io.Reader, name string, args ...string) (Output, error) {
	if !strings.Contains(strings.Join(args, " "), "pytest") {
		return s.fakeMachine.Run(ctx, env, dir, stdin, name, args...)
	}
	<-ctx.Done()
	return Output{Stdout: []byte("Collecting frozenlist")}, ctx.Err()
}

type stalledFactory struct{ m *stalled }

func (f stalledFactory) New(context.Context, string, []string) (Machine, error) { return f.m, nil }

func TestAJobStoppedAtTheTimeLimitTimedOut(t *testing.T) {
	dir := demoRepo(t)
	patch := Patch{Files: map[string][]byte{"api/crumb/products.py": []byte("x")}}
	before, after := Plan(dir, patch)
	res, err := (&Tester{Factory: stalledFactory{&stalled{}}, Limit: 50 * time.Millisecond}).Test(context.Background(), "1", dir, patch, before, after, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.After) != 1 || res.After[0].Passed || !res.After[0].TimedOut || res.Passed() {
		t.Errorf("results = %+v", res)
	}
}
