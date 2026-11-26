package match

import (
	"fmt"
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

// Credentials written the ways configuration, scripts and code write them
// are blanked, whole lines before they are cut; what is not a credential,
// and code that only reads one, stays.
func TestPiecesBlankCredentialsInEveryForm(t *testing.T) {
	long := strings.Repeat("L", 300)
	files := map[string]string{
		"docker-compose.yml": "services:\n  db:\n    image: postgres:16\n    environment:\n" +
			"      POSTGRES_PASSWORD: DUMMYpgpass0001\n      SECRET_KEY: DUMMYdjangosecret0003\n" +
			"      DATABASE_URL: postgres://app:DUMMYurlpass0002@db:5432/app\n      API_TOKEN: ${API_TOKEN}\n",
		"config.ini":  "[database]\nhost = db.internal\nport = 5432\nuser = app\npassword = DUMMYinipass0004\n",
		"deploy.sh":   "#!/bin/sh\nset -eu\nexport AWS_SECRET_ACCESS_KEY=DUMMYawsSecretAbcdEFGH0005\nexport API_TOKEN=$VAULT_API_TOKEN\nfly deploy --remote-only\n",
		"Dockerfile":  "FROM python:3.12-slim\nENV STRIPE_API_KEY=DUMMYstripekey0007\nWORKDIR /app\nCOPY . .\nCMD [\"gunicorn\", \"app:app\"]\n",
		"settings.py": "import os\nDB_PASSWORD = \"DUMMY spaced pass 0011\"\nAPI_KEY = \"" + long + "\"\ntoken = request.headers.get(\"Authorization\")\nDEBUG = os.environ.get(\"DEBUG\") == \"1\"\n",
	}
	fsys := fstest.MapFS{}
	for p, s := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(s)}
	}
	ix, _ := NewIndex(fsys)
	ps, _ := ix.Pieces(0, nil)
	var all strings.Builder
	for _, p := range ps {
		all.WriteString(p.Text + "\n")
	}
	text := all.String()
	for _, leak := range []string{"DUMMYpgpass", "DUMMYdjango", "DUMMYurlpass", "DUMMYinipass", "DUMMYawsSecret", "DUMMYstripe", "DUMMY spaced", "LLLLLLLL"} {
		if strings.Contains(text, leak) {
			t.Errorf("pieces keep %q:\n%s", leak, text)
		}
	}
	for _, keep := range []string{
		"image: postgres:16", "DATABASE_URL: postgres://app:[blanked]@db:5432/app", "API_TOKEN: ${API_TOKEN}",
		"host = db.internal", "export API_TOKEN=$VAULT_API_TOKEN", "fly deploy --remote-only", "FROM python:3.12-slim",
		`token = request.headers.get("Authorization")`, `API_KEY = "[blanked]"`, `DEBUG = os.environ.get("DEBUG") == "1"`,
	} {
		if !strings.Contains(text, keep) {
			t.Errorf("pieces lost %q:\n%s", keep, text)
		}
	}
}

// A private key block is longer than a piece: wherever it falls, no line of
// it reaches the index, and the pieces around it are kept.
func TestPiecesLeaveOutEveryLineOfAPrivateKey(t *testing.T) {
	var body []string
	for i := range 49 {
		body = append(body, fmt.Sprintf("MIIJ%060d", i))
	}
	block := func(kind string) string {
		return "-----BEGIN " + kind + "-----\n" + strings.Join(body, "\n") + "\n-----END " + kind + "-----\n"
	}
	files := map[string]string{
		"unterminated.sh": "#!/bin/sh\ncat > key.pem <<EOF\n" + strings.Split(block("RSA PRIVATE KEY"), "-----END")[0],
		"pgp.sh":          "#!/bin/sh\ngpg --import <<EOF\n" + block("PGP PRIVATE KEY BLOCK") + "EOF\n",
		"secret.yaml":     "apiVersion: v1\nkind: Secret\nstringData:\n  tls.key: |\n    " + strings.ReplaceAll(block("PRIVATE KEY"), "\n", "\n    ") + "\n",
	}
	for pre := range maxLines {
		files[fmt.Sprintf("deploy%02d.sh", pre)] = "#!/bin/sh\n" + lines(pre, func(i int) string { return fmt.Sprintf("echo preparing step %d of the release", i) }) +
			"cat > key.pem <<EOF\n" + block("RSA PRIVATE KEY") + "EOF\n" +
			lines(12, func(i int) string { return fmt.Sprintf("echo finishing step %d of the release", i) })
	}
	fsys := fstest.MapFS{}
	for p, s := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(s)}
	}
	ix, _ := NewIndex(fsys)
	ps, _ := ix.Pieces(0, nil)
	kept := 0
	for _, p := range ps {
		for _, l := range body {
			if strings.Contains(p.Text, l) {
				t.Fatalf("%s:%d-%d keeps a line of a private key", p.File, p.From, p.To)
			}
		}
		if strings.Contains(p.Text, "finishing step") {
			kept++
		}
	}
	if kept == 0 {
		t.Error("the code after a key was left out too")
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
