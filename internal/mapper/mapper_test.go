package mapper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/workspace"
)

// summary is one line per item: kind, ecosystem, name and version, then the
// constraint, flags and every evidence location.
func summary(it model.StackItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s %s", it.Kind, it.Ecosystem, it.Name, it.Version)
	if it.Constraint != "" {
		fmt.Fprintf(&b, " (%s)", it.Constraint)
	}
	if !it.Direct {
		b.WriteString(" indirect")
	}
	if it.Dev {
		b.WriteString(" dev")
	}
	locs := make([]string, len(it.Evidence))
	for i, e := range it.Evidence {
		locs[i] = e.Location()
	}
	fmt.Fprintf(&b, " @ %s", strings.Join(locs, ", "))
	return b.String()
}

func mapFiles(t *testing.T, files map[string]string) []string {
	t.Helper()
	fsys := fstest.MapFS{}
	for p, s := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(strings.TrimPrefix(s, "\n"))}
	}
	res, err := Map(fsys, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated {
		t.Error("result truncated")
	}
	out := make([]string, len(res.Items))
	for i, it := range res.Items {
		out[i] = summary(it)
		if it.State != model.ItemStateProposed {
			t.Errorf("%s: state %q, want proposed", out[i], it.State)
		}
	}
	return out
}

func diffLines(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") == strings.Join(want, "\n") {
		return
	}
	t.Errorf("items differ\n got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
}

