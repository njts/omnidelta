package mapper

import (
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

// runtimeLabels names runtimes as people write them. The keys are the
// product names endoflife.date uses, so their support dates can be looked up
// directly.
var runtimeLabels = map[string]string{
	"python": "Python", "nodejs": "Node.js", "go": "Go", "ruby": "Ruby", "java": "Java", "php": "PHP",
	"rust": "Rust", "deno": "Deno", "bun": "Bun", "dotnet": ".NET", "elixir": "Elixir", "erlang": "Erlang",
	"aws-lambda": "AWS Lambda",
}

func runtimeItem(name, version string, dev bool, ev model.Evidence) model.StackItem {
	label := runtimeLabels[name]
	if label == "" {
		label = name
	}
	return model.StackItem{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: name, Label: label, Version: version,
		Direct: true, Dev: dev, Evidence: []model.Evidence{ev}}
}

var (
	pythonVersionRE = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+)?)\b`)
	runtimeTxtRE    = regexp.MustCompile(`^python-(\d+\.\d+(?:\.\d+)?)\b`)
	nodeVersionRE   = regexp.MustCompile(`^v?(\d+(?:\.\d+){0,2})$`)
	toolVersionRE   = regexp.MustCompile(`^v?(\d+(?:\.\d+)*)`)
)

// nodeLTS maps Node.js LTS code names, as .nvmrc may name them, to majors.
var nodeLTS = map[string]string{
	"argon": "4", "boron": "6", "carbon": "8", "dubnium": "10", "erbium": "12", "fermium": "14",
	"gallium": "16", "hydrogen": "18", "iron": "20", "jod": "22", "krypton": "24",
}

// asdfTools maps .tool-versions names to runtime names.
var asdfTools = map[string]string{
	"nodejs": "nodejs", "node": "nodejs", "python": "python", "golang": "go", "go": "go", "ruby": "ruby",
	"java": "java", "php": "php", "rust": "rust", "deno": "deno", "bun": "bun", "elixir": "elixir",
	"erlang": "erlang", "dotnet": "dotnet", "dotnet-core": "dotnet",
}

// valueLines calls fn for each line of f that holds a value: not blank and
// not a comment.
func valueLines(f *textFile, fn func(n int, value string) bool) {
	for i, line := range f.lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if !fn(i+1, s) {
			return
		}
	}
}

// pythonVersion reads .python-version. The first version listed is the one
// in use.
func (m *mapping) pythonVersion(p string) {
	f := m.read(p, 4<<10, false)
	if f == nil {
		return
	}
	valueLines(f, func(n int, s string) bool {
		if mm := pythonVersionRE.FindStringSubmatch(s); mm != nil {
			m.add(runtimeItem("python", mm[1], false, f.ev(n, mm[1])))
		}
		return false
	})
}

// runtimeTxt reads runtime.txt, as Heroku and others use it: "python-3.8.10".
func (m *mapping) runtimeTxt(p string) {
	f := m.read(p, 4<<10, false)
	if f == nil {
		return
	}
	valueLines(f, func(n int, s string) bool {
		if mm := runtimeTxtRE.FindStringSubmatch(s); mm != nil {
			m.add(runtimeItem("python", mm[1], false, f.ev(n, mm[1])))
		}
		return false
	})
}

// nodeVersion reads .nvmrc and .node-version.
func (m *mapping) nodeVersion(p string) {
	f := m.read(p, 4<<10, false)
	if f == nil {
		return
	}
	valueLines(f, func(n int, s string) bool {
		v := ""
		if mm := nodeVersionRE.FindStringSubmatch(s); mm != nil {
			v = mm[1]
		} else if name, ok := strings.CutPrefix(strings.ToLower(s), "lts/"); ok {
			v = nodeLTS[name]
		}
		if v != "" {
			m.add(runtimeItem("nodejs", v, false, f.ev(n, s)))
		}
		return false
	})
}

// toolVersions reads asdf's .tool-versions: "nodejs 16.20.0".
func (m *mapping) toolVersions(p string) {
	f := m.read(p, 64<<10, false)
	if f == nil {
		return
	}
	valueLines(f, func(n int, s string) bool {
		s, _, _ = strings.Cut(s, "#")
		fields := strings.Fields(s)
		if len(fields) < 2 {
			return true
		}
		name := asdfTools[fields[0]]
		if mm := toolVersionRE.FindStringSubmatch(fields[1]); name != "" && mm != nil {
			m.add(runtimeItem(name, mm[1], false, f.ev(n, fields[1])))
		}
		return true
	})
}
