package vuln

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/njts/omnidelta/internal/model"
)

// fakeOSV answers querybatch from a table of ids per package and serves
// records from testdata, counting what it was asked.
type fakeOSV struct {
	ids      map[string][]string // ecosystem/name → ids
	pageSize int                 // more ids than this come in pages
	mu       sync.Mutex
	queries  int
	reads    map[string]int
}

func (f *fakeOSV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := strings.CutPrefix(r.URL.Path, "/v1/vulns/"); ok {
		f.reads[id]++
		http.ServeFile(w, r, filepath.Join("testdata", id+".json"))
		return
	}
	f.queries++
	var body struct {
		Queries []struct {
			Package   struct{ Ecosystem, Name string }
			Version   string
			PageToken string `json:"page_token"`
		}
	}
	json.NewDecoder(r.Body).Decode(&body)
	type result struct {
		Vulns         []hit  `json:"vulns,omitempty"`
		NextPageToken string `json:"next_page_token,omitempty"`
	}
	var out struct {
		Results []result `json:"results"`
	}
	for _, q := range body.Queries {
		ids := f.ids[q.Package.Ecosystem+"/"+q.Package.Name]
		start := 0
		if q.PageToken != "" {
			start = len(q.PageToken)
		}
		end := len(ids)
		res := result{}
		if f.pageSize > 0 && end-start > f.pageSize {
			end = start + f.pageSize
			res.NextPageToken = strings.Repeat("p", end)
		}
		for _, id := range ids[start:end] {
			res.Vulns = append(res.Vulns, hit{ID: id, Modified: "2026-01-01T00:00:00Z"})
		}
		out.Results = append(out.Results, res)
	}
	json.NewEncoder(w).Encode(out)
}

