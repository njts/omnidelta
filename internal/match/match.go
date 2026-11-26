// Package match finds the lines of a repo that an upstream change touches:
// the places that use a symbol the change names, or that pin a version it
// mentions. It reads the repo's files and never runs them.
package match

import (
	"bufio"
	"bytes"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/njts/omnidelta/internal/model"
)

// Hit is a line of code that names a symbol.
type Hit struct {
	File    string
	Line    int
	Snippet string
	Match   string // what was found on the line
}

// Evidence turns a hit into card evidence.
func (h Hit) Evidence() model.Evidence {
	return model.Evidence{File: h.File, Line: h.Line, Snippet: h.Snippet, Highlight: h.Match}
}

// Index holds a repo's code, read once, for searching.
type Index struct {
	files []file
}

type file struct {
	path  string
	lines []string
}

// skipDirs and skipFiles hold what is not the repo's own code.
var (
	skipDirs = map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "third_party": true, ".venv": true, "venv": true,
		"__pycache__": true, "dist": true, "build": true, "target": true, ".next": true, "coverage": true, "testdata": true,
	}
	skipFiles = map[string]bool{
		"package-lock.json": true, "npm-shrinkwrap.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "go.sum": true,
		"poetry.lock": true, "uv.lock": true, "Pipfile.lock": true, "Cargo.lock": true, "composer.lock": true, "Gemfile.lock": true,
	}
	codeExts = map[string]bool{
		".py": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true, ".go": true,
		".rb": true, ".java": true, ".kt": true, ".php": true, ".cs": true, ".rs": true, ".swift": true, ".vue": true, ".svelte": true,
		".yml": true, ".yaml": true, ".toml": true, ".cfg": true, ".ini": true, ".html": true, ".jinja": true, ".j2": true,
		".tmpl": true, ".sh": true, ".tf": true, ".json": true,
	}
	codeNames = map[string]bool{"Dockerfile": true, "Makefile": true, "Procfile": true, ".nvmrc": true, ".python-version": true}
)

const (
	maxFile  = 1 << 20  // bytes read from one file
	maxTotal = 64 << 20 // bytes read from the repo
)

// NewIndex reads the repo's code files.
func NewIndex(fsys fs.FS) (*Index, error) {
	ix := &Index{}
	total := 0
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != "." && skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		base := path.Base(p)
		if !d.Type().IsRegular() || skipFiles[base] || !(codeExts[path.Ext(base)] || codeNames[base] || strings.HasPrefix(base, "Dockerfile")) {
			return nil
		}
		if total > maxTotal {
			return fs.SkipAll
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil || len(b) > maxFile || bytes.IndexByte(b, 0) >= 0 {
			return nil
		}
		total += len(b)
		var lines []string
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(make([]byte, 64<<10), maxFile)
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		ix.files = append(ix.files, file{path: p, lines: lines})
		return nil
	})
	return ix, err
}

// common words a single-word symbol must not be, or every repo would match.
var common = map[string]bool{
	"session": true, "config": true, "client": true, "request": true, "response": true, "error": true, "default": true,
	"create": true, "update": true, "delete": true, "options": true, "settings": true, "message": true, "messages": true,
	"model": true, "models": true, "input": true, "output": true, "result": true, "results": true, "value": true, "values": true,
	"string": true, "number": true, "object": true, "array": true, "params": true, "headers": true, "timeout": true,
}

// Patterns turns a change's symbols into what to search for, most specific
// first: the symbol as written, then its last two dotted parts, and single
// words only when they are distinctive.
func Patterns(symbols []string) []string { return patterns(symbols, distinctive) }

// Loose is Patterns for symbols that a vulnerability database or an
// advisory marks as code, which need less proof of being code: a single
// word is searched for when it has four letters and is not common, so
// template and xmlattr count.
func Loose(symbols []string) []string {
	return patterns(symbols, func(s string) bool { return len(s) >= 4 && !common[strings.ToLower(s)] })
}

func patterns(symbols []string, single func(string) bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range symbols {
		s = strings.TrimSpace(s)
		s = strings.TrimSuffix(strings.TrimPrefix(s, "@"), "()")
		s = strings.Trim(s, "`'\" :")
		if len(s) < 3 || strings.ContainsAny(s, " \t") {
			continue
		}
		parts := strings.Split(s, ".")
		if len(parts) >= 2 {
			add(s)
			if len(parts) >= 3 {
				add(strings.Join(parts[len(parts)-2:], "."))
			}
			continue
		}
		if single(s) {
			add(s)
		}
	}
	return out
}

// distinctive reports whether a single word is unlikely to appear by
// chance: long enough, not common, and shaped like an identifier, a flag or
// a model name.
func distinctive(s string) bool {
	if len(s) < 5 || common[strings.ToLower(s)] {
		return false
	}
	if strings.HasPrefix(s, "--") && len(s) >= 6 {
		return true
	}
	upper, under, digit, dash := false, false, false, false
	for i, r := range s {
		switch {
		case unicode.IsUpper(r) && i > 0:
			upper = true
		case r == '_':
			under = true
		case unicode.IsDigit(r):
			digit = true
		case r == '-':
			dash = true
		}
	}
	return upper || under || digit || dash && len(s) >= 8
}

