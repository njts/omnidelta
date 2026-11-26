// Package mapper reads a repo's files and lists what its code depends on:
// runtimes, hosted services, platforms, libraries, container images and CI
// actions, each with the file and line that show it.
//
// The mapper only reads. Nothing from the repo is run, installed or built,
// and its contents are treated as data.
package mapper

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/njts/omnidelta/internal/model"
)

// Limits bound how much of a repo the mapper reads.
type Limits struct {
	MaxFiles    int   // files listed; the walk stops after this many
	MaxFileSize int64 // bytes read from one manifest or source file
	MaxLockSize int64 // bytes read from one lockfile
	MaxSource   int64 // bytes of source code scanned for imports, in total
}

// DefaultLimits suit repos up to a large monorepo.
var DefaultLimits = Limits{MaxFiles: 200_000, MaxFileSize: 2 << 20, MaxLockSize: 32 << 20, MaxSource: 128 << 20}

// Result is what the mapper found in a repo.
type Result struct {
	Items     []model.StackItem
	Files     int  // files listed
	Truncated bool // a limit cut the reading short, so items may be missing
}

const (
	maxEvidence = 8   // evidence lines kept per item
	maxSnippet  = 160 // characters of a line kept as its snippet
)

// skipDirs are never read: installed or vendored dependencies, build output,
// caches, test fixtures and version control.
var skipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true,
	"node_modules": true, "bower_components": true, "jspm_packages": true, "vendor": true, "third_party": true,
	".venv": true, "venv": true, "virtualenv": true, "site-packages": true, "__pycache__": true,
	".tox": true, ".nox": true, ".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true,
	"dist": true, "build": true, "out": true, "target": true, "coverage": true,
	".next": true, ".nuxt": true, ".svelte-kit": true, ".output": true, ".turbo": true, ".cache": true,
	".parcel-cache": true, ".gradle": true, ".terraform": true, ".serverless": true, ".vercel": true,
	".netlify": true, ".yarn": true, ".pnpm-store": true,
	"testdata": true, "fixtures": true, "__fixtures__": true, "__mocks__": true,
}

// Map walks fsys and returns everything it depends on, merged so that each
// item appears once with all the lines that show it.
func Map(fsys fs.FS, lim Limits) (Result, error) { return MapContext(context.Background(), fsys, lim) }

// MapContext is Map that stops once ctx ends, and then returns ctx's error.
func MapContext(ctx context.Context, fsys fs.FS, lim Limits) (Result, error) {
	var files []string
	truncated := false
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == "." {
				return err
			}
			return nil // an unreadable entry is skipped
		}
		if d.IsDir() {
			if p != "." && skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if len(files) >= lim.MaxFiles {
			truncated = true
			return fs.SkipAll
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	m := &mapping{ctx: ctx, fsys: fsys, lim: lim, items: map[string]*model.StackItem{}}
	m.run(files)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return Result{Items: m.sorted(), Files: len(files), Truncated: truncated || m.truncated}, nil
}

// mapping is one run of the mapper over a repo.
type mapping struct {
	ctx        context.Context // the mapping stops when it ends
	fsys       fs.FS
	lim        Limits
	items      map[string]*model.StackItem
	truncated  bool
	sourceRead int64
}

func (m *mapping) run(files []string) {
	npmDirs := map[string]*npmFiles{}
	pyDirs := map[string]*pyFiles{}
	var sources, envFiles []string
	npmDir := func(dir string) *npmFiles {
		if npmDirs[dir] == nil {
			npmDirs[dir] = &npmFiles{}
		}
		return npmDirs[dir]
	}
	pyDir := func(dir string) *pyFiles {
		if pyDirs[dir] == nil {
			pyDirs[dir] = &pyFiles{}
		}
		return pyDirs[dir]
	}

	for _, p := range files {
		if m.ctx.Err() != nil {
			return
		}
		dir, base := path.Dir(p), path.Base(p)
		switch {
		case base == "go.mod":
			m.goMod(p)
		case base == "package.json":
			npmDir(dir).manifest = p
		case base == "package-lock.json" || base == "npm-shrinkwrap.json":
			npmDir(dir).lock = p
		case isRequirements(p):
			m.requirements(p)
		case base == "pyproject.toml":
			pyDir(dir).project = p
		case base == "poetry.lock":
			pyDir(dir).locks = append(pyDir(dir).locks, p)
		case base == "uv.lock":
			pyDir(dir).locks = append(pyDir(dir).locks, p)
		case base == ".python-version":
			m.pythonVersion(p)
		case base == "runtime.txt":
			m.runtimeTxt(p)
		case base == ".nvmrc" || base == ".node-version":
			m.nodeVersion(p)
		case base == ".tool-versions":
			m.toolVersions(p)
		case isDockerfile(base):
			m.dockerfile(p)
		case isCompose(base):
			m.compose(p)
		case isWorkflow(p):
			m.workflow(p)
		case isEnvTemplate(base):
			envFiles = append(envFiles, p)
		}
		if info, ok := platformFiles[base]; ok {
			m.platform(p, info)
		}
		if langOf(p) != langNone {
			sources = append(sources, p)
		}
	}
	for _, dir := range sortedKeys(npmDirs) {
		if m.ctx.Err() != nil {
			return
		}
		m.npm(npmDirs[dir])
	}
	for _, dir := range sortedKeys(pyDirs) {
		if m.ctx.Err() != nil {
			return
		}
		m.pyproject(pyDirs[dir])
	}
	m.services(sources, envFiles)
}

// add records an item, merging it with an earlier one of the same key.
func (m *mapping) add(it model.StackItem) {
	if it.Label == "" {
		it.Label = it.Name
	}
	key := it.Key()
	prev, ok := m.items[key]
	if !ok {
		it.State = model.ItemStateProposed
		it.Evidence = mergeEvidence(nil, it.Evidence)
		m.items[key] = &it
		return
	}
	prev.Direct = prev.Direct || it.Direct
	prev.Dev = prev.Dev && it.Dev
	if prev.Constraint == "" {
		prev.Constraint = it.Constraint
	}
	prev.Evidence = mergeEvidence(prev.Evidence, it.Evidence)
}

func mergeEvidence(have, more []model.Evidence) []model.Evidence {
	if have == nil {
		have = []model.Evidence{}
	}
	for _, e := range more {
		if len(have) >= maxEvidence {
			break
		}
		if !slices.ContainsFunc(have, func(h model.Evidence) bool { return h.File == e.File && h.Line == e.Line }) {
			have = append(have, e)
		}
	}
	return have
}

func (m *mapping) sorted() []model.StackItem {
	out := make([]model.StackItem, 0, len(m.items))
	for _, it := range m.items {
		// What the code itself declares comes before what CI sets up.
		slices.SortStableFunc(it.Evidence, func(a, b model.Evidence) int {
			return boolCmp(isCI(a.File), isCI(b.File))
		})
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ka, kb := slices.Index(model.ItemKinds, a.Kind), slices.Index(model.ItemKinds, b.Kind); ka != kb {
			return ka < kb
		}
		if a.Direct != b.Direct {
			return a.Direct
		}
		if a.Dev != b.Dev {
			return !a.Dev
		}
		if la, lb := strings.ToLower(a.Label), strings.ToLower(b.Label); la != lb {
			return la < lb
		}
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		return a.Version < b.Version
	})
	return out
}