func TestParsers(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name: "go.mod",
			files: map[string]string{"go.mod": `
module example.com/app

go 1.21.0

toolchain go1.21.5

require (
	github.com/a/b v1.2.3
	golang.org/x/net v0.17.0 // indirect
)

require github.com/c/d v0.1.0
`},
			want: []string{
				"runtime runtime go 1.21.0 @ go.mod:3",
				"runtime runtime go 1.21.5 @ go.mod:5",
				"library Go github.com/a/b v1.2.3 @ go.mod:8",
				"library Go github.com/c/d v0.1.0 @ go.mod:12",
				"library Go golang.org/x/net v0.17.0 indirect @ go.mod:9",
			},
		},
		{
			name: "package.json with a version 3 lockfile",
			files: map[string]string{
				"package.json": `
{
  "name": "app",
  "engines": { "node": ">=18" },
  "dependencies": {
    "express": "^4.18.0",
    "lodash": "4.17.21"
  },
  "devDependencies": {
    "vitest": "~1.0.0"
  }
}
`,
				"package-lock.json": `
{
  "name": "app",
  "lockfileVersion": 3,
  "packages": {
    "": { "name": "app" },
    "node_modules/express": { "version": "4.18.2" },
    "node_modules/lodash": { "version": "4.17.21" },
    "node_modules/vitest": { "version": "1.0.4", "dev": true },
    "node_modules/debug": { "version": "2.6.9" },
    "node_modules/express/node_modules/debug": { "version": "3.2.7" },
    "packages/local": { "version": "0.0.1" }
  }
}
`,
			},
			want: []string{
				"runtime runtime nodejs  (>=18) @ package.json:3",
				"library npm express 4.18.2 (^4.18.0) @ package.json:5",
				"library npm lodash 4.17.21 @ package.json:6",
				"library npm vitest 1.0.4 (~1.0.0) dev @ package.json:9",
				"library npm debug 2.6.9 indirect @ package-lock.json:9",
				"library npm debug 3.2.7 indirect @ package-lock.json:10",
			},
		},
		{
			name: "package.json with a version 1 lockfile",
			files: map[string]string{
				"web/package.json":      `{"dependencies":{"left-pad":"^1.0.0"}}`,
				"web/package-lock.json": `{"lockfileVersion":1,"dependencies":{"left-pad":{"version":"1.3.0"},"chalk":{"version":"2.4.2","dev":true}}}`,
			},
			want: []string{
				"library npm left-pad 1.3.0 (^1.0.0) @ web/package.json:1",
				"library npm chalk 2.4.2 indirect dev @ web/package-lock.json:1",
			},
		},
		{
			name: "requirements files",
			files: map[string]string{
				"requirements.txt": `
# the API
Flask==2.2.2
requests>=2.28,<3  # http
Jinja2[i18n]==3.1.2 ; python_version >= "3.8"
-r base.txt
--index-url https://example.com/simple
django \
    ==4.2.7
git+https://github.com/x/y.git#egg=y
`,
				"requirements-dev.txt":  "pytest==7.4.0\n",
				"requirements/prod.txt": "gunicorn==21.2.0 --hash=sha256:abc\n",
			},
			want: []string{
				"library PyPI django 4.2.7 @ requirements.txt:7",
				"library PyPI flask 2.2.2 @ requirements.txt:2",
				"library PyPI gunicorn 21.2.0 @ requirements/prod.txt:1",
				"library PyPI jinja2 3.1.2 @ requirements.txt:4",
				"library PyPI requests  (>=2.28,<3) @ requirements.txt:3",
				"library PyPI pytest 7.4.0 dev @ requirements-dev.txt:1",
			},
		},
		{
			name: "pyproject.toml with uv.lock",
			files: map[string]string{
				"pyproject.toml": `
[project]
name = "svc"
requires-python = ">=3.10"
dependencies = [
  "httpx>=0.27",
  "pydantic==2.7.1",
]

[project.optional-dependencies]
test = ["pytest>=8"]

[dependency-groups]
lint = ["ruff==0.4.4"]
`,
				"uv.lock": `
version = 1

[[package]]
name = "svc"
version = "0.1.0"
source = { editable = "." }

[[package]]
name = "httpx"
version = "0.27.0"
source = { registry = "https://pypi.org/simple" }

[[package]]
name = "anyio"
version = "4.3.0"
source = { registry = "https://pypi.org/simple" }
`,
			},
			want: []string{
				"runtime runtime python  (>=3.10) @ pyproject.toml:3",
				"library PyPI httpx 0.27.0 (>=0.27) @ pyproject.toml:5",
				"library PyPI pydantic 2.7.1 @ pyproject.toml:6",
				"library PyPI pytest  (>=8) dev @ pyproject.toml:10",
				"library PyPI ruff 0.4.4 dev @ pyproject.toml:13",
				"library PyPI anyio 4.3.0 indirect @ uv.lock:14",
			},
		},
		{
			name: "Poetry",
			files: map[string]string{
				"pyproject.toml": `
[tool.poetry.dependencies]
python = "^3.9"
fastapi = "^0.110.0"
uvicorn = { version = "0.29.0", extras = ["standard"] }

[tool.poetry.group.dev.dependencies]
black = "24.4.2"
`,
				"poetry.lock": `
[[package]]
name = "fastapi"
version = "0.110.3"

[[package]]
name = "starlette"
version = "0.37.2"
`,
			},
			want: []string{
				"runtime runtime python  (^3.9) @ pyproject.toml:2",
				"library PyPI fastapi 0.110.3 (^0.110.0) @ pyproject.toml:3",
				"library PyPI uvicorn 0.29.0 @ pyproject.toml:4",
				"library PyPI black 24.4.2 dev @ pyproject.toml:7",
				"library PyPI starlette 0.37.2 indirect @ poetry.lock:6",
			},
		},
		{
			name: "runtime version files",
			files: map[string]string{
				".python-version": "3.11.4\n",
				"runtime.txt":     "python-3.10.12\n",
				".nvmrc":          "lts/hydrogen\n",
				".node-version":   "v20.11.0\n",
				".tool-versions":  "nodejs 18.19.0\ngolang 1.22.1 # pinned\nterraform 1.7.0\n",
			},
			want: []string{
				"runtime runtime go 1.22.1 @ .tool-versions:2",
				"runtime runtime nodejs 18 @ .nvmrc:1",
				"runtime runtime nodejs 18.19.0 @ .tool-versions:1",
				"runtime runtime nodejs 20.11.0 @ .node-version:1",
				"runtime runtime python 3.10.12 @ runtime.txt:1",
				"runtime runtime python 3.11.4 @ .python-version:1",
			},
		},
		{
			name: "Dockerfiles and Compose",
			files: map[string]string{
				"Dockerfile": `
ARG NODE_VERSION=18.19
FROM --platform=linux/amd64 node:${NODE_VERSION}-alpine AS deps
FROM deps AS build
FROM gcr.io/distroless/nodejs18-debian12@sha256:abc
FROM scratch
FROM docker.io/library/nginx
`,
				"api/Dockerfile.dev": "FROM python:3.12-slim\n",
				"compose.yaml": `
services:
  db:
    image: postgres:15.4
  cache:
    image: "redis:7"
  app:
    image: ${APP_IMAGE}
`,
			},
			want: []string{
				"image docker gcr.io/distroless/nodejs18-debian12 sha256:abc @ Dockerfile:4",
				"image docker nginx latest @ Dockerfile:6",
				"image docker node 18.19-alpine @ Dockerfile:2",
				"image docker postgres 15.4 @ compose.yaml:3",
				"image docker python 3.12-slim @ api/Dockerfile.dev:1",
				"image docker redis 7 @ compose.yaml:5",
			},
		},
		{
			name: "GitHub Actions workflow",
			files: map[string]string{
				".github/workflows/test.yml": `
jobs:
  test:
    runs-on: ubuntu-20.04
    strategy:
      matrix:
        node: [18, 20]
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-node@v4
        with:
          node-version: ${{ matrix.node }}
      - uses: ./.github/actions/local
      - uses: docker://alpine:3.19
      - uses: github/codeql-action/init@v3
      - uses: actions/setup-python@v5
        with:
          python-version: [ "3.11", '3.12' ]
      - uses: actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a # v7.0.1
      - uses: actions/cache@0c45773b623bea8c8e75f6c82b208c3cf94ea4f9 # tag=v4.0.2
      - uses: actions/labeler@8558fd74291d67161a8a78ce36a881fa63b766a9
`,
				"docs/.github/workflows/ignored.yml": "    - uses: actions/stale@v9\n",
			},
			want: []string{
				"runtime runtime python 3.11 dev @ .github/workflows/test.yml:17",
				"runtime runtime python 3.12 dev @ .github/workflows/test.yml:17",
				"platform github-actions runner ubuntu-20.04 dev @ .github/workflows/test.yml:3",
				"image docker alpine 3.19 dev @ .github/workflows/test.yml:13",
				"action github-actions actions/cache v4.0.2 @ .github/workflows/test.yml:19",
				"action github-actions actions/checkout v4 @ .github/workflows/test.yml:8",
				"action github-actions actions/labeler 8558fd74291d67161a8a78ce36a881fa63b766a9 @ .github/workflows/test.yml:20",
				"action github-actions actions/setup-node v4 @ .github/workflows/test.yml:9",
				"action github-actions actions/setup-python v5 @ .github/workflows/test.yml:15",
				"action github-actions actions/upload-artifact v7.0.1 @ .github/workflows/test.yml:18",
				"action github-actions github/codeql-action v3 @ .github/workflows/test.yml:14",
			},
		},
		{
			name: "platform files",
			files: map[string]string{
				"fly.toml":           "app = \"web\"\n\n[build]\n  image = \"flyio/hellofly:latest\"\n",
				"app.yaml":           "runtime: python39\n",
				"config/app.yaml":    "name: not app engine\n",
				"serverless.yml":     "service: jobs\nprovider:\n  name: aws\n  runtime: nodejs16.x\n",
				"wrangler.toml":      "name = \"edge\"\ncompatibility_date = \"2024-01-15\"\n",
				"infra/template.yml": "Resources: {}\n",
			},
			want: []string{
				"runtime runtime aws-lambda nodejs16.x @ serverless.yml:4",
				"runtime runtime python 3.9 @ app.yaml:1",
				"platform platform aws-lambda  @ serverless.yml:1",
				"platform platform cloudflare-workers 2024-01-15 @ wrangler.toml:1, wrangler.toml:2",
				"platform platform fly  @ fly.toml:1",
				"platform platform app-engine  @ app.yaml:1",
				"image docker flyio/hellofly latest @ fly.toml:4",
			},
		},
		{
			name: "services from imports and environment variables",
			files: map[string]string{
				"src/pay.py": `
import os
import stripe
from openai import OpenAI
from .local import thing

stripe.api_version = "2023-10-16"
key = os.environ.get("ACME_API_KEY")
port = os.getenv("PORT")
`,
				"web/app.ts": `
import Anthropic from "@anthropic-ai/sdk";
import { S3Client } from "@aws-sdk/client-s3";
const k = process.env.NEXT_PUBLIC_STRIPE_KEY;
`,
				"main.go": `
package main

import (
	"os"

	"github.com/stripe/stripe-go/v76"
)

var k = os.Getenv("TWILIO_AUTH_TOKEN")
`,
				"tests/test_pay.py": "import sentry_sdk\n",
				".env.example":      "OPENAI_API_KEY=\nDATABASE_URL=\nACME_API_KEY=\n",
				".env":              "STRIPE_SECRET_KEY=sk_live_never_read\nLEAKY_API_KEY=x\n",
			},
			want: []string{
				"service env ACME_API_KEY  @ src/pay.py:7, .env.example:3",
				"service service anthropic  @ web/app.ts:1",
				"service service aws  @ web/app.ts:2",
				"service service openai  @ src/pay.py:3, .env.example:1",
				"service service stripe 2023-10-16 @ src/pay.py:6, main.go:6, src/pay.py:2, web/app.ts:3",
				"service service twilio  @ main.go:9",
				"service service sentry  dev @ tests/test_pay.py:1",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diffLines(t, mapFiles(t, tt.files), tt.want)
		})
	}
}

