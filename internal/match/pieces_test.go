package match

import (
	"strings"
	"testing"
	"testing/fstest"
)

func lines(n int, f func(i int) string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(f(i))
		b.WriteByte('\n')
	}
	return b.String()
}

func TestPiecesKeepTheAppsOwnCode(t *testing.T) {
	app := lines(30, func(i int) string {
		if i%10 == 9 {
			return ""
		}
		return "    charge = stripe.Charge.create(amount=total, currency='usd')  # line"
	})
	fsys := fstest.MapFS{
		"api/crumb/orders.py":         {Data: []byte(app)},
		"api/Dockerfile":              {Data: []byte("FROM python:3.8-slim-bullseye\nWORKDIR /app\nCOPY . .\nRUN pip install -r requirements.txt\n")},
		"api/tests/test_orders.py":    {Data: []byte(app)},
		"web/src/App.test.tsx":        {Data: []byte(app)},
		"api/crumb/test_helpers.py":   {Data: []byte(app)},
		"api/migrations/0001_init.py": {Data: []byte(app)},
		"web/src/gql.ts":              {Data: []byte("/* eslint-disable */\n// This file was automatically generated and should not be edited.\n" + app)},
		"web/src/logo.ts":             {Data: []byte("export const logo = \"" + strings.Repeat("A", 2000) + "\"\n")},
		"web/public/app.min.js":       {Data: []byte(app)},
	}
	ix, err := NewIndex(fsys)
	if err != nil {
		t.Fatal(err)
	}
	ps, skipped := ix.Pieces(0, nil)
	if skipped != 0 {
		t.Errorf("skipped %d with no limit", skipped)
	}
	files := map[string]int{}
	for _, p := range ps {
		files[p.File]++
		if !strings.HasPrefix(p.Text, p.File+"\n") {
			t.Errorf("a piece's text starts with its path: %q", p.Text[:min(40, len(p.Text))])
		}
		if p.To-p.From+1 > maxLines {
			t.Errorf("%s:%d-%d is longer than %d lines", p.File, p.From, p.To, maxLines)
		}
	}
	want := map[string]int{"api/Dockerfile": 1, "api/crumb/orders.py": 3}
	if len(files) != len(want) || files["api/Dockerfile"] != 1 || files["api/crumb/orders.py"] != 3 {
		t.Fatalf("pieces by file = %v, want %v", files, want)
	}
	if ps[0].File != "api/Dockerfile" {
		t.Errorf("configuration comes first, got %s", ps[0].File)
	}
	// Cut at blank lines: 1-9, 11-19, 21-29.
	if p := ps[1]; p.From != 1 || p.To != 9 {
		t.Errorf("first piece of orders.py = %d-%d, want 1-9", p.From, p.To)
	}

	again, _ := ix.Pieces(0, nil)
	for i := range ps {
		if ps[i].ID != again[i].ID {
			t.Fatalf("ids change between runs: %s and %s", ps[i].ID, again[i].ID)
		}
	}

	limited, skipped := ix.Pieces(2, nil)
	if len(limited) != 2 || skipped != 2 {
		t.Errorf("Pieces(2, nil) = %d pieces and %d skipped, want 2 and 2", len(limited), skipped)
	}
}

func TestPiecesChangeWithTheirLines(t *testing.T) {
	a := "import os\n\ndef handler(event):\n    return os.environ['REGION'] + event['path']\n"
	ix1, _ := NewIndex(fstest.MapFS{"app.py": {Data: []byte(a)}})
	ix2, _ := NewIndex(fstest.MapFS{"app.py": {Data: []byte(strings.Replace(a, "REGION", "ZONE", 1))}})
	p1, _ := ix1.Pieces(0, nil)
	p2, _ := ix2.Pieces(0, nil)
	if len(p1) != 1 || len(p2) != 1 || p1[0].ID == p2[0].ID {
		t.Fatalf("an edited piece gets a new id: %v %v", p1, p2)
	}
}

func TestPiecesBlankSecrets(t *testing.T) {
	src := "import stripe\n" +
		"stripe.api_key = \"sk_live_" + "51HxQabcdefghijklmnop\"\n" +
		"SECRET_KEY = 'django-insecure-abcdefgh12345'\n" +
		"client = Client(token=\"ghp_" + strings.Repeat("a", 36) + "\")\n" +
		"timeout = 30\n"
	ix, _ := NewIndex(fstest.MapFS{"settings.py": {Data: []byte(src)}})
	ps, _ := ix.Pieces(0, nil)
	if len(ps) != 1 {
		t.Fatalf("got %d pieces", len(ps))
	}
	for _, leak := range []string{"51HxQ", "django-insecure", "aaaaaaaa"} {
		if strings.Contains(ps[0].Text, leak) {
			t.Errorf("piece keeps %q:\n%s", leak, ps[0].Text)
		}
	}
	if !strings.Contains(ps[0].Text, "timeout = 30") || !strings.Contains(ps[0].Text, "SECRET_KEY = '[blanked]'") {
		t.Errorf("piece lost what is not secret:\n%s", ps[0].Text)
	}

	key := "-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEow\n-----END RSA " + "PRIVATE KEY-----\n"
	ix, _ = NewIndex(fstest.MapFS{"deploy.sh": {Data: []byte("#!/bin/sh\ncat > key.pem <<EOF\n" + key + "EOF\n")}})
	if ps, _ := ix.Pieces(0, nil); len(ps) != 0 {
		t.Errorf("a piece with a private key is left out, got %v", ps)
	}
}

func TestLines(t *testing.T) {
	ix, _ := NewIndex(fstest.MapFS{"a.py": {Data: []byte("one\ntwo\nthree\n")}})
	if got := strings.Join(ix.Lines("a.py", 2, 9), ","); got != "two,three" {
		t.Errorf("Lines = %q", got)
	}
	if got := ix.Lines("b.py", 1, 2); got != nil {
		t.Errorf("Lines of a missing file = %v", got)
	}
}

func TestPiecesPutCodeThatImportsADependencyFirstAndShareTheRest(t *testing.T) {
	body := func(head string) string {
		return head + "\n" + lines(6, func(i int) string { return "    value = compute_something_long(argument)" }) + "\n"
	}
	fsys := fstest.MapFS{
		"backend/a.py":     {Data: []byte(body("import os"))},
		"backend/b.py":     {Data: []byte(body("import os"))},
		"backend/c.py":     {Data: []byte(body("import os"))},
		"backend/pay.py":   {Data: []byte(body("import stripe"))},
		"frontend/x.ts":    {Data: []byte(body("import { a } from './a'"))},
		"frontend/y.ts":    {Data: []byte(body("import { a } from './a'"))},
		"frontend/Pay.tsx": {Data: []byte(body("import { Elements } from '@stripe/react-stripe-js'"))},
		"fly.toml":         {Data: []byte("app = 'shop'\nprimary_region = 'ams'\n[http_service]\n  internal_port = 8080\n")},
	}
	ix, _ := NewIndex(fsys)
	ps, _ := ix.Pieces(0, []string{"stripe", "react-stripe-js"})
	var order []string
	for _, p := range ps {
		order = append(order, p.File)
	}
	want := "fly.toml backend/pay.py frontend/Pay.tsx backend/a.py frontend/x.ts backend/b.py frontend/y.ts backend/c.py"
	if got := strings.Join(order, " "); got != want {
		t.Errorf("order =\n  %s\nwant\n  %s", got, want)
	}
}