// textFile is one file read whole, split into lines for evidence.
type textFile struct {
	path     string
	data     []byte
	lines    []string
	snippets map[int]string // made so far, by line: a line is cut once however often it is evidence
}

// read returns the file at p, or nil when it is missing, binary or larger
// than max. A required file over the limit marks the result truncated.
func (m *mapping) read(p string, max int64, required bool) *textFile {
	f, err := m.fsys.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil
	}
	if int64(len(data)) > max {
		if required {
			m.truncated = true
		}
		return nil
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil // binary
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return &textFile{path: p, data: data, lines: strings.Split(text, "\n")}
}

// ev is evidence for line n (1-based) of f. The first of marks that appears
// in the line is highlighted.
func (f *textFile) ev(n int, marks ...string) model.Evidence {
	e := model.Evidence{File: f.path}
	if n < 1 || n > len(f.lines) {
		return e
	}
	e.Line = n
	s, ok := f.snippets[n]
	if !ok {
		s = snippetOf(f.lines[n-1])
		if f.snippets == nil {
			f.snippets = map[int]string{}
		}
		f.snippets[n] = s
	}
	e.Snippet = s
	for _, mark := range marks {
		if mark != "" && strings.Contains(s, mark) {
			e.Highlight = mark
			break
		}
	}
	return e
}

// snippetOf is a line as evidence shows it: trimmed, as valid UTF-8, and
// cut to maxSnippet characters. Of a long line it converts no more than it
// keeps, as a one-line lockfile can hold a whole repo's dependencies.
func snippetOf(line string) string {
	line = strings.TrimSpace(line)
	cut := false
	if len(line) > 4*maxSnippet { // a character is at most 4 bytes
		line, cut = line[:4*maxSnippet], true
	}
	s := strings.ToValidUTF8(line, "�")
	if utf8.RuneCountInString(s) > maxSnippet {
		s, cut = string([]rune(s)[:maxSnippet]), true
	}
	if cut {
		s += "…"
	}
	return s
}

// find returns the first line (1-based) at or after from that satisfies ok,
// or 0.
func (f *textFile) find(from int, ok func(string) bool) int {
	for i := max(from, 1) - 1; i < len(f.lines); i++ {
		if ok(f.lines[i]) {
			return i + 1
		}
	}
	return 0
}

// firstLine is the first line that is neither blank nor a comment.
func (f *textFile) firstLine() int {
	n := f.find(1, func(s string) bool {
		s = strings.TrimSpace(s)
		return s != "" && !strings.HasPrefix(s, "#") && !strings.HasPrefix(s, "//")
	})
	return max(n, 1)
}

func isCI(p string) bool { return strings.HasPrefix(p, ".github/") }

func boolCmp(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// isTestPath reports whether p is test code.
func isTestPath(p string) bool {
	base := path.Base(p)
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") || strings.HasPrefix(base, "test_") {
		return true
	}
	for _, s := range []string{".test.", ".spec."} {
		if strings.Contains(base, s) {
			return true
		}
	}
	for _, part := range strings.Split(path.Dir(p), "/") {
		switch part {
		case "test", "tests", "__tests__", "spec", "e2e":
			return true
		}
	}
	return false
}
