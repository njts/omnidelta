package workers

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Job is one set of commands to run, as a CI job runs them.
type Job struct {
	Name   string
	Dir    string // the folder the commands run in, relative to the repo
	Python string // the Python version CI sets up, if any
	Steps  []string
}

type workflow struct {
	Jobs map[string]struct {
		Defaults struct {
			Run struct {
				WorkingDirectory string `yaml:"working-directory"`
			} `yaml:"run"`
		} `yaml:"defaults"`
		Steps []struct {
			Uses             string         `yaml:"uses"`
			Run              string         `yaml:"run"`
			With             map[string]any `yaml:"with"`
			WorkingDirectory string         `yaml:"working-directory"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// PlanFromCI reads the repo's GitHub Actions workflows and returns the jobs
// whose folder holds any of the changed files, with their run steps. Steps
// that use expressions such as ${{ secrets.X }} are left out: a test worker
// has no secrets. Without workflows, it guesses from the files.
func PlanFromCI(dir string, changed []string) []Job {
	return planJobs(dir, workflowsIn(dir), changed)
}

// Plan returns the jobs to run before the patch, as CI runs them now, and
// after it, as CI runs them once the patch is in: a patch that moves CI to
// a newer Python is tested on that Python.
func Plan(dir string, p Patch) (before, after []Job) {
	changed := p.Changed()
	wfs := workflowsIn(dir)
	before = planJobs(dir, wfs, changed)
	for _, name := range p.Deleted {
		delete(wfs, name)
	}
	for name, b := range p.Files {
		if isWorkflow(name) {
			wfs[name] = b
		}
	}
	return before, planJobs(dir, wfs, changed)
}

// workflowsIn reads the repo's workflow files, by their path in the repo.
func workflowsIn(dir string) map[string][]byte {
	files, _ := filepath.Glob(filepath.Join(dir, ".github", "workflows", "*.y*ml"))
	out := map[string][]byte{}
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			out[".github/workflows/"+filepath.Base(f)] = b
		}
	}
	return out
}

// isWorkflow reports whether a path in the repo is a workflow file.
func isWorkflow(name string) bool {
	ext := path.Ext(name)
	return path.Dir(name) == ".github/workflows" && (ext == ".yml" || ext == ".yaml")
}

func planJobs(dir string, wfs map[string][]byte, changed []string) []Job {
	files := make([]string, 0, len(wfs))
	for f := range wfs {
		files = append(files, f)
	}
	sort.Strings(files)
	var jobs []Job
	for _, f := range files {
		var wf workflow
		if yaml.Unmarshal(wfs[f], &wf) != nil {
			continue
		}
		names := make([]string, 0, len(wf.Jobs))
		for n := range wf.Jobs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			j := wf.Jobs[n]
			job := Job{Name: n, Dir: cleanDir(j.Defaults.Run.WorkingDirectory)}
			for _, s := range j.Steps {
				if strings.HasPrefix(s.Uses, "actions/setup-python") {
					job.Python = fmt.Sprint(s.With["python-version"])
				}
				run := strings.TrimSpace(s.Run)
				if run == "" || strings.Contains(run, "${{") {
					continue
				}
				if wd := cleanDir(s.WorkingDirectory); wd != "" && wd != job.Dir {
					run = "(cd " + shellQuote(path.Join(rel(job.Dir, wd))) + " && " + run + ")"
				}
				job.Steps = append(job.Steps, run)
			}
			if len(job.Steps) > 0 && touches(job.Dir, changed) {
				jobs = append(jobs, job)
			}
		}
	}
	if len(jobs) > 0 {
		return jobs
	}
	return guessPlan(dir, changed)
}

func cleanDir(d string) string {
	d = strings.Trim(strings.TrimSpace(d), "/")
	if d == "" || d == "." || strings.Contains(d, "${{") || !filepath.IsLocal(d) {
		return ""
	}
	return path.Clean(d)
}

func rel(base, target string) string {
	if base == "" {
		return target
	}
	r, err := filepath.Rel(base, target)
	if err != nil {
		return target
	}
	return filepath.ToSlash(r)
}

// touches reports whether a job in dir covers any changed file. A job at
// the root covers everything.
func touches(dir string, changed []string) bool {
	if dir == "" {
		return true
	}
	for _, f := range changed {
		if f == dir || strings.HasPrefix(f, dir+"/") {
			return true
		}
	}
	return false
}

// guessPlan picks test commands from what is in each changed file's folder.
func guessPlan(dir string, changed []string) []Job {
	seen := map[string]bool{}
	var jobs []Job
	for _, f := range changed {
		for d := path.Dir(f); ; d = path.Dir(d) {
			key := d
			if d == "." {
				key = ""
			}
			if !seen[key] {
				has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, key, name)); return err == nil }
				var steps []string
				switch {
				case has("go.mod"):
					steps = []string{"go test ./..."}
				case has("package.json"):
					steps = []string{"npm ci --ignore-scripts", "npm test"}
				case has("requirements.txt") || has("pyproject.toml"):
					steps = []string{"pip install -r requirements.txt pytest", "python -m pytest"}
					if !has("requirements.txt") {
						steps[0] = "pip install . pytest"
					}
				}
				if steps != nil {
					seen[key] = true
					jobs = append(jobs, Job{Name: "tests in " + orRoot(key), Dir: key, Steps: steps})
					break
				}
			}
			if d == "." {
				break
			}
		}
	}
	return jobs
}

func orRoot(d string) string {
	if d == "" {
		return "the repo root"
	}
	return d
}
