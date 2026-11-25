// Package vuln lists the known vulnerabilities that affect the versions of
// libraries a repo uses. It reads OSV (osv.dev), which gathers the GitHub
// Advisory Database, the Go vulnerability database, PyPA's advisories and
// others, and merges the records that describe the same vulnerability.
package vuln

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/model"
)

// API is OSV's address.
var API = "https://api.osv.dev"

// Package is a library at the version in use.
type Package struct {
	Ecosystem string // OSV's name for it: npm, PyPI, Go...
	Name      string
	Version   string
}

// ecosystems maps a stack item's ecosystem to OSV's.
var ecosystems = map[string]string{
	"npm": "npm", "PyPI": "PyPI", "Go": "Go", "crates.io": "crates.io", "Maven": "Maven", "RubyGems": "RubyGems",
	"NuGet": "NuGet", "Packagist": "Packagist", "Pub": "Pub", "Hex": "Hex",
}

// Ecosystem is OSV's name for a stack item's ecosystem, or "" when OSV does
// not cover it.
func Ecosystem(eco string) string { return ecosystems[eco] }

// ListURL is OSV's page that lists a package's advisories.
func ListURL(p Package) string {
	return "https://osv.dev/list?ecosystem=" + url.QueryEscape(p.Ecosystem) + "&q=" + url.QueryEscape(p.Name)
}

// Advisory is one vulnerability in a package's version in use.
type Advisory struct {
	model.Advisory
	Details string   // verbatim from the database
	Symbols []string // what to search the code for: the functions, methods or options it names
}

// Quote is the advisory's own words to show as the source: its summary, or
// the first sentence of its details.
func (a Advisory) Quote() string {
	if a.Summary != "" {
		return a.Summary
	}
	return firstSentence(a.Details)
}

// Lead is the first paragraph of the advisory's details, cut to max
// characters at a word.
func (a Advisory) Lead(max int) string {
	s := leadParagraph(a.Details)
	if len(s) <= max {
		return s
	}
	cut := strings.LastIndexByte(s[:max], ' ')
	if cut < max/2 {
		cut = max
	}
	return strings.TrimRight(s[:cut], " ,;:") + "…"
}

// Client reads OSV. Records are kept in memory and read again only when
// OSV says they changed.
type Client struct {
	HTTP *http.Client
	Base string // API when empty

	mu    sync.Mutex
	cache map[string]cachedRecord
}

type cachedRecord struct {
	modified string // as the query that listed it said
	rec      record
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimSuffix(c.Base, "/")
	}
	return API
}

// Advisories lists the advisories that affect each package, in the order
// given, merged across the databases that describe the same vulnerability.
func (c *Client) Advisories(ctx context.Context, pkgs []Package) ([][]Advisory, error) {
	ids, err := c.query(ctx, pkgs)
	if err != nil {
		return nil, err
	}
	out := make([][]Advisory, len(pkgs))
	for i, p := range pkgs {
		var recs []record
		for _, h := range ids[i] {
			r, err := c.record(ctx, h)
			if err != nil {
				return nil, err
			}
			if r.Withdrawn == "" {
				recs = append(recs, r)
			}
		}
		out[i] = merge(p, recs)
	}
	return out, nil
}

type hit struct {
	ID       string `json:"id"`
	Modified string `json:"modified"`
}