func TestAdvisoriesMergeTwinRecordsAndFindWhatToSearchFor(t *testing.T) {
	f := &fakeOSV{reads: map[string]int{}, pageSize: 1, ids: map[string][]string{
		"npm/lodash":                      {"GHSA-xxjr-mmjv-4gpg", "GHSA-35jh-r3h4-6jhm"},
		"PyPI/requests":                   {"GHSA-9wx4-h78v-vm56", "PYSEC-2026-1873"},
		"Go/github.com/golang-jwt/jwt/v4": {"GO-2024-3250", "GHSA-29wx-vh33-7x7r"},
		"Go/golang.org/x/text":            {"GHSA-69ch-w2m2-3vjp", "GO-2022-1059"},
		"PyPI/Flask":                      {"GHSA-m2qf-hxjv-5gpq", "PYSEC-2023-62"},
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := &Client{Base: srv.URL}
	pkgs := []Package{
		{"npm", "lodash", "4.17.20"}, {"PyPI", "requests", "2.31.0"}, {"Go", "github.com/golang-jwt/jwt/v4", "v4.4.1"},
		{"Go", "golang.org/x/text", "v0.3.7"}, {"PyPI", "Flask", "2.2.2"}, {"npm", "left-pad", "1.3.0"},
	}
	res, err := c.Advisories(context.Background(), pkgs)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		id       string
		aliases  []string
		severity model.Severity
		fixed    string
		symbols  []string
		quote    string
	}
	for i, ws := range [][]want{
		{ // most severe first
			{"GHSA-35jh-r3h4-6jhm", []string{"CVE-2021-23337"}, model.SeverityHigh, "4.17.21", []string{"_.template", "template"}, "Command Injection in lodash"},
			{"GHSA-xxjr-mmjv-4gpg", []string{"CVE-2025-13465"}, model.SeverityMedium, "4.17.23", []string{"_.unset", "_.omit", "_.pullAt"}, ""},
		},
		{{"GHSA-9wx4-h78v-vm56", []string{"CVE-2024-35195", "PYSEC-2026-1873"}, model.SeverityMedium, "2.32.0",
			[]string{"requests.Session", "verify=False", "verify=True"}, ""}},
		{{"GHSA-29wx-vh33-7x7r", []string{"CVE-2024-51744", "GO-2024-3250"}, model.SeverityLow, "4.5.1",
			[]string{"jwt.Parse", "jwt.ParseWithClaims", "ParseWithClaims"}, ""}},
		{{"GHSA-69ch-w2m2-3vjp", []string{"CVE-2022-32149", "GO-2022-1059"}, model.SeverityHigh, "0.3.8",
			[]string{"language.MatchStrings", "language.ParseAcceptLanguage"}, ""}},
		// The fix in the branch in use, 2.2.5, not 2.3.2.
		{{"GHSA-m2qf-hxjv-5gpq", []string{"CVE-2023-30861", "PYSEC-2023-62"}, model.SeverityHigh, "2.2.5", nil, ""}},
		nil,
	} {
		got := res[i]
		if len(got) != len(ws) {
			t.Errorf("%s: %d advisories, want %d", pkgs[i].Name, len(got), len(ws))
			continue
		}
		for k, w := range ws {
			a := got[k]
			if a.ID != w.id || !reflect.DeepEqual(a.Aliases, w.aliases) || a.Severity != w.severity || a.Fixed != w.fixed ||
				!reflect.DeepEqual(a.Symbols, w.symbols) || a.URL != "https://osv.dev/vulnerability/"+w.id {
				t.Errorf("%s: advisory %d = %s %v %s fixed %s symbols %q", pkgs[i].Name, k, a.ID, a.Aliases, a.Severity, a.Fixed, a.Symbols)
			}
			if w.quote != "" && a.Quote() != w.quote {
				t.Errorf("%s: quote = %q", w.id, a.Quote())
			}
		}
	}
	// Every package's ids came in pages of one: two rounds of queries.
	if f.queries != 2 {
		t.Errorf("queries = %d, want 2", f.queries)
	}
	// Records that did not change are not read again.
	if _, err := c.Advisories(context.Background(), pkgs[:1]); err != nil {
		t.Fatal(err)
	}
	if f.reads["GHSA-35jh-r3h4-6jhm"] != 1 {
		t.Errorf("GHSA-35jh-r3h4-6jhm read %d times", f.reads["GHSA-35jh-r3h4-6jhm"])
	}
}

func TestQuotesAreTheRecordsOwnWords(t *testing.T) {
	b, _ := os.ReadFile(filepath.Join("testdata", "PYSEC-2023-62.json"))
	var r record
	json.Unmarshal(b, &r)
	a := merge(Package{"PyPI", "flask", "2.2.2"}, []record{r})[0]
	// PyPA's record has no summary: the quote is the first sentence of
	// its details, which the record contains verbatim.
	if a.Summary != "" || a.Quote() == "" || !strings.Contains(r.Details, a.Quote()) || strings.Count(a.Quote(), ". ") > 0 {
		t.Errorf("quote = %q", a.Quote())
	}
	if lead := a.Lead(80); len(lead) > 84 || !strings.HasSuffix(lead, "…") {
		t.Errorf("lead = %q", lead)
	}
}

func TestTextSymbols(t *testing.T) {
	for _, tt := range []struct {
		pkg              Package
		summary, details string
		want             []string
	}{
		{Package{"npm", "lodash", ""}, "Command Injection in lodash", "`lodash` versions prior to 4.17.21 are vulnerable to Command Injection via the template function.",
			[]string{"_.template", "template"}},
		{Package{"PyPI", "jinja2", ""}, "Jinja vulnerable to HTML attribute injection when passing user input as keys to xmlattr filter", "",
			[]string{"jinja2.xmlattr", "xmlattr"}},
		{Package{"PyPI", "werkzeug", ""}, " Werkzeug safe_join() allows Windows special device names", "",
			[]string{"werkzeug.safe_join", "safe_join"}},
		{Package{"npm", "axios", ""}, "Axios: unbounded recursion in toFormData causes DoS via deeply nested request data",
			"### Summary\n\n`toFormData` recurses without a limit, so a `RangeError` is thrown. See https://nvd.nist.gov/x.\n\n```js\naxios.post(url, JSON.parse(body))\n```",
			[]string{"axios.toFormData", "toFormData"}},
		{Package{"npm", "axios", ""}, "Axios: Prototype Pollution Gadgets", "Pollution of `Object.prototype` reaches the request.When this happens, NO_PROXY is ignored.",
			[]string{"axios.NO_PROXY", "NO_PROXY"}},
		{Package{"PyPI", "flask", ""}, "Flask session does not add `Vary: Cookie` header when accessed in some ways", "", nil},
	} {
		if got := textSymbols(tt.pkg, tt.summary, tt.details); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s %q: symbols %q, want %q", tt.pkg.Name, tt.summary, got, tt.want)
		}
	}
}

func TestGoPackageName(t *testing.T) {
	for path, want := range map[string]string{
		"github.com/golang-jwt/jwt/v4": "jwt", "gopkg.in/yaml.v2": "yaml", "golang.org/x/text/language": "language",
		"github.com/go-chi/chi/v5": "chi", "net/http": "http",
	} {
		if got := goPackageName(path); got != want {
			t.Errorf("goPackageName(%q) = %q, want %q", path, got, want)
		}
	}
}
