package mapper

import (
	"bytes"
	"path"
	"regexp"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

type platformInfo struct{ name, label string }

// platformFiles are the files that show where code is deployed.
var platformFiles = map[string]platformInfo{
	"fly.toml":        {"fly", "Fly.io"},
	"vercel.json":     {"vercel", "Vercel"},
	"netlify.toml":    {"netlify", "Netlify"},
	"render.yaml":     {"render", "Render"},
	"railway.json":    {"railway", "Railway"},
	"railway.toml":    {"railway", "Railway"},
	"Procfile":        {"heroku", "Heroku"},
	"app.yaml":        {"app-engine", "Google App Engine"},
	"wrangler.toml":   {"cloudflare-workers", "Cloudflare Workers"},
	"wrangler.json":   {"cloudflare-workers", "Cloudflare Workers"},
	"wrangler.jsonc":  {"cloudflare-workers", "Cloudflare Workers"},
	"firebase.json":   {"firebase", "Firebase"},
	"serverless.yml":  {"aws-lambda", "AWS Lambda"},
	"serverless.yaml": {"aws-lambda", "AWS Lambda"},
	"template.yaml":   {"aws-lambda", "AWS Lambda"},
	"template.yml":    {"aws-lambda", "AWS Lambda"},
	"amplify.yml":     {"aws-amplify", "AWS Amplify"},
}

var (
	lambdaRuntimeRE    = regexp.MustCompile(`(?i)\bruntime:\s*["']?((?:nodejs|python|java|ruby|dotnet|go|provided)[0-9a-z.]*)`)
	appEngineRuntimeRE = regexp.MustCompile(`^\s*runtime:\s*["']?(python|nodejs|go|java|php|ruby)(\d+)`)
	flyImageRE         = regexp.MustCompile(`^\s*image\s*=\s*["']([^"']+)["']`)
	compatDateRE       = regexp.MustCompile(`compatibility_date"?\s*[=:]\s*"(\d{4}-\d{2}-\d{2})"`)
)

// platform reads a deployment file: the platform itself, plus the runtime,
// image or compatibility date it pins.
func (m *mapping) platform(p string, info platformInfo) {
	f := m.read(p, m.lim.MaxFileSize, false)
	if f == nil {
		return
	}
	switch path.Base(p) {
	case "app.yaml":
		// app.yaml is a common name; only App Engine's has a runtime line.
		if f.find(1, appEngineRuntimeRE.MatchString) == 0 {
			return
		}
	case "template.yaml", "template.yml":
		if !bytes.Contains(f.data, []byte("AWS::Serverless")) {
			return
		}
	}
	it := model.StackItem{Kind: model.ItemKindPlatform, Ecosystem: "platform", Name: info.name, Label: info.label,
		Direct: true, Evidence: []model.Evidence{f.ev(f.firstLine())}}
	for i, line := range f.lines {
		n := i + 1
		switch info.name {
		case "fly":
			if mm := flyImageRE.FindStringSubmatch(line); mm != nil {
				_, version := splitImage(mm[1])
				m.add(imageItem(mm[1], f.ev(n, version, mm[1])))
			}
		case "aws-lambda":
			if mm := lambdaRuntimeRE.FindStringSubmatch(line); mm != nil {
				m.add(runtimeItem("aws-lambda", strings.ToLower(mm[1]), false, f.ev(n, mm[1])))
			}
		case "app-engine":
			if mm := appEngineRuntimeRE.FindStringSubmatch(line); mm != nil {
				m.add(runtimeItem(appEngineRuntime(mm[1]), appEngineVersion(mm[1], mm[2]), false, f.ev(n, mm[1]+mm[2])))
			}
		case "cloudflare-workers":
			if mm := compatDateRE.FindStringSubmatch(line); mm != nil && it.Version == "" {
				it.Version = mm[1]
				it.Evidence = append(it.Evidence, f.ev(n, mm[1]))
			}
		}
	}
	m.add(it)
}

func appEngineRuntime(lang string) string {
	if lang == "nodejs" {
		return "nodejs"
	}
	return lang
}

// appEngineVersion turns App Engine's runtime digits into a version:
// python39 is Python 3.9, go119 is Go 1.19, nodejs16 is Node.js 16.
func appEngineVersion(lang, digits string) string {
	switch lang {
	case "nodejs", "java":
		return digits
	}
	if len(digits) < 2 {
		return digits
	}
	return digits[:1] + "." + digits[1:]
}
