package match

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Piece is a few lines of one file, kept together for searching by meaning.
type Piece struct {
	ID   string // stays the same while the file's lines do
	File string
	From int    // first line, from 1
	To   int    // last line
	Text string // the path, then the lines, with secrets blanked
}

// A piece ends at a blank line once it has minLines, and at maxLines in
// any case: small enough for its meaning to be one thing, large enough to
// show how the code uses what it calls.
const (
	minLines  = 8
	maxLines  = 24
	maxLine   = 240  // bytes kept of one line
	minText   = 40   // a piece with fewer non-space bytes says nothing
	maxJSON   = 8192 // larger JSON files are data, not configuration
	maxHTML   = 50 << 10
	longLine  = 1000 // a file with a longer line is minified or holds a blob
	maxMeanLn = 200  // nor is a file whose lines are this long on average code to read
)

// Pieces cuts the repo's own code into pieces for an index searched by
// meaning, at most limit of them (0 means no limit), and returns how many
// did not fit. What fits goes first: configuration, then the files that
// import one of deps (the app's dependencies, by name), then the rest,
// each taken in turn from every top-level folder so that no part of the
// app crowds out another.
//
// Left out: tests, generated and minified files, migrations, translations
// and fixtures. A release note is about how an app uses a dependency, and
// these are not where it does, or would match a search for the words alone.
// Credentials are blanked where they can be recognised (see blank), and
// every piece that touches a private key block is left out.
func (ix *Index) Pieces(limit int, deps []string) ([]Piece, int) {
	ranks := make([][]file, 3)
	for _, f := range ix.files {
		if !meaningful(f) {
			continue
		}
		r := 2
		switch {
		case rankOf(f.path) == 0:
			r = 0
		case imports(f, deps):
			r = 1
		}
		ranks[r] = append(ranks[r], f)
	}
	var out []Piece
	skipped := 0
	for _, files := range ranks {
		for _, f := range interleave(files) {
			for _, p := range cut(f) {
				if limit > 0 && len(out) >= limit {
					skipped++
					continue
				}
				out = append(out, p)
			}
		}
	}
	return out, skipped
}

var importish = regexp.MustCompile(`^\s*(import\s|from\s+\S+\s+import\s|export\s.*\sfrom\s|use\s|require\b)|\brequire\(|\bfrom\s+["']|^\s*"[^"]+"\s*$`)

// imports reports whether a file brings in one of the dependencies named.
func imports(f file, deps []string) bool {
	for _, l := range f.lines {
		if !importish.MatchString(l) {
			continue
		}
		low := strings.ToLower(l)
		for _, d := range deps {
			if strings.Contains(low, d) {
				return true
			}
		}
	}
	return false
}

// interleave orders files by path within each top-level folder, and takes
// one from each folder in turn.
func interleave(files []file) []file {
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	groups := map[string][]file{}
	var order []string
	for _, f := range files {
		top, _, _ := strings.Cut(f.path, "/")
		if _, ok := groups[top]; !ok {
			order = append(order, top)
		}
		groups[top] = append(groups[top], f)
	}
	out := make([]file, 0, len(files))
	for len(out) < len(files) {
		for _, g := range order {
			if fs := groups[g]; len(fs) > 0 {
				out = append(out, fs[0])
				groups[g] = fs[1:]
			}
		}
	}
	return out
}

// Lines returns lines from to to of a file, as the file has them; none
// when the file is not in the index.
func (ix *Index) Lines(file string, from, to int) []string {
	for _, f := range ix.files {
		if f.path != file {
			continue
		}
		from, to = max(from, 1), min(to, len(f.lines))
		if from > to {
			return nil
		}
		return append([]string(nil), f.lines[from-1:to]...)
	}
	return nil
}

// cut splits a file into pieces at blank lines. A private key block is
// longer than a piece can be, so the blocks are found in the whole file
// first, and no piece that touches one is kept.
func cut(f file) []Piece {
	key := keyLines(f)
	var out []Piece
	start := 0
	flush := func(end int) { // lines[start:end]
		if !slices.Contains(key[start:end], true) {
			if p, ok := piece(f, start, end); ok {
				out = append(out, p)
			}
		}
		start = end
	}
	for i, l := range f.lines {
		n := i - start + 1
		if n >= maxLines || n >= minLines && strings.TrimSpace(l) == "" {
			flush(i + 1)
		}
	}
	if start < len(f.lines) {
		flush(len(f.lines))
	}
	return out
}

