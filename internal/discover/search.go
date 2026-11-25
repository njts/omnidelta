package discover

import (
	"context"
	"net/http"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/model"
)

// Exa searches the web through the Exa connector.
type Exa struct {
	GW *gateway.Client
}

// Search returns up to n results for query.
func (e *Exa) Search(ctx context.Context, query string, n int) ([]Hit, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	in := map[string]any{"query": query, "numResults": n, "type": "auto", "stream": false}
	var out struct {
		Results []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"results"`
	}
	if err := e.GW.JSON(ctx, "exa", http.MethodPost, "/search", in, &out); err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(out.Results))
	for _, r := range out.Results {
		if isHTTP(r.URL) {
			hits = append(hits, Hit{URL: r.URL, Title: r.Title})
		}
	}
	return hits, nil
}

// searchQuery is what to search for when nothing else found a source.
func searchQuery(it model.StackItem) string {
	switch it.Kind {
	case model.ItemKindService:
		return it.Label + " API changelog and deprecations"
	case model.ItemKindPlatform:
		return it.Label + " changelog"
	case model.ItemKindLibrary:
		return it.Name + " " + it.Ecosystem + " package changelog"
	case model.ItemKindAction:
		return it.Name + " GitHub Action releases"
	}
	return it.Label + " release notes and end of life"
}

func (f *Finder) searchCandidates(ctx context.Context, it model.StackItem) []candidate {
	hits, err := f.Search.Search(ctx, searchQuery(it), 5)
	if err != nil {
		return nil
	}
	out := make([]candidate, 0, len(hits))
	for _, h := range hits {
		out = append(out, candidate{url: h.URL, kind: "page", title: h.Title, foundBy: "web search"})
	}
	return out
}