// query asks which vulnerabilities affect each package, following OSV's
// pages when a package has more than one page of them.
func (c *Client) query(ctx context.Context, pkgs []Package) ([][]hit, error) {
	type q struct {
		Package struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"package"`
		Version   string `json:"version"`
		PageToken string `json:"page_token,omitempty"`
	}
	out := make([][]hit, len(pkgs))
	pending := make([]int, len(pkgs))
	tokens := make([]string, len(pkgs))
	for i := range pkgs {
		pending[i] = i
	}
	for round := 0; len(pending) > 0; round++ {
		if round == 20 {
			return nil, fmt.Errorf("osv: too many pages")
		}
		var body struct {
			Queries []q `json:"queries"`
		}
		for _, i := range pending {
			var x q
			x.Package.Ecosystem, x.Package.Name, x.Version, x.PageToken = pkgs[i].Ecosystem, pkgs[i].Name, pkgs[i].Version, tokens[i]
			body.Queries = append(body.Queries, x)
		}
		var resp struct {
			Results []struct {
				Vulns         []hit  `json:"vulns"`
				NextPageToken string `json:"next_page_token"`
			} `json:"results"`
		}
		if err := c.call(ctx, http.MethodPost, "/v1/querybatch", body, &resp); err != nil {
			return nil, err
		}
		if len(resp.Results) != len(pending) {
			return nil, fmt.Errorf("osv: %d results for %d queries", len(resp.Results), len(pending))
		}
		var next []int
		for k, i := range pending {
			out[i] = append(out[i], resp.Results[k].Vulns...)
			if t := resp.Results[k].NextPageToken; t != "" {
				tokens[i] = t
				next = append(next, i)
			}
		}
		pending = next
	}
	return out, nil
}

// record reads one vulnerability, from memory unless it changed since.
func (c *Client) record(ctx context.Context, h hit) (record, error) {
	c.mu.Lock()
	cr, ok := c.cache[h.ID]
	c.mu.Unlock()
	if ok && cr.modified == h.Modified {
		return cr.rec, nil
	}
	var r record
	if err := c.call(ctx, http.MethodGet, "/v1/vulns/"+url.PathEscape(h.ID), nil, &r); err != nil {
		return record{}, err
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cachedRecord{}
	}
	c.cache[h.ID] = cachedRecord{modified: h.Modified, rec: r}
	c.mu.Unlock()
	return r, nil
}

// call makes one request, retrying rate limits and server errors.
func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var payload []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		payload = b
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	var last error
	for attempt := range 4 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * backoff):
			}
		}
		actx, cancel := context.WithTimeout(ctx, 60*time.Second)
		req, err := http.NewRequestWithContext(actx, method, c.base()+path, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return err
		}
		if in != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := hc.Do(req)
		if err != nil {
			cancel()
			last = fmt.Errorf("osv %s: %w", path, err)
			if ctx.Err() != nil {
				return last
			}
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		cancel()
		switch {
		case err != nil:
			last = fmt.Errorf("osv %s: %w", path, err)
			continue
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			last = fmt.Errorf("osv %s: HTTP %d", path, resp.StatusCode)
			continue
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("osv %s: HTTP %d", path, resp.StatusCode)
		}
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("osv %s: %w", path, err)
		}
		return nil
	}
	return last
}

var backoff = 500 * time.Millisecond

// record is the part of an OSV record Omnidelta reads.
type record struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary"`
	Details   string   `json:"details"`
	Aliases   []string `json:"aliases"`
	Modified  string   `json:"modified"`
	Published string   `json:"published"`
	Withdrawn string   `json:"withdrawn"`
	Affected  []struct {
		Package struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Type   string              `json:"type"`
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
		EcosystemSpecific json.RawMessage `json:"ecosystem_specific"`
	} `json:"affected"`
	DatabaseSpecific json.RawMessage `json:"database_specific"`
}

// severity is the rating the record's database gives, if any.
func (r record) severity() model.Severity {
	var db struct {
		Severity any `json:"severity"`
	}
	if json.Unmarshal(r.DatabaseSpecific, &db) != nil {
		return ""
	}
	s, _ := db.Severity.(string)
	switch strings.ToUpper(s) {
	case "LOW":
		return model.SeverityLow
	case "MODERATE", "MEDIUM":
		return model.SeverityMedium
	case "HIGH":
		return model.SeverityHigh
	case "CRITICAL":
		return model.SeverityCritical
	}
	return ""
}

func (r record) affects(p Package) bool {
	for _, a := range r.Affected {
		if samePackage(a.Package.Ecosystem, a.Package.Name, p) {
			return true
		}
	}
	return false
}

func samePackage(eco, name string, p Package) bool {
	if !strings.EqualFold(eco, p.Ecosystem) {
		return false
	}
	if p.Ecosystem == "PyPI" {
		return pep503(name) == pep503(p.Name)
	}
	return name == p.Name
}

var pep503RE = regexp.MustCompile(`[-_.]+`)

func pep503(s string) string { return pep503RE.ReplaceAllString(strings.ToLower(s), "-") }

// fixed is the first version after the one in use that fixes the record,
// or "" when no fix is known.
func (r record) fixed(p Package) string {
	cur, curOK := fetch.ParseVersion(p.Version)
	best, bestV := "", fetch.Version{}
	for _, a := range r.Affected {
		if !samePackage(a.Package.Ecosystem, a.Package.Name, p) {
			continue
		}
		for _, rg := range a.Ranges {
			if rg.Type != "ECOSYSTEM" && rg.Type != "SEMVER" {
				continue
			}
			for _, e := range rg.Events {
				f := e["fixed"]
				v, ok := fetch.ParseVersion(f)
				if f == "" || !ok || curOK && !cur.Less(v) {
					continue
				}
				if best == "" || v.Less(bestV) {
					best, bestV = f, v
				}
			}
		}
	}
	return best
}

// goSymbols are the exported functions and methods a Go record says the
// vulnerability lives in, as code calls them: package.Function, or the
// method's name when it is distinctive.
func (r record) goSymbols(p Package) []string {
	var out []string
	for _, a := range r.Affected {
		if !samePackage(a.Package.Ecosystem, a.Package.Name, p) || len(a.EcosystemSpecific) == 0 {
			continue
		}
		var es struct {
			Imports []struct {
				Path    string   `json:"path"`
				Symbols []string `json:"symbols"`
			} `json:"imports"`
		}
		if json.Unmarshal(a.EcosystemSpecific, &es) != nil {
			continue
		}
		for _, im := range es.Imports {
			pkg := goPackageName(im.Path)
			for _, s := range im.Symbols {
				typ, method, isMethod := strings.Cut(s, ".")
				switch {
				case !isMethod && exported(s):
					out = append(out, pkg+"."+s)
				case isMethod && exported(typ) && exported(method) && humps(method) >= 2:
					out = append(out, method)
				}
			}
		}
	}
	return out
}

// goPackageName is the name code uses for an import path: its last
// element, without a major version suffix.
func goPackageName(path string) string {
	parts := strings.Split(path, "/")
	name := parts[len(parts)-1]
	if len(parts) > 1 && majorRE.MatchString(name) {
		name = parts[len(parts)-2]
	}
	if i := strings.Index(name, ".v"); i > 0 { // gopkg.in/yaml.v2
		name = name[:i]
	}
	return strings.TrimPrefix(name, "go-")
}

var majorRE = regexp.MustCompile(`^v\d+$`)

func exported(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

func humps(s string) int {
	n := 0
	for i, r := range s {
		if r >= 'A' && r <= 'Z' && (i == 0 || s[i-1] < 'A' || s[i-1] > 'Z') {
			n++
		}
	}
	return n
}

// merge joins the records that describe the same vulnerability, under the
// ids they give each other, and orders the result most severe first.
func merge(p Package, recs []record) []Advisory {
	byID := map[string]int{}
	for i, r := range recs {
		byID[r.ID] = i
	}
	parent := make([]int, len(recs))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for i, r := range recs {
		for _, a := range r.Aliases {
			if j, ok := byID[a]; ok {
				parent[find(j)] = find(i)
			}
		}
	}
	groups := map[int][]record{}
	var roots []int
	for i, r := range recs {
		if !r.affects(p) {
			continue
		}
		root := find(i)
		if _, ok := groups[root]; !ok {
			roots = append(roots, root)
		}
		groups[root] = append(groups[root], r)
	}
	var out []Advisory
	for _, root := range roots {
		out = append(out, advisory(p, groups[root]))
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := model.SeverityRank(out[i].Severity), model.SeverityRank(out[j].Severity)
		if si != sj {
			return si > sj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// idRank prefers GitHub's advisory ids, which carry a severity and a
// summary, then the ecosystems' own.
func idRank(id string) int {
	switch {
	case strings.HasPrefix(id, "GHSA-"):
		return 0
	case strings.HasPrefix(id, "GO-"):
		return 1
	case strings.HasPrefix(id, "PYSEC-"):
		return 2
	case strings.HasPrefix(id, "CVE-"):
		return 4
	}
	return 3
}

func advisory(p Package, group []record) Advisory {
	sort.SliceStable(group, func(i, j int) bool { return idRank(group[i].ID) < idRank(group[j].ID) })
	main := group[0]
	a := Advisory{Advisory: model.Advisory{ID: main.ID, URL: "https://osv.dev/vulnerability/" + main.ID}}
	seen := map[string]bool{main.ID: true}
	var aliases []string
	for _, r := range group {
		for _, id := range append([]string{r.ID}, r.Aliases...) {
			if !seen[id] {
				seen[id] = true
				aliases = append(aliases, id)
			}
		}
		if a.Summary == "" {
			a.Summary = strings.TrimSpace(r.Summary)
		}
		if a.Details == "" {
			a.Details = strings.TrimSpace(r.Details)
		}
		if a.Severity == "" {
			a.Severity = r.severity()
		}
		if a.Fixed == "" {
			a.Fixed = r.fixed(p)
		}
		if a.Published == "" && len(r.Published) >= 10 {
			a.Published = r.Published[:10]
		}
	}
	sort.SliceStable(aliases, func(i, j int) bool { return idRank(aliases[i]) == 4 && idRank(aliases[j]) != 4 })
	a.Aliases = aliases

	var syms []string
	for _, r := range group {
		syms = append(syms, r.goSymbols(p)...)
	}
	if len(syms) == 0 {
		syms = textSymbols(p, a.Summary, a.Details)
	}
	a.Symbols = dedupe(syms, maxSymbols)
	return a
}

const maxSymbols = 8

func dedupe(s []string, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if x != "" && !seen[x] && len(out) < max {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

var sentenceEnd = regexp.MustCompile(`[.!?](\s|$)`)

func firstSentence(s string) string {
	s = strings.TrimSpace(leadParagraph(s))
	if loc := sentenceEnd.FindStringIndex(s); loc != nil {
		return strings.TrimSpace(s[:loc[0]+1])
	}
	return s
}

// leadParagraph is the first paragraph of prose in an advisory's details,
// past any headings and code.
func leadParagraph(s string) string {
	s = fencedRE.ReplaceAllString(s, "\n\n")
	for _, p := range strings.Split(s, "\n\n") {
		var lines []string
		for _, l := range strings.Split(p, "\n") {
			if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
				lines = append(lines, t)
			}
		}
		if len(lines) > 0 {
			return strings.Join(lines, " ")
		}
	}
	return ""
}

var fencedRE = regexp.MustCompile("(?s)```.*?(```|$)")

var (
	backtickRE = regexp.MustCompile("`([^`\n]{2,60})`")
	callRE     = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\(\)`)
	codeWordRE = regexp.MustCompile(`\b(_?\.?[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+|[a-z]+[A-Z][A-Za-z0-9]*|[A-Z][a-z0-9]+[A-Z][A-Za-z0-9]*|[a-z][a-z0-9]*_[a-z0-9_]+|[A-Z][A-Z0-9]*_[A-Z0-9_]+)\b`)
	roleRE     = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]{2,})\s+(?:function|method|filter|option|parameter|property|helper)s?\b`)
	identRE    = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]*(?:=[A-Za-z0-9_]+)?$`)
)

// textSymbols finds what an advisory without a symbol list names as code:
// words in backticks, calls such as safe_join(), identifiers such as
// mergeConfig or extract_zipped_paths, and "the template function". Only
// the summary and the first paragraph of the details are read: later
// paragraphs hold examples that name everything.
func textSymbols(p Package, summary, details string) []string {
	text := summary + "\n" + leadParagraph(details)
	self := strings.ToLower(p.Name)
	alias := importName(p)
	var found []string
	add := func(s string) {
		s = strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(s), "()"), ".")
		low := strings.ToLower(s)
		if len(s) < 3 || notSymbol[low] || low == self || strings.EqualFold(s, alias) || !identRE.MatchString(s) ||
			looksLikeFile(s) || builtin(s) || acronym(s) || runOn(s) {
			return
		}
		// A bare word the advisory marks as code is searched for as
		// the library's own first: _.template before template.
		if !strings.ContainsAny(s, ".=") && alias != "" {
			found = append(found, alias+"."+s)
		}
		found = append(found, s)
	}
	for _, m := range backtickRE.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range callRE.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range roleRE.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range codeWordRE.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	return dedupe(found, maxSymbols)
}

// importName is what code usually calls the library: lodash is _, a
// Python distribution its module name, an npm package its name.
func importName(p Package) string {
	switch p.Ecosystem {
	case "npm":
		switch p.Name {
		case "lodash", "lodash-es", "underscore":
			return "_"
		}
		if identRE.MatchString(p.Name) && !strings.ContainsAny(p.Name, ".$") {
			return p.Name
		}
	case "PyPI":
		return strings.ReplaceAll(strings.ToLower(p.Name), "-", "_")
	}
	return ""
}

// builtin reports whether s belongs to the language rather than the
// library, such as JSON.parse or Object.prototype: code that uses it says
// nothing about the library.
func builtin(s string) bool {
	first, _, dotted := strings.Cut(s, ".")
	return dotted && builtins[first]
}

var builtins = map[string]bool{
	"Object": true, "JSON": true, "Symbol": true, "Array": true, "String": true, "Number": true, "Math": true, "Promise": true,
	"Reflect": true, "document": true, "window": true, "globalThis": true, "console": true, "process": true, "Buffer": true,
	"str": true, "os": true, "sys": true, "dict": true, "list": true, "re": true, "json": true, "http": true, "https": true,
}

// acronym reports whether s is a word in capitals, such as CON or DoS's
// kin, rather than a constant such as NO_PROXY.
func acronym(s string) bool {
	if strings.ContainsAny(s, "_.=") {
		return false
	}
	lower := 0
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			lower++
		}
	}
	return lower <= 1
}

// runOn reports whether s is two sentences run together, such as
// "incomplete.When".
func runOn(s string) bool {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return false
	}
	return sentenceStarts[s[i+1:]]
}

var sentenceStarts = map[string]bool{
	"When": true, "The": true, "This": true, "That": true, "If": true, "In": true, "It": true, "An": true, "As": true,
	"For": true, "However": true, "Note": true, "See": true, "Also": true, "These": true, "There": true, "To": true,
}

func looksLikeFile(s string) bool {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return false
	}
	switch strings.ToLower(s[i+1:]) {
	case "js", "ts", "py", "json", "md", "txt", "html", "yaml", "yml", "toml", "cfg", "com", "org", "io", "net", "dev", "so", "h",
		"gov", "edu", "ai", "app", "co":
		return true
	}
	return false
}

// notSymbol holds words that look like code in an advisory but name
// products, attacks or ordinary things, or are too common to search for.
var notSymbol = map[string]bool{
	"javascript": true, "typescript": true, "github": true, "gitlab": true, "pypi": true, "nodejs": true, "node.js": true,
	"redos": true, "openssl": true, "websocket": true, "websockets": true, "macos": true, "ipv4": true, "ipv6": true,
	"function": true, "functions": true, "method": true, "methods": true, "filter": true, "filters": true, "option": true,
	"options": true, "parameter": true, "parameters": true, "property": true, "properties": true, "helper": true,
	"utility": true, "format": true, "merge": true, "parse": true, "parser": true, "load": true, "read": true, "write": true,
	"open": true, "close": true, "send": true, "call": true, "data": true, "file": true, "files": true, "path": true,
	"name": true, "names": true, "user": true, "users": true, "key": true, "keys": true, "type": true, "types": true,
	"list": true, "text": true, "html": true, "json": true, "url": true, "urls": true, "form": true, "forms": true,
	"this": true, "that": true, "these": true, "those": true, "which": true, "affected": true, "vulnerable": true,
	"malicious": true, "crafted": true, "custom": true, "certain": true, "specific": true, "following": true,
	"same": true, "other": true, "default": true, "session": true, "config": true, "request": true, "response": true,
	"header": true, "headers": true, "cookie": true, "cookies": true, "true": true, "false": true, "null": true,
	"none": true, "e.g": true, "i.e": true, "the": true, "any": true, "all": true, "its": true, "and": true, "for": true, "with": true,
	"prototype": true, "object": true, "string": true, "input": true, "value": true, "values": true, "error": true,
	"errors": true, "client": true, "server": true, "proxy": true, "token": true, "tokens": true, "query": true,
	"dos": true, "own": true, "typeerror": true, "rangeerror": true, "syntaxerror": true, "variable": true,
	"variables": true, "delete": true, "encode": true, "decode": true, "key=value": true, "hasownproperty": true,
	"encodeuricomponent": true, "decodeuricomponent": true, "formdata": true, "localhost": true,
}