func piece(f file, start, end int) (Piece, bool) {
	// Blank lines at either end say nothing and would shift the range.
	for start < end && strings.TrimSpace(f.lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(f.lines[end-1]) == "" {
		end--
	}
	if start == end {
		return Piece{}, false
	}
	var b strings.Builder
	b.WriteString(f.path)
	b.WriteByte('\n')
	content := 0
	literal := literalValues(f.path)
	for _, l := range f.lines[start:end] {
		if opens, closes := keyMarker(l); opens || closes {
			return Piece{}, false
		}
		// The whole line is blanked before it is cut: a cut can take away
		// the quote that ends a value.
		l = blank(strings.TrimRight(l, " \t\r"), literal)
		if len(l) > maxLine {
			l = l[:maxLine]
		}
		content += len(strings.Join(strings.Fields(l), ""))
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if content < minText {
		return Piece{}, false
	}
	text := strings.TrimRight(b.String(), "\n")
	sum := sha256.Sum256([]byte(f.path + "\x00" + strconv.Itoa(start+1) + "\x00" + text))
	return Piece{ID: hex.EncodeToString(sum[:12]), File: f.path, From: start + 1, To: end, Text: text}, true
}

// rankOf orders files: what configures the app and its runtime first, as
// it is small and is what runtime and platform changes are about.
func rankOf(p string) int {
	base := path.Base(p)
	switch {
	case strings.HasPrefix(base, "Dockerfile"), codeNames[base], base == "package.json":
		return 0
	}
	switch path.Ext(base) {
	case ".yml", ".yaml", ".toml", ".cfg", ".ini", ".tf":
		return 0
	}
	return 1
}

var (
	testDirs = map[string]bool{
		"test": true, "tests": true, "__tests__": true, "spec": true, "specs": true, "e2e": true, "cypress": true,
		"__mocks__": true, "mocks": true, "migrations": true, "locale": true, "locales": true, "i18n": true,
		"translations": true, "fixtures": true, "__fixtures__": true, "__snapshots__": true, "snapshots": true,
	}
	testFile  = regexp.MustCompile(`(^test_.*\.py$|_test\.(py|go)$|\.(test|spec)\.[cm]?[jt]sx?$|^conftest\.py$)`)
	generated = []string{"@generated", "do not edit", "auto-generated", "autogenerated", "automatically generated",
		"code generated", "this file was generated", "this file is generated"}
)

// meaningful reports whether a file belongs in the index: the app's own
// code, written by people.
func meaningful(f file) bool {
	dir := path.Dir(f.path)
	for _, seg := range strings.Split(dir, "/") {
		if testDirs[strings.ToLower(seg)] {
			return false
		}
	}
	base := path.Base(f.path)
	if testFile.MatchString(base) || strings.Contains(base, ".min.") {
		return false
	}
	size := 0
	for _, l := range f.lines {
		if len(l) > longLine {
			return false
		}
		size += len(l) + 1
	}
	switch path.Ext(base) {
	case ".json":
		if size > maxJSON {
			return false
		}
	case ".html":
		if size > maxHTML {
			return false
		}
	}
	if len(f.lines) > 0 && size/len(f.lines) > maxMeanLn {
		return false
	}
	for _, l := range f.lines[:min(10, len(f.lines))] {
		low := strings.ToLower(l)
		for _, g := range generated {
			if strings.Contains(low, g) {
				return false
			}
		}
	}
	return true
}

var (
	// Credentials by their shape: payment, cloud, chat and code-host keys,
	// and signed tokens.
	keyShapes = regexp.MustCompile(`\b(?:(?:sk|rk|pk)_(?:live|test)_[0-9A-Za-z]{8,}|AKIA[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|` +
		`github_pat_[A-Za-z0-9_]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{30,}|` +
		`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)
	// A name that says its value is secret, and what joins the value to it.
	secretName = `(?i)((?:api[_-]?key|secret|token|passw(?:or)?d|private[_-]?key|access[_-]?key|credentials?)\w*["']?\s*[:=]\s*)`
	// Its value in quotes, to the closing quote or the end of the line,
	// spaces included.
	quotedSecret = regexp.MustCompile(secretName + `(["'])[^"']{8,}(["']|$)`)
	// Its value without quotes, to whitespace, a quote, a comma or a
	// semicolon.
	bareSecret = regexp.MustCompile(secretName + `([^\s"',;]{8,})`)
	// A password in a URL: scheme://user:password@host.
	urlPassword = regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://[^/\s:@]*:)[^\s@/]+@`)
)

// blank replaces what looks like a credential with [blanked]: keys by their
// shape, passwords in URLs, and values given to a name that says they are
// secret. A value without quotes is blanked only where literal says it is
// one; in code it is an expression, such as the call that reads the secret.
// No pattern finds every secret, so this is a filter, not a guarantee.
func blank(l string, literal bool) string {
	l = keyShapes.ReplaceAllString(l, "[blanked]")
	l = urlPassword.ReplaceAllString(l, "${1}[blanked]@")
	l = quotedSecret.ReplaceAllString(l, "${1}${2}[blanked]${3}")
	if !literal {
		return l
	}
	return bareSecret.ReplaceAllStringFunc(l, func(m string) string {
		mm := bareSecret.FindStringSubmatch(m)
		if strings.HasPrefix(mm[2], "$") {
			return m // a variable that holds the secret, not the secret
		}
		return mm[1] + "[blanked]"
	})
}

// literalValues reports whether a value written without quotes in the file
// is a literal: configuration, scripts and build files.
func literalValues(p string) bool {
	base := path.Base(p)
	switch path.Ext(base) {
	case ".yml", ".yaml", ".ini", ".cfg", ".toml", ".sh":
		return true
	}
	return strings.HasPrefix(base, "Dockerfile") || base == "Makefile" || base == "Procfile"
}

// keyMarker reports whether a line begins or ends a private key block, in
// PEM, OpenSSH or PGP armor. A key written as one escaped string does both.
func keyMarker(l string) (begin, end bool) {
	if !strings.Contains(l, "PRIVATE KEY") {
		return false, false
	}
	return strings.Contains(l, "-----BEGIN"), strings.Contains(l, "-----END")
}

// keyLines marks the lines of f inside a private key block, from its BEGIN
// line to its END line, or to the end of the file when it has none.
func keyLines(f file) []bool {
	in := make([]bool, len(f.lines))
	open := false
	for i, l := range f.lines {
		begin, end := keyMarker(l)
		open = open || begin
		in[i] = open || end
		if end {
			open = false
		}
	}
	return in
}
