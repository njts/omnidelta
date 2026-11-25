package fix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/fetch"
	"github.com/njts/omnidelta/internal/model"
)

// target names the version an upgrade should go to, when that can be told:
// for a PyPI package, the newest release in the major version the change
// was announced in that still supports the Python version the repo uses.
func (s *Service) target(ctx context.Context, card model.Card, items []model.StackItem) string {
	eco, name, ok := strings.Cut(card.Dependency, ":")
	if !ok || eco != "PyPI" || s.HTTP == nil {
		return ""
	}
	python := ""
	for _, it := range items {
		if it.Kind == model.ItemKindRuntime && it.Name == "python" && it.Version != "" {
			python = it.Version
			break
		}
	}
	major := -1
	if v, ok := fetch.ParseVersion(announcedVersion(card)); ok {
		major = v.Major
	}
	v, err := pypiNewest(ctx, s.HTTP, name, major, python)
	if err != nil || v == "" {
		return ""
	}
	where := ""
	if python != "" {
		where = " for Python " + python
	}
	return fmt.Sprintf("%s==%s, the newest release%s", name, v, where)
}

// announcedVersion is the version in the card's source address, such as
// 1.0.0 in .../releases/tag/v1.0.0, or in an upgrade card's title.
func announcedVersion(card model.Card) string {
	if i := strings.LastIndex(card.SourceURL, "/tag/"); i >= 0 {
		return strings.TrimPrefix(card.SourceURL[i+len("/tag/"):], "v")
	}
	if i := strings.LastIndex(card.Title, " to "); i >= 0 {
		v, _, _ := strings.Cut(card.Title[i+4:], ":")
		return strings.TrimSpace(v)
	}
	return ""
}

// pypiNewest returns the newest stable, unyanked release of a package in
// the given major version (any, when negative) whose Requires-Python admits
// python.
func pypiNewest(ctx context.Context, client *http.Client, name string, major int, python string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://pypi.org/pypi/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("pypi %s: HTTP %d", name, resp.StatusCode)
	}
	var doc struct {
		Releases map[string][]struct {
			RequiresPython *string `json:"requires_python"`
			Yanked         bool    `json:"yanked"`
		} `json:"releases"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&doc); err != nil {
		return "", err
	}
	best, bestV := "", fetch.Version{}
	for v, files := range doc.Releases {
		pv, ok := fetch.ParseVersion(v)
		if !ok || pv.Pre || len(files) == 0 || files[0].Yanked || (major >= 0 && pv.Major != major) {
			continue
		}
		if python != "" && files[0].RequiresPython != nil && !Admits(*files[0].RequiresPython, python) {
			continue
		}
		if best == "" || bestV.Less(pv) {
			best, bestV = v, pv
		}
	}
	return best, nil
}

// Admits reports whether a Requires-Python specifier such as ">=3.8, <4"
// admits a Python version such as "3.8". Clauses it cannot read admit.
func Admits(spec, python string) bool {
	pv := pyVersion(python)
	for _, clause := range strings.Split(spec, ",") {
		clause = strings.TrimSpace(clause)
		op := ""
		for _, o := range []string{">=", "<=", "==", "!=", "~=", ">", "<"} {
			if strings.HasPrefix(clause, o) {
				op = o
				break
			}
		}
		if op == "" {
			continue
		}
		want := strings.TrimSpace(strings.TrimPrefix(clause, op))
		wild := strings.HasSuffix(want, ".*")
		wv := pyVersion(strings.TrimSuffix(want, ".*"))
		c := compare(pv, wv, len(wv))
		ok := true
		switch op {
		case ">=":
			ok = c >= 0
		case ">":
			ok = c > 0
		case "<=":
			ok = c <= 0
		case "<":
			ok = c < 0
		case "==":
			ok = c == 0 || !wild && compare(pv, wv, max(len(pv), len(wv))) == 0
		case "!=":
			ok = c != 0
		case "~=":
			ok = c >= 0 && compare(pv, wv, max(len(wv)-1, 1)) == 0
		}
		if !ok {
			return false
		}
	}
	return true
}

func pyVersion(s string) []int {
	var out []int
	for _, p := range strings.Split(strings.TrimSpace(s), ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// compare compares the first n parts of two versions, missing parts as zero.
func compare(a, b []int, n int) int {
	for i := 0; i < n; i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