func TestSkipsInstalledAndVendoredCode(t *testing.T) {
	got := mapFiles(t, map[string]string{
		"node_modules/lodash/package.json":     `{"dependencies":{"x":"1.0.0"}}`,
		"vendor/github.com/a/b/go.mod":         "module github.com/a/b\n\ngo 1.12\n",
		".venv/lib/requirements.txt":           "django==1.0\n",
		"internal/mapper/testdata/demo/go.mod": "module demo\n\ngo 1.10\n",
		"dist/Dockerfile":                      "FROM node:10\n",
		"app/requirements.txt":                 "flask==3.0.0\n",
	})
	diffLines(t, got, []string{"library PyPI flask 3.0.0 @ app/requirements.txt:1"})
}

// Repo files are written by whoever writes the repo: one long line, many
// entries or many keys must cost the mapper in proportion to their size.
func TestMappingCostStaysInProportionToTheFiles(t *testing.T) {
	const n = 8000
	var lock, pkg, req, py, poetry strings.Builder
	lock.WriteString(`{"lockfileVersion":3,"packages":{"":{"dependencies":{"dep000001":"1.0.0"}}`)
	pkg.WriteString(`{"dependencies":{"dep000001":"1.0.0"`)
	for i := range n {
		fmt.Fprintf(&lock, `,"node_modules/dep%06d":{"version":"1.0.0"}`, i)
		fmt.Fprintf(&pkg, `,"dep%06d":"1.0.0"`, i)
	}
	lock.WriteString("}}")
	pkg.WriteString("}}")
	req.WriteString(strings.Repeat("\\\n", 4*n) + "flask==2.2.2\n")
	py.WriteString("[project]\nname = \"x\"\ndependencies = [\n")
	for i := range n {
		fmt.Fprintf(&py, "  \"pkg%06d==1.0\",\n", i)
	}
	py.WriteString("]\n")
	poetry.WriteString("[[package]]\nname = \"one\"\nversion = \"1.0\"\n")
	for i := range 4 * n {
		fmt.Fprintf(&poetry, "k%d = 1\n", i)
	}
	for name, files := range map[string]map[string]string{
		"one-line package-lock.json": {"package.json": `{"dependencies":{"dep000001":"1.0.0"}}`, "package-lock.json": lock.String()},
		"one-line package.json":      {"package.json": pkg.String()},
		"long continuation":          {"requirements.txt": req.String()},
		"many pyproject entries":     {"pyproject.toml": py.String()},
		"one large lockfile table":   {"pyproject.toml": "[project]\nname = \"x\"\ndependencies = [\"one\"]\n", "poetry.lock": poetry.String()},
	} {
		fsys := fstest.MapFS{}
		for p, s := range files {
			fsys[p] = &fstest.MapFile{Data: []byte(s)}
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		start := time.Now()
		res, err := Map(fsys, DefaultLimits)
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		if err != nil || len(res.Items) == 0 {
			t.Fatalf("%s: %d items, %v", name, len(res.Items), err)
		}
		if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 256<<20 || took > 3*time.Second {
			t.Errorf("%s: mapping took %s and allocated %d bytes", name, took, alloc)
		}
	}
}

// A mapping stops when its context ends, and says why.
func TestMapStopsWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MapContext(ctx, fstest.MapFS{"go.mod": {Data: []byte("module x\n\ngo 1.22\n")}}, DefaultLimits); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A few kilobytes of ARG references must not become megabytes of image
// name: what a Dockerfile costs to read stays in proportion to its size.
func TestDockerfileArgsExpandWithinBounds(t *testing.T) {
	const n = 4096
	big := "ARG A=" + strings.Repeat("x", n) + "\nFROM " + strings.Repeat("$A", n) + "\n"
	wide := "ARG B=node\nARG T=" + strings.Repeat("1", 300) + "\nFROM ${B}:${T}${T}\n"
	for name, src := range map[string]string{"long value, many references": big, "result past the bound": wide} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		res, err := Map(fstest.MapFS{"Dockerfile": {Data: []byte(src)}}, DefaultLimits)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range res.Items {
			t.Errorf("%s: image item of %d bytes", name, len(it.Name))
		}
		if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 8<<20 {
			t.Errorf("%s: mapping a %d-byte Dockerfile allocated %d bytes", name, len(src), alloc)
		}
	}
	// References that stay within the bound are still filled in.
	got := mapFiles(t, map[string]string{"Dockerfile": "ARG NODE=20\nARG BASE=node\nFROM ${BASE}:${NODE:-18}-alpine AS build\nFROM build\n"})
	diffLines(t, got, []string{"image docker node 20-alpine @ Dockerfile:3"})
}

