package workers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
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

// GateFiles lists the files a patch changes that decide how it is tested:
// CI workflow files, the scripts their run steps name by path (and the
// Makefile of a folder whose steps run make), and the scripts of a
// package.json. A patch that edits them could pass tests it rewrote, so it
// is never merged with no person present. Test files themselves may change:
// a migration updates the tests that use what it changes.
func GateFiles(dir string, p Patch) []string {
	gate := map[string]bool{}
	named := ciNamedFiles(dir, workflowsIn(dir))
	for _, name := range p.Changed() {
		if isWorkflow(name) || named[name] {
			gate[name] = true
		}
	}
	for name, b := range p.Files {
		if path.Base(name) == "package.json" && scriptsChanged(filepath.Join(dir, filepath.FromSlash(name)), b) {
			gate[name] = true
		}
	}
	for _, name := range p.Deleted {
		if path.Base(name) == "package.json" {
			gate[name] = true
		}
	}
	out := make([]string, 0, len(gate))
	for name := range gate {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// scriptExts are the files a CI step runs by naming them.
var scriptExts = map[string]bool{".sh": true, ".bash": true, ".py": true, ".js": true, ".mjs": true, ".cjs": true,
	".ts": true, ".rb": true, ".pl": true, ".ps1": true}

// ciNamedFiles are the repo files the workflows' run steps name: scripts run
// by their path, and the Makefile of a folder whose steps run make.
func ciNamedFiles(dir string, wfs map[string][]byte) map[string]bool {
	out := map[string]bool{}
	for _, b := range wfs {
		var wf workflow
		if decodeWorkflow(b, &wf) != nil {
			continue
		}
		for _, j := range wf.Jobs {
			for _, s := range j.Steps {
				at := cleanDir(j.Defaults.Run.WorkingDirectory)
				if wd := cleanDir(s.WorkingDirectory); wd != "" {
					at = wd
				}
				words := strings.FieldsFunc(s.Run, func(r rune) bool {
					return r == ' ' || r == '\t' || r == '\n' || strings.ContainsRune(";&|()<>\"'`", r)
				})
				for _, w := range words {
					if w == "make" || strings.HasSuffix(w, "/make") {
						out[path.Join(at, "Makefile")] = true
						continue
					}
					w = strings.TrimPrefix(w, "./")
					if !strings.Contains(w, "/") && !scriptExts[path.Ext(w)] || !filepath.IsLocal(w) {
						continue
					}
					name := path.Clean(path.Join(at, w))
					if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil && fi.Mode().IsRegular() {
						out[name] = true
					}
				}
			}
		}
	}
	return out
}

// scriptsChanged reports whether a patched package.json runs other scripts
// than the one at file: npm test and the like run what they say.
func scriptsChanged(file string, patched []byte) bool {
	scripts := func(b []byte) map[string]any {
		var pkg struct {
			Scripts map[string]any `json:"scripts"`
		}
		json.Unmarshal(b, &pkg)
		return pkg.Scripts
	}
	before, err := os.ReadFile(file)
	if err != nil {
		return len(scripts(patched)) > 0
	}
	return !reflect.DeepEqual(scripts(before), scripts(patched))
}

// workflowsIn reads the repo's workflow files, by their path in the repo.
// One larger than any workflow people write is left out.
func workflowsIn(dir string) map[string][]byte {
	files, _ := filepath.Glob(filepath.Join(dir, ".github", "workflows", "*.y*ml"))
	out := map[string][]byte{}
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxWorkflow {
			continue
		}
		if b, err := os.ReadFile(f); err == nil {
			out[".github/workflows/"+filepath.Base(f)] = b
		}
	}
	return out
}

// Bounds on reading one workflow file. A YAML decoder compares every pair
// of keys in a mapping, so the number of keys is bounded, not only the size.
const (
	maxWorkflow      = 256 << 10
	maxWorkflowNodes = 50_000
	maxMappingKeys   = 1_000
)

var errWorkflowShape = errors.New("the workflow file is larger, or has more keys, than a workflow has")

// decodeWorkflow decodes a workflow file whose shape is within bounds: it is
// read into a tree first, the tree is checked, and only then decoded.
func decodeWorkflow(b []byte, wf *workflow) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return err
	}
	nodes := 0
	var check func(n *yaml.Node) error
	check = func(n *yaml.Node) error {
		if nodes++; nodes > maxWorkflowNodes {
			return errWorkflowShape
		}
		if n.Kind == yaml.MappingNode {
			if len(n.Content)/2 > maxMappingKeys {
				return errWorkflowShape
			}
			seen := make(map[string]bool, len(n.Content)/2)
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i].Value
				if seen[k] {
					return fmt.Errorf("mapping key %q is defined twice", k)
				}
				seen[k] = true
			}
		}
		if n.Kind == yaml.AliasNode {
			return nil // the anchor it names is checked where it stands
		}
		for _, c := range n.Content {
			if err := check(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(&doc); err != nil {
		return err
	}
	return doc.Decode(wf)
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
		if decodeWorkflow(wfs[f], &wf) != nil {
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
		if !localName(f) {
			continue // only a path inside the repo leads up to its root
		}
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
