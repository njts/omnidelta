package mapper

import (
	"path"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/njts/omnidelta/internal/model"
)

var (
	pyNormRE      = regexp.MustCompile(`[-_.]+`)
	pyReqRE       = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)\s*(?:\[[^\]]*\])?\s*(.*)$`)
	hashCommentRE = regexp.MustCompile(`(^|\s)#.*$`)
	requirementRE = regexp.MustCompile(`(?i)^(?:.*[-_.])?requirements(?:[-_.].*)?\.txt$`)
	devNameRE     = regexp.MustCompile(`(?i)(^|[-_./])(dev|develop|development|test|tests|testing|lint|docs?|ci|typing)([-_./]|$)`)
	bareVersionRE = regexp.MustCompile(`^\d+(?:\.\d+)*$`)
	lockKeyRE     = regexp.MustCompile(`^(name|version|category)\s*=\s*"([^"]*)"`)
	lockLocalRE   = regexp.MustCompile(`^source\s*=\s*\{.*\b(?:editable|virtual)\s*=`)
	tomlStringRE  = regexp.MustCompile(`"((?:[^"\\\n]|\\.)*)"|'([^'\n]*)'`)
	tomlKeyRE     = regexp.MustCompile(`^\s*("?)([A-Za-z0-9_.-]+)("?)\s*=`)
)

// maxPyproject is the largest pyproject.toml decoded.
const maxPyproject = 256 << 10

// normalizePy is a package name as PyPI compares it (PEP 503).
func normalizePy(name string) string {
	return strings.ToLower(pyNormRE.ReplaceAllString(name, "-"))
}

func isRequirements(p string) bool {
	base := path.Base(p)
	if requirementRE.MatchString(base) {
		return true
	}
	return path.Ext(base) == ".txt" && path.Base(path.Dir(p)) == "requirements"
}

// isDevFile reports whether a requirements file or dependency group holds
// development-only packages, going by its name.
func isDevFile(name string) bool { return devNameRE.MatchString(name) }

// parseRequirement splits a PEP 508 requirement into name and version spec,
// dropping extras and environment markers. Direct URL references are skipped.
func parseRequirement(s string) (name, spec string, ok bool) {
	s, _, _ = strings.Cut(s, ";")
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "://") || strings.Contains(s, " @ ") {
		return "", "", false
	}
	mm := pyReqRE.FindStringSubmatch(s)
	if mm == nil {
		return "", "", false
	}
	spec = strings.TrimSpace(strings.Trim(strings.TrimSpace(mm[2]), "()"))
	return mm[1], spec, true
}

// pinnedPy returns the version a PEP 440 spec pins exactly, or "".
func pinnedPy(spec string) string {
	for _, op := range []string{"===", "=="} {
		if v, ok := strings.CutPrefix(spec, op); ok {
			v = strings.TrimSpace(v)
			if v == "" || strings.ContainsAny(v, ",*<>!~ ") {
				return ""
			}
			return v
		}
	}
	return ""
}

func pyItem(name, spec, version string, dev bool) model.StackItem {
	it := model.StackItem{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: normalizePy(name), Label: name,
		Version: version, Direct: true, Dev: dev}
	if spec != "" && spec != "=="+version && spec != version {
		it.Constraint = spec
	}
	return it
}