// Find returns the lines that contain a pattern as a whole word, trying
// patterns in order and stopping at the first that is found, up to max hits.
// It returns the pattern that matched.
func (ix *Index) Find(patterns []string, max int) ([]Hit, string) {
	for _, p := range patterns {
		re := regexp.MustCompile(`(?:^|[^A-Za-z0-9_])` + regexp.QuoteMeta(p) + `(?:$|[^A-Za-z0-9_])`)
		var hits []Hit
		for _, f := range ix.files {
			for i, l := range f.lines {
				if !strings.Contains(l, p) || !re.MatchString(l) {
					continue
				}
				hits = append(hits, Hit{File: f.path, Line: i + 1, Snippet: snippet(l), Match: p})
				if len(hits) == max {
					return hits, p
				}
			}
		}
		if len(hits) > 0 {
			sort.SliceStable(hits, func(i, j int) bool { return hits[i].File < hits[j].File })
			return hits, p
		}
	}
	return nil, ""
}

// FindAll returns the lines that use any of the patterns as a whole word,
// up to max, each line once: every use of what an advisory names, not only
// of the first name found. It returns the patterns that were found.
func (ix *Index) FindAll(patterns []string, max int) ([]Hit, []string) {
	seen := map[string]bool{}
	var hits []Hit
	var found []string
	for _, p := range patterns {
		if len(hits) == max {
			break
		}
		hs, _ := ix.Find([]string{p}, max+8)
		n := 0
		for _, h := range hs {
			k := h.File + ":" + strconv.Itoa(h.Line)
			if seen[k] || len(hits) == max || comment(h.Snippet) {
				continue
			}
			seen[k] = true
			hits = append(hits, h)
			n++
		}
		if n > 0 {
			found = append(found, p)
		}
	}
	return hits, found
}

// comment reports whether a line is only a comment, which names things
// without using them.
func comment(line string) bool {
	l := strings.TrimSpace(line)
	for _, p := range []string{"//", "#", "/*", "<!--", "{#", "* "} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return l == "*"
}

// Around returns a line of a file with up to before lines above it and
// after lines below it, as the file has them, for judging how the line is
// used. It is empty when the file is not in the index.
func (ix *Index) Around(file string, line, before, after int) string {
	for _, f := range ix.files {
		if f.path != file {
			continue
		}
		from, to := max(line-1-before, 0), min(line+after, len(f.lines))
		if line < 1 || line > len(f.lines) {
			return ""
		}
		var b strings.Builder
		for i := from; i < to; i++ {
			l := f.lines[i]
			if r := []rune(l); len(r) > 160 {
				l = string(r[:160]) + "…"
			}
			b.WriteString(l)
			b.WriteByte('\n')
		}
		return strings.TrimRight(b.String(), "\n")
	}
	return ""
}

func snippet(l string) string {
	s := strings.TrimSpace(l)
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}

// MentionsVersion reports whether text names an item's release line next to
// its name, as in "Python 3.8", "Python 3.8.20" or "Node.js 16", or a
// service's dated API version such as Stripe's "2020-08-27". Bare numbers
// are not enough: "16" alone is in too many dates.
func MentionsVersion(text string, it model.StackItem) bool {
	v := versionOf(it)
	if v == "" {
		return false
	}
	if strings.Count(v, "-") == 2 && len(v) == 10 { // a dated API version
		return strings.Contains(text, v)
	}
	name := regexp.QuoteMeta(it.Label)
	if it.Kind == model.ItemKindImage {
		name = regexp.QuoteMeta(it.Name)
	}
	re, err := regexp.Compile(`(?i)\b` + name + `\D{0,12}?\b` + regexp.QuoteMeta(v) + `(?:$|[^0-9])`)
	if err != nil {
		return false
	}
	if re.MatchString(text) {
		return true
	}
	// A list after the name: "Python 3.7 and 3.8", "Node.js 16, 18 or 20".
	list, err := regexp.Compile(`(?i)\b` + name + `(?:\s+versions?)?\s+v?(\d+(?:\.\d+)*(?:\s*(?:,|/|&|\band\b|\bor\b)\s*v?\d+(?:\.\d+)*)+)`)
	if err != nil {
		return false
	}
	for _, m := range list.FindAllStringSubmatch(text, -1) {
		for _, got := range listedVersion.FindAllString(m[1], -1) {
			if got == v {
				return true
			}
		}
	}
	return false
}

var listedVersion = regexp.MustCompile(`\d+(?:\.\d+)*`)

// VersionIn reports whether text gives the version of it that a change
// would name: its release line, or a service's dated API version. Matching
// by version needs that number in the words the source published, not
// only in a reader's title.
func VersionIn(text string, it model.StackItem) bool {
	v := versionOf(it)
	if v == "" {
		return false
	}
	if strings.Count(v, "-") == 2 && len(v) == 10 {
		return strings.Contains(text, v)
	}
	return regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(v) + `([^0-9]|$)`).MatchString(text)
}

// versionOf is the version to look for: the release line of a runtime or
// image ("3.8" of "3.8.10" or "3.8-slim"), or a service's API version.
func versionOf(it model.StackItem) string {
	v := it.Version
	if i := strings.IndexAny(v, "-_"); i > 0 && !(strings.Count(v, "-") == 2 && len(v) == 10) {
		v = v[:i] // "3.8-slim-bullseye" → "3.8"
	}
	if parts := strings.Split(v, "."); len(parts) > 2 {
		v = parts[0] + "." + parts[1]
	}
	return v
}
