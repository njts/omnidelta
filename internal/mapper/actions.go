package mapper

import (
	"path"
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

var (
	usesRE   = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*["']?([^"'\s#]+)`)
	setupRE  = regexp.MustCompile(`^\s*(node|python|go|java|ruby|dotnet|deno|bun)-version:\s*(.+?)\s*$`)
	runsOnRE = regexp.MustCompile(`^\s*runs-on:\s*["']?([A-Za-z0-9._-]+)["']?\s*(?:#.*)?$`)
	runnerRE = regexp.MustCompile(`^(ubuntu|windows|macos)-[A-Za-z0-9.]+$`)
	// A full commit hash an action is pinned to, and the tag its comment
	// names, as Dependabot and Renovate write it: "@<sha> # v7.0.1", or
	// "# tag=v7.0.1".
	commitRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	pinnedTagRE = regexp.MustCompile(`#\s*(?:tag=)?(v?\d+(?:\.\d+){0,3}(?:-[0-9A-Za-z.]+)?)\s*$`)
)

// setupRuntimes maps the setup-* actions' version inputs to runtime names.
var setupRuntimes = map[string]string{
	"node": "nodejs", "python": "python", "go": "go", "java": "java", "ruby": "ruby",
	"dotnet": "dotnet", "deno": "deno", "bun": "bun",
}

// isWorkflow reports whether p is a GitHub Actions workflow: only those in
// the repo's own .github/workflows run.
func isWorkflow(p string) bool {
	ext := path.Ext(p)
	return (ext == ".yml" || ext == ".yaml") && path.Dir(p) == ".github/workflows"
}

// workflow reads the actions a workflow uses, the runtime versions it sets
// up and the GitHub-hosted runners it runs on. All of them are CI-only.
func (m *mapping) workflow(p string) {
	f := m.read(p, m.lim.MaxFileSize, false)
	if f == nil {
		return
	}
	for i, line := range f.lines {
		n := i + 1
		if mm := usesRE.FindStringSubmatch(line); mm != nil {
			m.uses(f, n, mm[1], line)
			continue
		}
		if mm := setupRE.FindStringSubmatch(line); mm != nil {
			for _, v := range listValues(mm[2]) {
				m.add(runtimeItem(setupRuntimes[mm[1]], v, true, f.ev(n, v)))
			}
			continue
		}
		if mm := runsOnRE.FindStringSubmatch(line); mm != nil && runnerRE.MatchString(mm[1]) {
			m.add(model.StackItem{Kind: model.ItemKindPlatform, Ecosystem: "github-actions", Name: "runner",
				Label: "GitHub-hosted runner", Version: mm[1], Direct: true, Dev: true,
				Evidence: []model.Evidence{f.ev(n, mm[1])}})
		}
	}
}

// uses reads one step's action and the version it runs. An action pinned to
// a commit runs the tag its comment names, when it names one: the version
// to compare with the action's releases.
func (m *mapping) uses(f *textFile, n int, ref, line string) {
	switch {
	case strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../"):
		return // an action in this repo
	case strings.HasPrefix(ref, "docker://"):
		image := strings.TrimPrefix(ref, "docker://")
		_, version := splitImage(image)
		it := imageItem(image, f.ev(n, version, image))
		it.Dev = true
		m.add(it)
		return
	}
	action, version, ok := strings.Cut(ref, "@")
	parts := strings.SplitN(action, "/", 3)
	if !ok || version == "" || len(parts) < 2 {
		return
	}
	if commitRE.MatchString(version) {
		if mm := pinnedTagRE.FindStringSubmatch(line); mm != nil {
			version = mm[1]
		}
	}
	m.add(model.StackItem{Kind: model.ItemKindAction, Ecosystem: "github-actions", Name: parts[0] + "/" + parts[1],
		Version: version, Direct: true, Evidence: []model.Evidence{f.ev(n, version)}})
}

// listValues reads a YAML scalar or flow list of versions: `16`, `"3.8"` or
// `[16, 18]`. Expressions such as ${{ matrix.node }} are skipped.
func listValues(s string) []string {
	s = strings.TrimSpace(hashCommentRE.ReplaceAllString(s, ""))
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	var out []string
	for _, v := range strings.Split(s, ",") {
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" || strings.Contains(v, "${{") || strings.ContainsAny(v, "|>") {
			continue
		}
		out = append(out, v)
	}
	return out
}
