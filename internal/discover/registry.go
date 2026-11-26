package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/module"
)

// getJSON fetches a registry document into out. Registries are public, so
// no credential is sent; bodies are capped.
func (f *Finder) getJSON(ctx context.Context, u string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// npmLinks reads the latest version's package.json from the npm registry.
func (f *Finder) npmLinks(ctx context.Context, name string) map[string]string {
	var doc struct {
		Homepage   string          `json:"homepage"`
		Repository json.RawMessage `json:"repository"`
	}
	if err := f.getJSON(ctx, f.NPM+"/"+npmPath(name)+"/latest", &doc); err != nil {
		return map[string]string{}
	}
	links := map[string]string{}
	if doc.Homepage != "" {
		links["homepage"] = doc.Homepage
	}
	var repo struct {
		URL string `json:"url"`
	}
	var s string
	if json.Unmarshal(doc.Repository, &s) == nil && s != "" {
		links["repository"] = s
	} else if json.Unmarshal(doc.Repository, &repo) == nil && repo.URL != "" {
		links["repository"] = repo.URL
	}
	return links
}

// npmPath escapes a package name for the registry, keeping a scope's slash.
func npmPath(name string) string {
	if scope, pkg, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(scope, "@") {
		return url.PathEscape(scope) + "/" + url.PathEscape(pkg)
	}
	return url.PathEscape(name)
}

// pypiLinks reads a release's project URLs from PyPI.
func (f *Finder) pypiLinks(ctx context.Context, name, version string) map[string]string {
	var doc struct {
		Info struct {
			HomePage    string            `json:"home_page"`
			ProjectURLs map[string]string `json:"project_urls"`
		} `json:"info"`
	}
	u := f.PyPI + "/pypi/" + url.PathEscape(name) + "/json"
	if version != "" {
		u = f.PyPI + "/pypi/" + url.PathEscape(name) + "/" + url.PathEscape(version) + "/json"
	}
	if err := f.getJSON(ctx, u, &doc); err != nil {
		if version == "" || f.getJSON(ctx, f.PyPI+"/pypi/"+url.PathEscape(name)+"/json", &doc) != nil {
			return map[string]string{}
		}
	}
	links := map[string]string{}
	for label, u := range doc.Info.ProjectURLs {
		if u != "" {
			links[label] = u
		}
	}
	if doc.Info.HomePage != "" {
		links["homepage"] = doc.Info.HomePage
	}
	return links
}

// goRepos maps module path prefixes that are not on github.com to the
// GitHub repos they are developed in.
var goRepos = []struct{ prefix, repo string }{
	{"google.golang.org/grpc", "grpc/grpc-go"},
	{"google.golang.org/protobuf", "protocolbuffers/protobuf-go"},
	{"google.golang.org/api", "googleapis/google-api-go-client"},
	{"cloud.google.com/go", "googleapis/google-cloud-go"},
	{"go.opentelemetry.io/otel", "open-telemetry/opentelemetry-go"},
	{"go.etcd.io/bbolt", "etcd-io/bbolt"},
	{"modernc.org/sqlite", ""}, // developed on GitLab
}

var gopkgRE = regexp.MustCompile(`^gopkg\.in/(?:([A-Za-z0-9_-]+)/)?([A-Za-z0-9_.-]+)\.v\d+`)

// goLinks names the GitHub repo a Go module is developed in.
func (f *Finder) goLinks(ctx context.Context, module string) map[string]string {
	if repo := goRepo(module); repo != "" {
		return map[string]string{"repository": "https://github.com/" + repo}
	}
	if repo := f.goGetRepo(ctx, module); repo != "" {
		return map[string]string{"repository": "https://github.com/" + repo}
	}
	return map[string]string{}
}

// goRepo maps a module path to a GitHub owner/repo without asking the
// network, or returns "".
func goRepo(module string) string {
	parts := strings.Split(module, "/")
	switch {
	case parts[0] == "github.com" && len(parts) >= 3:
		return parts[1] + "/" + parts[2]
	case parts[0] == "golang.org" && len(parts) >= 3 && parts[1] == "x":
		return "golang/" + parts[2]
	case parts[0] == "go.uber.org" && len(parts) >= 2:
		return "uber-go/" + parts[1]
	case parts[0] == "k8s.io" && len(parts) >= 2:
		return "kubernetes/" + parts[1]
	case parts[0] == "gopkg.in":
		if mm := gopkgRE.FindStringSubmatch(module); mm != nil {
			if mm[1] != "" {
				return mm[1] + "/" + mm[2]
			}
			return "go-" + mm[2] + "/" + mm[2]
		}
	}
	for _, r := range goRepos {
		if module == r.prefix || strings.HasPrefix(module, r.prefix+"/") {
			return r.repo
		}
	}
	return ""
}

var goImportRE = regexp.MustCompile(`<meta\s+name=["']go-import["']\s+content=["']([^"']+)["']`)

// goGetRepo asks a vanity import path where its code lives, as the go
// command does, and returns the GitHub repo if it is one. The path comes
// from a repo's go.mod as written, so only a valid module path is asked.
func (f *Finder) goGetRepo(ctx context.Context, mod string) string {
	if module.CheckPath(mod) != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+mod+"?go-get=1", nil)
	if err != nil {
		return ""
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	for _, mm := range goImportRE.FindAllStringSubmatch(string(body), -1) {
		fields := strings.Fields(mm[1])
		if len(fields) == 3 && (mod == fields[0] || strings.HasPrefix(mod, fields[0]+"/")) {
			if owner, repo, ok := githubRepo(fields[2]); ok {
				return owner + "/" + repo
			}
		}
	}
	return ""
}
