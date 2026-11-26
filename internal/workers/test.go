package workers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TestDomains are all a test worker may reach: the package registries, and
// GitHub's release downloads, where uv gets the Python version CI uses.
var TestDomains = []string{
	"pypi.org", "files.pythonhosted.org",
	"registry.npmjs.org",
	"proxy.golang.org", "sum.golang.org", "storage.googleapis.com",
	"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com",
}

// Tester runs a repo's tests on test workers.
type Tester struct {
	Factory Factory
	Limit   time.Duration        // how long one job may run; 15 minutes when zero
	LimitOf func() time.Duration // the limit as the settings have it now; Limit when nil
}

// JobResult is one job's run.
type JobResult struct {
	Job      string
	Passed   bool
	TimedOut bool // stopped at the time limit, which says nothing about the code
	Exit     int
	Took     time.Duration
	Log      string // the end of the output
}

// TestResult is a run before and after a patch.
type TestResult struct {
	Before, After []JobResult
}

// Passed reports whether every job passed after the patch.
func (r TestResult) Passed() bool {
	for _, j := range r.After {
		if !j.Passed {
			return false
		}
	}
	return len(r.After) > 0
}

// maxLog is how much of a job's output is kept: its end, where the result is.
const maxLog = 12 << 10

// Test runs the before jobs on a test worker in a copy of the repo at dir,
// then applies the patch and runs the after jobs, which Plan makes from the
// patched CI. The worker holds no secrets.
func (t *Tester) Test(ctx context.Context, id, dir string, patch Patch, before, after []Job, progress func(string)) (TestResult, error) {
	repo, err := tarDir(dir, maxRepo)
	if err != nil {
		return TestResult{}, err
	}
	changed, err := tarFiles(patch.Files)
	if err != nil {
		return TestResult{}, err
	}
	progress("Starting a test worker")
	m, err := t.Factory.New(ctx, workerName("od-test", id), TestDomains)
	if err != nil {
		return TestResult{}, err
	}
	defer m.Delete(context.WithoutCancel(ctx))

	progress("Copying the repo to the test worker")
	if err := must(m.Run(ctx, BaseEnv, "", bytes.NewReader(repo), "bash", "-c", "mkdir -p "+RepoDir+" && tar -xzf - -C "+RepoDir)); err != nil {
		return TestResult{}, fmt.Errorf("copy the repo: %w", err)
	}
	var res TestResult
	for _, j := range before {
		progress(fmt.Sprintf("Running %s before the change", j.Name))
		res.Before = append(res.Before, t.run(ctx, m, j, "before"))
	}

	progress("Applying the change")
	apply := "tar -xzf - -C " + RepoDir
	for _, d := range patch.Deleted {
		apply += " && rm -f -- " + shellQuote(RepoDir+"/"+d)
	}
	if err := must(m.Run(ctx, BaseEnv, "", bytes.NewReader(changed), "bash", "-c", apply)); err != nil {
		return TestResult{}, fmt.Errorf("apply the change: %w", err)
	}
	for _, j := range after {
		progress(fmt.Sprintf("Running %s after the change", j.Name))
		res.After = append(res.After, t.run(ctx, m, j, "after"))
	}
	return res, nil
}

// run runs one job's steps in order, stopping at the first that fails. A
// job that sets up Python gets a fresh virtual environment of that version,
// so CI's pip commands install into it.
func (t *Tester) run(ctx context.Context, m Machine, j Job, phase string) JobResult {
	var script strings.Builder
	// One stream in the order written, so the log ends with the result.
	script.WriteString("exec 2>&1\nset -eo pipefail\n")
	if j.Python != "" && j.Python != "<nil>" {
		venv := "/tmp/venv-" + safeName(j.Name) + "-" + phase
		fmt.Fprintf(&script, "uv venv --seed --quiet --python %s %s\nexport VIRTUAL_ENV=%s PATH=%s/bin:$PATH\n",
			shellQuote(j.Python), venv, venv, venv)
	}
	for _, s := range j.Steps {
		fmt.Fprintf(&script, "echo %s\n%s\n", shellQuote("$ "+firstLines(s, 1)), s)
	}
	dir := RepoDir
	if j.Dir != "" {
		dir += "/" + j.Dir
	}
	limit := t.Limit
	if t.LimitOf != nil {
		limit = t.LimitOf()
	}
	if limit == 0 {
		limit = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	out, err := m.Run(ctx, append(append([]string{}, BaseEnv...), "CI=true"), dir, nil, "bash", "-c", script.String())
	r := JobResult{Job: j.Name, Took: time.Since(start).Round(time.Second), Exit: out.Code}
	log := string(out.Stdout) + string(out.Stderr)
	if err != nil {
		log += "\n" + err.Error()
		r.Exit = -1
		r.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	}
	if len(log) > maxLog {
		log = "…\n" + log[len(log)-maxLog:]
	}
	r.Log = log
	r.Passed = err == nil && out.Code == 0
	return r
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, strings.ToLower(s))
}
