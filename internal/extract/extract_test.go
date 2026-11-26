package extract

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/njts/omnidelta/internal/claude"
	"github.com/njts/omnidelta/internal/fetch"
)

type fakeRunner struct {
	answer string
	prompt string
	input  []byte
}

func (f *fakeRunner) Extract(_ context.Context, prompt string, input []byte, _ json.RawMessage) (claude.Result, error) {
	f.prompt, f.input = prompt, input
	return claude.Result{Structured: json.RawMessage(f.answer), Models: []string{"claude-haiku-5-5"}}, nil
}

var v1 = fetch.Entry{
	ID: "v1.0.0", Title: "v1.0.0", URL: "https://github.com/openai/openai-python/releases/tag/v1.0.0", Version: "1.0.0",
	Docs: []fetch.Doc{
		{URL: "https://github.com/openai/openai-python/releases/tag/v1.0.0", Text: "A new major version of the openai package. See the v1.0.0 discussion."},
		{URL: "https://github.com/openai/openai-python/discussions/742", Text: "We have released a new major version of our SDK, and we recommend upgrading promptly.\n\n" +
			"# old\ncompletion = openai.ChatCompletion.create(model=\"gpt-3.5-turbo\")\n# new\ncompletion = client.chat.completions.create(model=\"gpt-3.5-turbo\")"},
	},
}

func TestReadKeepsOnlyVerbatimQuotes(t *testing.T) {
	r := &fakeRunner{answer: `{"items": [
		{"kind": "api_change", "title": "openai 1.0 replaces openai.ChatCompletion.create with a client",
		 "summary": "Module-level calls are gone.", "quote": "completion = openai.ChatCompletion.create(model=\"gpt-3.5-turbo\")",
		 "quote_url": "https://github.com/openai/openai-python/discussions/742", "deadline": "", "versions": "1.0.0",
		 "symbols": ["openai.ChatCompletion.create", "` + "`openai.ChatCompletion`" + `", "openai.ChatCompletion.create"]},
		{"kind": "api_change", "title": "Quote credited to the wrong document",
		 "summary": "", "quote": "We have released a new major version of our SDK,   and we recommend upgrading promptly.",
		 "quote_url": "https://github.com/openai/openai-python/releases/tag/v1.0.0", "symbols": []},
		{"kind": "deprecation", "title": "Paraphrased quote", "summary": "",
		 "quote": "The ChatCompletion class was removed in the new version.", "quote_url": "https://github.com/openai/openai-python/discussions/742", "symbols": []},
		{"kind": "rumour", "title": "Unknown kind", "summary": "", "quote": "A new major version of the openai package.", "quote_url": "x", "symbols": []},
		{"kind": "end_of_life", "title": "Bad date", "summary": "", "quote": "A new major version of the openai package.",
		 "quote_url": "https://github.com/openai/openai-python/releases/tag/v1.0.0", "deadline": "next spring", "symbols": []}
	]}`}
	res, err := (&Reader{Runner: r}).Read(context.Background(), Subject{Kind: "library", Ecosystem: "PyPI", Name: "openai", Version: "0.28.1"}, v1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 3 || res.Dropped != 2 || res.Model != "claude-haiku-5-5" {
		t.Fatalf("items %d, dropped %d, model %q: %+v", len(res.Items), res.Dropped, res.Model, res.Items)
	}
	first := res.Items[0]
	if strings.Join(first.Symbols, ",") != "openai.ChatCompletion.create,openai.ChatCompletion" {
		t.Errorf("symbols = %v", first.Symbols)
	}
	if res.Items[1].QuoteURL != "https://github.com/openai/openai-python/discussions/742" {
		t.Errorf("a quote is credited to the document it is in: %q", res.Items[1].QuoteURL)
	}
	if res.Items[2].Deadline != "" {
		t.Errorf("a deadline that is not a date is cleared: %q", res.Items[2].Deadline)
	}
	// The source text reaches the model as data on stdin, not in the prompt.
	if strings.Contains(r.prompt, "ChatCompletion") || !strings.Contains(string(r.input), "discussions/742") {
		t.Error("the entry must travel as stdin data")
	}
	if !strings.Contains(string(r.input), `"version_in_use":"0.28.1"`) {
		t.Errorf("input = %s", r.input)
	}
}

func TestCheckForgivesOnlyTypography(t *testing.T) {
	docs := []fetch.Doc{{URL: "u", Text: "Python 3.8 reached end-of-life on 2024–10–07 — upgrade now."}}
	ok := Item{Kind: "end_of_life", Title: "Python 3.8 is end of life", Quote: "Python 3.8 reached end-of-life on 2024-10-07 - upgrade now.", QuoteURL: "u"}
	if _, kept := Check(ok, docs); !kept {
		t.Error("typographic dashes should match plain ones")
	}
	reworded := ok
	reworded.Quote = "Python 3.8 reached its end of life on 2024-10-07"
	if _, kept := Check(reworded, docs); kept {
		t.Error("a reworded quote was accepted")
	}
	short := ok
	short.Quote = "Python"
	if _, kept := Check(short, docs); kept {
		t.Error("a quote too short to mean anything was accepted")
	}
}

// What the reader names beside a quote must be in it: the source's words,
// not the reader's, decide what code a change touches and by when.
func TestCheckBindsWhatTheReaderNamesToTheQuote(t *testing.T) {
	docs := []fetch.Doc{{URL: "https://example.com/notes", Text: "## 2.0.0\n" +
		"* Removed `Client.legacy()` in 2.0.0. Python 3.7 support ends on September 13th, 2024.\n"}}
	quote := "Removed `Client.legacy()` in 2.0.0. Python 3.7 support ends on September 13th, 2024."
	for _, tt := range []struct {
		name               string
		symbols            []string
		versions, deadline string
		wantSymbols        string
		wantVersions       string
		wantDeadline       string
	}{
		{"all of it stated", []string{"Client.legacy()", "legacy"}, "Python 3.7", "2024-09-13", "Client.legacy(),legacy", "Python 3.7", "2024-09-13"},
		{"a symbol the quote lacks", []string{"Client.legacy", "Client.session"}, "", "", "Client.legacy", "", ""},
		{"a version the quote lacks", nil, "Python 3.7, 3.8", "", "", "", ""},
		{"a date the quote lacks", nil, "2.0.0", "2025-01-01", "", "2.0.0", ""},
		{"no number to check", nil, "the next major", "", "", "the next major", ""},
	} {
		it, ok := Check(Item{Kind: "api_change", Title: "x", Quote: quote, Symbols: tt.symbols, Versions: tt.versions, Deadline: tt.deadline}, docs)
		if !ok {
			t.Fatalf("%s: dropped", tt.name)
		}
		if got := strings.Join(it.Symbols, ","); got != tt.wantSymbols || it.Versions != tt.wantVersions || it.Deadline != tt.wantDeadline {
			t.Errorf("%s: symbols %q, versions %q, deadline %q", tt.name, got, it.Versions, it.Deadline)
		}
	}
}