// requirements reads a pip requirements file.
func (m *mapping) requirements(p string) {
	f := m.read(p, m.lim.MaxFileSize, true)
	if f == nil {
		return
	}
	dev := isDevFile(path.Base(p)) || isDevFile(path.Base(path.Dir(p)))
	for i := 0; i < len(f.lines); i++ {
		start := i + 1
		line := f.lines[i]
		if continues(line) && i+1 < len(f.lines) {
			// Joined once, not copied again for every line that follows.
			var b strings.Builder
			for continues(line) && i+1 < len(f.lines) {
				b.WriteString(strings.TrimSuffix(strings.TrimRight(line, " \t"), `\`))
				b.WriteByte(' ')
				i++
				line = f.lines[i]
			}
			b.WriteString(line)
			line = b.String()
		}
		s := strings.TrimSpace(hashCommentRE.ReplaceAllString(line, ""))
		if s == "" || strings.HasPrefix(s, "-") {
			continue // blank, a comment, or an option such as -r or --index-url
		}
		if j := strings.Index(s, " --"); j >= 0 {
			s = s[:j] // per-requirement options such as --hash
		}
		name, spec, ok := parseRequirement(s)
		if !ok {
			continue
		}
		it := pyItem(name, spec, pinnedPy(spec), dev)
		it.Evidence = []model.Evidence{f.ev(start, it.Version, name)}
		m.add(it)
	}
}

// continues reports whether a requirements line goes on in the next.
func continues(line string) bool { return strings.HasSuffix(strings.TrimRight(line, " \t"), `\`) }

// pyFiles are the pyproject.toml and lockfiles of one folder.
type pyFiles struct {
	project string
	locks   []string
}

type pyproject struct {
	Project struct {
		Dependencies         []string            `toml:"dependencies"`
		OptionalDependencies map[string][]string `toml:"optional-dependencies"`
		RequiresPython       string              `toml:"requires-python"`
	} `toml:"project"`
	DependencyGroups map[string][]any `toml:"dependency-groups"`
	Tool             struct {
		Poetry struct {
			Dependencies    map[string]any `toml:"dependencies"`
			DevDependencies map[string]any `toml:"dev-dependencies"`
			Group           map[string]struct {
				Dependencies map[string]any `toml:"dependencies"`
			} `toml:"group"`
		} `toml:"poetry"`
	} `toml:"tool"`
}

type pyLocked struct {
	name, version string
	dev           bool
	ev            model.Evidence
}

// pyproject reads pyproject.toml (PEP 621, PEP 735 and Poetry) with the
// folder's poetry.lock or uv.lock, which give the resolved versions.
func (m *mapping) pyproject(d *pyFiles) {
	locked := map[string]pyLocked{}
	var lockOrder []string
	for _, p := range d.locks {
		for _, l := range m.pyLock(p) {
			key := normalizePy(l.name)
			if _, dup := locked[key]; !dup {
				locked[key] = l
				lockOrder = append(lockOrder, key)
			}
		}
	}
	direct := map[string]bool{}
	if d.project != "" {
		// go-toml checks each key against every earlier one, so the time a
		// file takes grows with the square of its keys: only a pyproject.toml
		// of a size people write is decoded.
		if f := m.read(d.project, min(maxPyproject, m.lim.MaxFileSize), true); f != nil {
			var pp pyproject
			if toml.Unmarshal(f.data, &pp) == nil {
				m.pyprojectItems(f, pp, locked, direct)
			}
		}
	}
	for _, key := range lockOrder {
		if direct[key] {
			continue
		}
		l := locked[key]
		it := pyItem(l.name, "", l.version, l.dev)
		it.Direct = false
		it.Evidence = []model.Evidence{l.ev}
		m.add(it)
	}
}

func (m *mapping) pyprojectItems(f *textFile, pp pyproject, locked map[string]pyLocked, direct map[string]bool) {
	// The line of each requirement and of each key, found in one pass
	// rather than by a search of the whole file for every dependency.
	quoted, keys := map[string]int{}, map[string]int{}
	for i, l := range f.lines {
		for _, q := range tomlStringRE.FindAllStringSubmatch(l, -1) {
			if s := q[1] + q[2]; quoted[s] == 0 {
				quoted[s] = i + 1
			}
		}
		if k := tomlKeyRE.FindStringSubmatch(l); k != nil && keys[k[2]] == 0 {
			keys[k[2]] = i + 1
		}
	}
	resolve := func(name, spec, version string, dev bool, line int) {
		if l, ok := locked[normalizePy(name)]; ok {
			version = l.version
		}
		it := pyItem(name, spec, version, dev)
		it.Evidence = []model.Evidence{f.ev(line, version, name)}
		direct[it.Name] = true
		m.add(it)
	}
	pep508 := func(req string, dev bool) {
		name, spec, ok := parseRequirement(req)
		if !ok {
			return
		}
		resolve(name, spec, pinnedPy(spec), dev, quoted[req])
	}
	for _, r := range pp.Project.Dependencies {
		pep508(r, false)
	}
	for _, group := range sortedKeys(pp.Project.OptionalDependencies) {
		for _, r := range pp.Project.OptionalDependencies[group] {
			pep508(r, isDevFile(group))
		}
	}
	for _, group := range sortedKeys(pp.DependencyGroups) {
		for _, r := range pp.DependencyGroups[group] {
			if s, ok := r.(string); ok {
				pep508(s, true)
			}
		}
	}
	if rp := pp.Project.RequiresPython; rp != "" {
		line := f.find(1, func(s string) bool { return strings.HasPrefix(strings.TrimSpace(s), "requires-python") })
		it := runtimeItem("python", "", false, f.ev(line, rp))
		it.Constraint = rp
		m.add(it)
	}

	poetry := func(deps map[string]any, dev bool) {
		for _, name := range sortedKeys(deps) {
			spec := poetrySpec(deps[name])
			line := keys[name]
			if strings.EqualFold(name, "python") {
				it := runtimeItem("python", "", false, f.ev(line, spec))
				it.Constraint = spec
				m.add(it)
				continue
			}
			version := ""
			if bareVersionRE.MatchString(spec) {
				version = spec // Poetry reads a bare version as an exact pin
			} else {
				version = pinnedPy(spec)
			}
			resolve(name, spec, version, dev, line)
		}
	}
	p := pp.Tool.Poetry
	poetry(p.Dependencies, false)
	poetry(p.DevDependencies, true)
	for _, group := range sortedKeys(p.Group) {
		poetry(p.Group[group].Dependencies, group != "main")
	}
}

// poetrySpec is the version spec of a Poetry dependency, written either as
// a string or as a table with a version key.
func poetrySpec(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		if s, ok := v["version"].(string); ok {
			return s
		}
	}
	return ""
}

// pyLock reads poetry.lock or uv.lock. Both list [[package]] tables with a
// name and a version. The project itself, in uv.lock, is skipped. The tables
// are read line by line, as both tools write them: a TOML decoder checks each
// key against every earlier one, and a lockfile may be 32 MiB.
func (m *mapping) pyLock(p string) []pyLocked {
	f := m.read(p, m.lim.MaxLockSize, true)
	if f == nil {
		return nil
	}
	var out []pyLocked
	var cur *pyLocked
	skip, own := false, false // own: still in the package's own keys, before any sub-table
	done := func() {
		if cur != nil && cur.name != "" && cur.version != "" && !skip {
			out = append(out, *cur)
		}
		cur, skip, own = nil, false, false
	}
	for i, line := range f.lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") {
			if s == "[[package]]" {
				done()
				cur, own = &pyLocked{}, true
			} else {
				own = false // a sub-table, or another table, ends the package's own keys
			}
			continue
		}
		if !own {
			continue
		}
		if mm := lockKeyRE.FindStringSubmatch(s); mm != nil {
			switch mm[1] {
			case "name":
				cur.name, cur.ev = mm[2], f.ev(i+1, mm[2])
			case "version":
				cur.version = mm[2]
			case "category":
				cur.dev = mm[2] == "dev"
			}
		} else if lockLocalRE.MatchString(s) {
			skip = true // the project itself, or a package beside it
		}
	}
	done()
	return out
}
