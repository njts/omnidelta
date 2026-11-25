package store

import (
	"context"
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