func TestEvidenceSnippetsAndHighlights(t *testing.T) {
	fsys := fstest.MapFS{
		"package.json": {Data: []byte("{\n  \"dependencies\": {\n    \"lodash\": \"4.17.20\"\n  }\n}\n")},
		"Dockerfile":   {Data: []byte("FROM python:3.8-slim-bullseye   \n")},
	}
	res, err := Map(fsys, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Evidence{}
	for _, it := range res.Items {
		got[it.Name] = it.Evidence[0]
	}
	if e := got["lodash"]; e.Snippet != `"lodash": "4.17.20"` || e.Highlight != "4.17.20" {
		t.Errorf("lodash evidence = %+v", e)
	}
	if e := got["python"]; e.Snippet != "FROM python:3.8-slim-bullseye" || e.Highlight != "3.8-slim-bullseye" {
		t.Errorf("image evidence = %+v", e)
	}
}

func TestLimits(t *testing.T) {
	fsys := fstest.MapFS{
		"a/requirements.txt": {Data: []byte("flask==3.0.0\n")},
		"b/requirements.txt": {Data: []byte("django==5.0.0\n")},
		"c/package.json":     {Data: []byte(`{"dependencies":{"` + strings.Repeat("x", 100) + `":"1.0.0"}}`)},
	}
	res, err := Map(fsys, Limits{MaxFiles: 1, MaxFileSize: 1 << 10, MaxLockSize: 1 << 10, MaxSource: 1 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.Files != 1 || len(res.Items) != 1 {
		t.Errorf("with MaxFiles 1: truncated %v, files %d, items %d", res.Truncated, res.Files, len(res.Items))
	}
	res, _ = Map(fsys, Limits{MaxFiles: 10, MaxFileSize: 64, MaxLockSize: 64, MaxSource: 64})
	if !res.Truncated || len(res.Items) != 2 {
		t.Errorf("with a manifest over the size limit: truncated %v, items %d", res.Truncated, len(res.Items))
	}
}

// TestDemoRepo maps a GitHub-style tarball of the demo repo and checks every
// item and every evidence line against its answer key.
func TestDemoRepo(t *testing.T) {
	f, err := os.Open("testdata/demo.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dir := t.TempDir()
	if _, err := workspace.Extract(f, dir, workspace.DefaultLimits); err != nil {
		t.Fatal(err)
	}
	res, err := Map(os.DirFS(dir), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(res.Items))
	for i, it := range res.Items {
		got[i] = summary(it)
	}
	const ci = ".github/workflows/ci.yml"
	diffLines(t, got, []string{
		"runtime runtime go 1.19 @ worker/go.mod:3, " + ci + ":50",
		"runtime runtime nodejs 16 @ web/.nvmrc:1, " + ci + ":35",
		"runtime runtime python 3.8 @ api/.python-version:1, " + ci + ":15",
		"service service openai  @ api/crumb/products.py:4, api/tests/test_app.py:4, api/crumb/products.py:23, .env.example:2",
		"service service stripe 2020-08-27 @ api/crumb/orders.py:11, api/crumb/orders.py:5, api/tests/test_app.py:7, api/crumb/orders.py:42, api/crumb/orders.py:73, .env.example:1",
		"service env SUPPLIER_API_URL  @ api/crumb/suppliers.py:13, .env.example:3",
		"platform platform fly  @ api/fly.toml:1",
		"platform github-actions runner ubuntu-latest dev @ " + ci + ":7, " + ci + ":27, " + ci + ":42",
		"library npm axios 0.21.1 @ web/package.json:12",
		"library PyPI flask 2.2.2 @ api/requirements.txt:1",
		"library Go github.com/golang-jwt/jwt/v4 v4.4.1 @ worker/go.mod:6",
		"library Go golang.org/x/text v0.3.7 @ worker/go.mod:7",
		"library Go gopkg.in/yaml.v2 v2.2.2 @ worker/go.mod:8",
		"library PyPI jinja2 3.1.2 @ api/requirements.txt:3",
		"library npm lodash 4.17.20 @ web/package.json:13",
		"library PyPI openai 0.28.1 @ api/requirements.txt:5",
		"library PyPI requests 2.31.0 @ api/requirements.txt:4",
		"library PyPI stripe 5.5.0 @ api/requirements.txt:6",
		"library PyPI werkzeug 2.2.2 @ api/requirements.txt:2",
		"library PyPI pytest 7.4.0 dev @ api/requirements-dev.txt:2",
		"library npm follow-redirects 1.16.3 indirect @ web/package-lock.json:24",
		"image docker alpine 3.16 @ worker/Dockerfile:9",
		"image docker golang 1.19-alpine @ worker/Dockerfile:1",
		"image docker node 16-alpine @ web/Dockerfile:1",
		"image docker python 3.8-slim-bullseye @ api/Dockerfile:1",
		"action github-actions actions/checkout v3 @ " + ci + ":12, " + ci + ":32, " + ci + ":47",
		"action github-actions actions/setup-go v3 @ " + ci + ":48",
		"action github-actions actions/setup-node v3 @ " + ci + ":33",
		"action github-actions actions/setup-python v4 @ " + ci + ":13",
		"action github-actions actions/upload-artifact v3 @ " + ci + ":20",
	})
	// The labels people read.
	labels := map[string]string{}
	for _, it := range res.Items {
		labels[string(it.Kind)+" "+it.Name] = it.Label
	}
	for name, want := range map[string]string{
		"runtime nodejs": "Node.js", "library flask": "Flask", "service stripe": "Stripe", "library stripe": "stripe",
		"platform fly": "Fly.io", "platform runner": "GitHub-hosted runner",
	} {
		if labels[name] != want {
			t.Errorf("label of %s = %q, want %q", name, labels[name], want)
		}
	}
}
