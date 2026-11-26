package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/njts/omnidelta/internal/model"
)

func TestDiscoveries(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	releases := model.Source{URL: "https://github.com/openai/openai-python/releases", Kind: "releases", FoundBy: "PyPI project URL Source",
		Status: model.SourceStatusOfficial, Probability: 0.91, DecidedBy: "jev-1.14.0"}
	forum := model.Source{URL: "https://www.reddit.com/r/OpenAI/", Kind: "page", FoundBy: "Exa search",
		Status: model.SourceStatusRejected, Probability: 0.09, DecidedBy: "jev-1.14.0"}
	unsure := model.Source{URL: "https://help.openai.com/", Kind: "page", Status: model.SourceStatusUnsure, Probability: 0.5}

	if err := s.SaveDiscovery(ctx, "PyPI:openai", Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{forum, unsure, releases}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDiscovery(ctx, "env:SUPPLIER_API_URL", Discovery{Coverage: model.CoverageNotFound, Note: "Name the service."}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDiscovery(ctx, "x", Discovery{Coverage: "great"}); err == nil {
		t.Error("an unknown coverage was saved")
	}

	got, err := s.Discoveries(ctx, []string{"PyPI:openai", "env:SUPPLIER_API_URL", "npm:never-looked-for"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("discoveries = %+v", got)
	}
	o := got["PyPI:openai"]
	if o.Coverage != model.CoverageWatched || len(o.Sources) != 3 || o.Sources[0].URL != releases.URL || o.Sources[1].Status != model.SourceStatusUnsure || o.CheckedAt.IsZero() {
		t.Errorf("openai = %+v", o)
	}
	if e := got["env:SUPPLIER_API_URL"]; e.Coverage != model.CoverageNotFound || e.Note != "Name the service." || len(e.Sources) != 0 {
		t.Errorf("env = %+v", e)
	}

	// Saving again replaces the sources.
	if err := s.SaveDiscovery(ctx, "PyPI:openai", Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{releases}}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Discoveries(ctx, []string{"PyPI:openai"})
	if len(got["PyPI:openai"].Sources) != 1 {
		t.Errorf("sources after saving again = %+v", got["PyPI:openai"].Sources)
	}

	// Forgetting drops the coverage and the sources.
	if err := s.ForgetDiscoveries(ctx, []string{"PyPI:openai"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Discoveries(ctx, []string{"PyPI:openai"}); len(got) != 0 {
		t.Errorf("after forgetting: %+v", got)
	}
	s.SaveDiscovery(ctx, "PyPI:openai", Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{releases}})

	// Many keys are read in chunks.
	keys := make([]string, 1000)
	for i := range keys {
		keys[i] = fmt.Sprintf("npm:p%d", i)
	}
	keys[999] = "PyPI:openai"
	if got, err := s.Discoveries(ctx, keys); err != nil || len(got) != 1 {
		t.Errorf("1000 keys: %d found, err %v", len(got), err)
	}
}

// The owner's word on a source stands: discovery finds the page again as it
// was found before, and keeps what the owner said; a refresh keeps it too.
func TestOwnerDecidedSourcesStay(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	const key = "service:mailgun"
	hit := model.Source{URL: "https://mailgun-changelog.example.net/api", Kind: "page", FoundBy: "web search",
		Status: model.SourceStatusUnsure, Probability: 0.95, DecidedBy: "jev-1.14.0"}
	other := model.Source{URL: "https://example.net/mailgun-tips", Kind: "page", FoundBy: "web search",
		Status: model.SourceStatusRejected, Probability: 0.1, DecidedBy: "jev-1.14.0"}
	coverage := func() (model.Coverage, []model.Source) {
		got, err := s.Discoveries(ctx, []string{key})
		if err != nil {
			t.Fatal(err)
		}
		return got[key].Coverage, got[key].Sources
	}
	if err := s.SaveDiscovery(ctx, key, Discovery{Coverage: model.CoverageUnsure, Note: "held", Sources: []model.Source{hit}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourceStatus(ctx, key, hit.URL, model.SourceStatusOfficial); err != nil {
		t.Fatal(err)
	}
	if c, src := coverage(); c != model.CoverageWatched || src[0].Status != model.SourceStatusOfficial || src[0].DecidedBy != OwnerDecided {
		t.Fatalf("after the owner said official: %s %+v", c, src)
	}
	// Discovery runs again and finds the same page unsure.
	if err := s.SaveDiscovery(ctx, key, Discovery{Coverage: model.CoverageUnsure, Note: "held", Sources: []model.Source{hit, other}}); err != nil {
		t.Fatal(err)
	}
	if c, src := coverage(); c != model.CoverageWatched || len(src) != 2 || src[0].URL != hit.URL || src[0].Status != model.SourceStatusOfficial {
		t.Errorf("after discovery ran again: %s %+v", c, src)
	}
	// A refresh forgets what was found, not what the owner said.
	if err := s.ForgetDiscoveries(ctx, []string{key}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDiscovery(ctx, key, Discovery{Coverage: model.CoverageNotFound, Note: "nothing found"}); err != nil {
		t.Fatal(err)
	}
	if c, src := coverage(); c != model.CoverageWatched || len(src) != 1 {
		t.Errorf("after a refresh: %s %+v", c, src)
	}
	// Rejected by the owner, the page is not watched.
	if err := s.SetSourceStatus(ctx, key, hit.URL, model.SourceStatusRejected); err != nil {
		t.Fatal(err)
	}
	if c, _ := coverage(); c != model.CoverageNotFound {
		t.Errorf("after the owner rejected it: %s", c)
	}
	if err := s.SetSourceStatus(ctx, key, "https://example.net/none", model.SourceStatusOfficial); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown source: err = %v", err)
	}
	if err := s.SetSourceStatus(ctx, key, hit.URL, model.SourceStatusUnsure); err == nil {
		t.Error("unsure was set by hand")
	}
}
