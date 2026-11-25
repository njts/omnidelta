package eol

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseFindsTheCycleInUse(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		product := strings.TrimPrefix(r.URL.Path, "/products/")
		http.ServeFile(w, r, filepath.Join("testdata", product+".json"))
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL}
	ctx := context.Background()

	for _, tt := range []struct {
		product, version string
		name, eolFrom    string
		eol              bool
	}{
		{"python", "3.8", "3.8", "2024-10-07", true},
		{"python", "3.8-slim-bullseye", "3.8", "2024-10-07", true},
		{"python", "3.8.10", "3.8", "2024-10-07", true},
		{"nodejs", "16-alpine", "16", "2023-09-11", true},
		{"nodejs", "v22.11.0", "22", "2027-04-30", false},
	} {
		r, ok, err := c.Release(ctx, tt.product, tt.version)
		if err != nil || !ok || r.Name != tt.name || r.EOLFrom != tt.eolFrom || r.IsEOL != tt.eol {
			t.Errorf("%s %s: %+v, %v, %v", tt.product, tt.version, r, ok, err)
		}
	}
	if hits != 2 {
		t.Errorf("product reads = %d, want one per product", hits)
	}

	r, _, _ := c.Release(ctx, "python", "3.8")
	if r.ProductLabel != "Python" || r.Latest != "3.8.20" || r.RecordURL() != API+"/products/python/releases/3.8" {
		t.Errorf("release = %+v, record %s", r, r.RecordURL())
	}
	// The quote is the record's own text.
	if q := r.Quote(); q != `"isEol":true,"eolFrom":"2024-10-07"` || !strings.Contains(r.Raw, q) {
		t.Errorf("quote = %q", q)
	}
	if _, ok, _ := c.Release(ctx, "python", "4.0"); ok {
		t.Error("a version with no cycle matched one")
	}
}

func TestMatchNeverTakesAShorterCycleForALongerOne(t *testing.T) {
	rels := []Release{{Name: "3.1"}, {Name: "3.16"}, {Name: "3"}}
	for v, want := range map[string]string{"3.16": "3.16", "3.16.2": "3.16", "3.1": "3.1", "3.1.4": "3.1", "3.2": "3", "31": ""} {
		r, ok := Match(rels, v)
		if r.Name != want || ok != (want != "") {
			t.Errorf("Match(%q) = %q, %v; want %q", v, r.Name, ok, want)
		}
	}
}
