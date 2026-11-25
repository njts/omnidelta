package mapper

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

// npmFiles are the npm manifest and lockfile of one folder.
type npmFiles struct{ manifest, lock string }

// npmPackage is one installed package in a lockfile.
type npmPackage struct {
	name, version string
	dev           bool
	top           bool // installed at the top of node_modules, so it is what a direct dependency resolves to
	ev            model.Evidence
}

var semverRE = regexp.MustCompile(`^=?v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)$`)

// exactSemver returns the version a spec pins exactly, or "".
func exactSemver(spec string) string {
	if mm := semverRE.FindStringSubmatch(strings.TrimSpace(spec)); mm != nil {
		return mm[1]
	}
	return ""
}

// npm reads one folder's package.json and its lockfile together, so direct
// dependencies show the version the lockfile resolved.
func (m *mapping) npm(d *npmFiles) {
	locked := m.npmLock(d.lock)
	top := map[string]string{}
	for _, p := range locked {
		if p.top {
			top[p.name] = p.version
		}
	}
	direct := map[string]bool{}
	if d.manifest != "" {
		if f := m.read(d.manifest, m.lim.MaxFileSize, true); f != nil {
			for _, sec := range []struct {
				name string
				dev  bool
			}{{"dependencies", false}, {"optionalDependencies", false}, {"devDependencies", true}} {
				jsonEntries(f.data, sec.name, func(name string, line int, raw json.RawMessage) {
					var spec string
					if name == "" || json.Unmarshal(raw, &spec) != nil {
						return
					}
					direct[name] = true
					it := model.StackItem{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: name, Direct: true, Dev: sec.dev}
					it.Version = exactSemver(spec)
					if v, ok := top[name]; ok {
						it.Version = v
					}
					if spec != it.Version {
						it.Constraint = spec
					}
					it.Evidence = []model.Evidence{f.ev(line, spec, name)}
					m.add(it)
				})
			}
			jsonEntries(f.data, "engines", func(name string, line int, raw json.RawMessage) {
				var spec string
				if name != "node" || json.Unmarshal(raw, &spec) != nil {
					return
				}
				it := runtimeItem("nodejs", exactSemver(spec), false, f.ev(line, spec))
				if spec != it.Version {
					it.Constraint = spec
				}
				m.add(it)
			})
		}
	}
	for _, p := range locked {
		if p.top && direct[p.name] {
			continue
		}
		m.add(model.StackItem{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: p.name, Version: p.version, Dev: p.dev,
			Evidence: []model.Evidence{p.ev}})
	}
}

// npmLock reads package-lock.json or npm-shrinkwrap.json, in any lockfile
// version.
func (m *mapping) npmLock(p string) []npmPackage {
	if p == "" {
		return nil
	}
	f := m.read(p, m.lim.MaxLockSize, true)
	if f == nil {
		return nil
	}
	var out []npmPackage
	var entry struct {
		Version string `json:"version"`
		Dev     bool   `json:"dev"`
		Link    bool   `json:"link"`
	}
	// Lockfile versions 2 and 3 list every package under "packages", keyed by
	// its folder: "node_modules/a", or "node_modules/a/node_modules/b" when
	// nested.
	jsonEntries(f.data, "packages", func(key string, line int, raw json.RawMessage) {
		i := strings.LastIndex(key, "node_modules/")
		if i < 0 {
			return // the root package or a workspace folder
		}
		entry.Version, entry.Dev, entry.Link = "", false, false
		if json.Unmarshal(raw, &entry) != nil || entry.Link || entry.Version == "" {
			return
		}
		name := key[i+len("node_modules/"):]
		out = append(out, npmPackage{name: name, version: entry.Version, dev: entry.Dev, top: i == 0, ev: f.ev(line, name)})
	})
	if out != nil {
		return out
	}
	// Version 1 nests packages under "dependencies"; the top level is enough
	// to resolve direct dependencies.
	jsonEntries(f.data, "dependencies", func(name string, line int, raw json.RawMessage) {
		entry.Version, entry.Dev = "", false
		if json.Unmarshal(raw, &entry) != nil || entry.Version == "" {
			return
		}
		out = append(out, npmPackage{name: name, version: entry.Version, dev: entry.Dev, top: true, ev: f.ev(line, name)})
	})
	return out
}

// jsonEntries calls fn for each member of the top-level object's member
// named section, when that member is an object, with the line its key is on.
// It streams, so large lockfiles are not held twice in memory.
func jsonEntries(data []byte, section string, fn func(key string, line int, raw json.RawMessage)) {
	dec := json.NewDecoder(bytes.NewReader(data))
	lines := lineCounter{data: data}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return
		}
		if key, _ := t.(string); key != section {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return
		}
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return
			}
			key, _ := t.(string)
			line := lines.at(dec.InputOffset())
			var raw json.RawMessage
			if dec.Decode(&raw) != nil {
				return
			}
			fn(key, line, raw)
		}
		return
	}
}

// lineCounter turns increasing byte offsets into line numbers.
type lineCounter struct {
	data []byte
	off  int64
	line int
}

func (c *lineCounter) at(off int64) int {
	if c.line == 0 || off < c.off {
		c.off, c.line = 0, 1
	}
	off = min(off, int64(len(c.data)))
	c.line += bytes.Count(c.data[c.off:off], []byte{'\n'})
	c.off = off
	return c.line
}
