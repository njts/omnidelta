package match

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/njts/omnidelta/internal/model"
)

func demo() *Index {
	ix, _ := NewIndex(fstest.MapFS{
		"api/crumb/products.py": {Data: []byte("import openai\n\ndef describe():\n    completion = openai.ChatCompletion.create(\n        model=\"gpt-3.5-turbo-0613\",\n    )\n")},
		"api/crumb/orders.py":   {Data: []byte("stripe.api_version = \"2020-08-27\"\ncharge = stripe.Charge.create(amount=1)\n")},
		"web/src/receipt.js":    {Data: []byte("const receiptTemplate = _.template(\n")},
		"web/package-lock.json": {Data: []byte(`"openai.ChatCompletion.create"`)},
		"node_modules/x/a.js":   {Data: []byte("openai.ChatCompletion.create()")},
		"README.md":             {Data: []byte("openai.ChatCompletion.create is used")},
	})
	return ix
}

func TestPatterns(t *testing.T) {
	got := Patterns([]string{"openai.ChatCompletion.create()", "`openai.ChatCompletion`", "session", "pull_request_target",
		"gpt-3.5-turbo-0613", "--pastebin", "-c", "Mark", "ids", "create a client", "@pytest.fixture"})
	want := "openai.ChatCompletion.create ChatCompletion.create openai.ChatCompletion pull_request_target gpt-3.5-turbo-0613 --pastebin pytest.fixture"
	if strings.Join(got, " ") != want {
		t.Errorf("patterns = %q\nwant       %q", strings.Join(got, " "), want)
	}
}

func TestFind(t *testing.T) {
	ix := demo()
	hits, p := ix.Find(Patterns([]string{"openai.ChatCompletion.create"}), 5)
	if p != "openai.ChatCompletion.create" || len(hits) != 1 || hits[0].File != "api/crumb/products.py" || hits[0].Line != 4 {
		t.Fatalf("hits = %+v, pattern %q", hits, p)
	}
	if e := hits[0].Evidence(); e.Snippet != "completion = openai.ChatCompletion.create(" || e.Highlight != "openai.ChatCompletion.create" {
		t.Errorf("evidence = %+v", e)
	}
	// A more specific form that is absent falls back to a shorter one.
	hits, p = ix.Find(Patterns([]string{"stripe.api_resources.Charge.create"}), 5)
	if p != "Charge.create" || len(hits) != 1 || hits[0].File != "api/crumb/orders.py" {
		t.Errorf("fallback hits = %+v, pattern %q", hits, p)
	}
	// Whole words only.
	if hits, _ := ix.Find([]string{"ChatCompletion.cre"}, 5); len(hits) != 0 {
		t.Errorf("a partial word matched: %+v", hits)
	}
	if hits, p := ix.Find(Patterns([]string{"gpt-3.5-turbo-0613"}), 5); len(hits) != 1 || hits[0].Line != 5 || p != "gpt-3.5-turbo-0613" {
		t.Errorf("model name hits = %+v", hits)
	}
}

func TestMentionsVersion(t *testing.T) {
	py := model.StackItem{Kind: model.ItemKindRuntime, Name: "python", Label: "Python", Version: "3.8"}
	node := model.StackItem{Kind: model.ItemKindRuntime, Name: "nodejs", Label: "Node.js", Version: "16"}
	image := model.StackItem{Kind: model.ItemKindImage, Name: "python", Label: "python", Version: "3.8-slim-bullseye"}
	stripe := model.StackItem{Kind: model.ItemKindService, Name: "stripe", Label: "Stripe", Version: "2020-08-27"}
	for _, tt := range []struct {
		text string
		it   model.StackItem
		want bool
	}{
		{"Python 3.8 reached end of life on 2024-10-07", py, true},
		{"Python 3.8.20 is the last release of 3.8", py, true},
		{"Python 3.80 is not a version", py, false},
		{"stripe 15.0.0 drops support for Python 3.7 and 3.8", py, true},
		{"Drops Python 3.7, 3.8 and 3.9", py, true},
		{"Drops Python 3.7 and 3.9", py, false},
		{"Supports Python versions 3.9 or 3.10", py, false},
		{"Requires Node.js 18 or 20", node, false},
		{"Tested on Node.js 14/16/18", node, true},
		{"Python 3.13 reached end of life", py, false},
		{"Node.js 16 is end-of-life since 2023-09-11", node, true},
		{"released on 2023-09-16", node, false},
		{"The python:3.8 image is no longer updated", image, true},
		{"Deprecated in API version 2020-08-27", stripe, true},
		{"Deprecated in API version 2024-06-20", stripe, false},
	} {
		if got := MentionsVersion(tt.text, tt.it); got != tt.want {
			t.Errorf("MentionsVersion(%q, %s %s) = %v, want %v", tt.text, tt.it.Label, tt.it.Version, got, tt.want)
		}
	}
}

func TestFindAllCollectsEveryNameAndAroundShowsTheUse(t *testing.T) {
	ix, _ := NewIndex(fstest.MapFS{
		"api/suppliers.py": {Data: []byte("import requests\n\ndef prices(url):\n    with requests.Session() as session:\n        session.headers['X'] = 'y'\n        r = session.get(url, verify=False)\n    return r.json()\n")},
		"api/notes.py":     {Data: []byte("# requests.Session reuses connections\n")},
	})
	hits, found := ix.FindAll(Loose([]string{"requests.Session", "verify=False", "verify=True"}), 6)
	if len(hits) != 2 || hits[0].Line != 4 || hits[1].Line != 6 || len(found) != 2 || found[1] != "verify=False" {
		t.Fatalf("hits = %+v, found %v", hits, found)
	}
	// The same line is not listed twice, and max holds.
	if hits, _ := ix.FindAll([]string{"requests.Session", "Session"}, 6); len(hits) != 1 {
		t.Errorf("a line found by two names: %+v", hits)
	}
	if hits, _ := ix.FindAll([]string{"requests.Session", "verify=False"}, 1); len(hits) != 1 {
		t.Errorf("max 1: %+v", hits)
	}
	got := ix.Around("api/suppliers.py", 4, 1, 2)
	want := "def prices(url):\n    with requests.Session() as session:\n        session.headers['X'] = 'y'\n        r = session.get(url, verify=False)"
	if got != want {
		t.Errorf("Around = %q", got)
	}
	if ix.Around("api/suppliers.py", 1, 5, 0) != "import requests" || ix.Around("nope.py", 1, 1, 1) != "" || ix.Around("api/suppliers.py", 99, 1, 1) != "" {
		t.Error("Around at the edges")
	}
}

func TestVersionIn(t *testing.T) {
	py := model.StackItem{Kind: model.ItemKindRuntime, Name: "python", Label: "Python", Version: "3.8.10"}
	api := model.StackItem{Kind: model.ItemKindService, Name: "stripe", Label: "Stripe", Version: "2024-06-20"}
	for _, tt := range []struct {
		text string
		it   model.StackItem
		want bool
	}{
		{"Drop support for 3.8.", py, true},
		{"Requires 3.8.1 or later", py, true},
		{"Drop support for 3.9.", py, false},
		{"Released 13.8 and 3.80", py, false},
		{"API version 2024-06-20 is retired", api, true},
		{"API version 2024-06-21 is retired", api, false},
	} {
		if got := VersionIn(tt.text, tt.it); got != tt.want {
			t.Errorf("VersionIn(%q, %s) = %v", tt.text, tt.it.Version, got)
		}
	}
}
