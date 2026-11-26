package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

func TestCreatingAWorkspaceStartsMapping(t *testing.T) {
	srv, st, _ := newAPI(t)
	fm := srv.mapper.(*fakeMapper)
	ws := decode[model.Workspace](t, call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"njts/omnidelta-demo"}`))
	if !slices.Equal(fm.started, []int64{ws.ID}) {
		t.Fatalf("started = %v", fm.started)
	}
	// Adding the same repo again does not map it again, unless mapping failed.
	st.SaveMappedStack(context.Background(), ws.ID, "abc", nil)
	call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"njts/omnidelta-demo"}`)
	st.SetMapState(context.Background(), ws.ID, model.MapStateFailed, "boom")
	call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"njts/omnidelta-demo"}`)
	if len(fm.started) != 2 {
		t.Fatalf("started = %v, want a retry only after the failure", fm.started)
	}
	if rec := call(t, srv, http.MethodPost, "/api/workspaces/1/map", ""); rec.Code != http.StatusAccepted || len(fm.started) != 3 {
		t.Errorf("map: %d, started %v", rec.Code, fm.started)
	}
}

func TestStackEndpoints(t *testing.T) {
	srv, st, hub := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")

	// Before mapping, the stack is empty and cannot be confirmed.
	if got := decode[Stack](t, call(t, srv, http.MethodGet, "/api/workspaces/1/stack", "")); len(got.Items) != 0 || got.Items == nil {
		t.Errorf("empty stack = %+v", got)
	}
	if rec := call(t, srv, http.MethodPost, "/api/workspaces/1/stack/confirm", ""); rec.Code != http.StatusConflict {
		t.Errorf("confirm before mapping: %d", rec.Code)
	}

	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "python", Label: "Python", Version: "3.8", Direct: true},
		{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "lodash", Version: "4.17.20", Direct: true},
	})
	got := decode[Stack](t, call(t, srv, http.MethodGet, "/api/workspaces/1/stack", ""))
	if len(got.Items) != 2 || got.Workspace.MapState != model.MapStateMapped || got.Items[0].Label != "Python" {
		t.Fatalf("stack = %+v", got)
	}

	events, cancel := hub.Subscribe()
	defer cancel()
	rec := call(t, srv, http.MethodPatch, "/api/items/2", `{"state":"removed"}`)
	if it := decode[model.StackItem](t, rec); rec.Code != http.StatusOK || it.State != model.ItemStateRemoved {
		t.Errorf("remove: %d %+v", rec.Code, it)
	}
	if ev := <-events; ev.Type != EventTypeStackUpdated || ev.Item == nil || ev.Item.ID != 2 {
		t.Errorf("event = %+v", ev)
	}
	for body, code := range map[string]int{`{"state":"gone"}`: 400, `{"state":"removed","x":1}`: 400} {
		if rec := call(t, srv, http.MethodPatch, "/api/items/2", body); rec.Code != code {
			t.Errorf("PATCH %s: %d, want %d", body, rec.Code, code)
		}
	}
	if rec := call(t, srv, http.MethodPatch, "/api/items/99", `{"state":"removed"}`); rec.Code != http.StatusNotFound {
		t.Errorf("missing item: %d", rec.Code)
	}

	for body, code := range map[string]int{
		`{"kind":"service","name":"Twilio","version":"","ecosystem":""}`:        http.StatusCreated,
		`{"kind":"library","name":"left-pad","version":"1.3.0","ecosystem":""}`: http.StatusBadRequest,
		`{"kind":"gadget","name":"x","version":"","ecosystem":""}`:              http.StatusBadRequest,
		`{"kind":"service","name":"  ","version":"","ecosystem":""}`:            http.StatusBadRequest,
	} {
		if rec := call(t, srv, http.MethodPost, "/api/workspaces/1/stack/items", body); rec.Code != code {
			t.Errorf("add %s: %d, want %d", body, rec.Code, code)
		}
	}
	<-events // the added service
	if rec := call(t, srv, http.MethodPost, "/api/workspaces/9/stack/items", `{"kind":"service","name":"x","version":"","ecosystem":""}`); rec.Code != http.StatusNotFound {
		t.Errorf("add to a missing workspace: %d", rec.Code)
	}

	confirmed := decode[Stack](t, call(t, srv, http.MethodPost, "/api/workspaces/1/stack/confirm", ""))
	if confirmed.Workspace.ConfirmedAt == nil {
		t.Error("confirmedAt not set")
	}
	states := map[string]model.ItemState{}
	for _, it := range confirmed.Items {
		states[it.Name] = it.State
	}
	if states["python"] != model.ItemStateConfirmed || states["lodash"] != model.ItemStateRemoved || states["Twilio"] != model.ItemStateConfirmed {
		t.Errorf("states after confirming = %v", states)
	}
	if ev := <-events; ev.Type != EventTypeWorkspaceUpdated || ev.Workspace == nil || ev.Workspace.ConfirmedAt == nil {
		t.Errorf("confirm event = %+v", ev)
	}
}

func TestMetaListsItemKinds(t *testing.T) {
	srv, _, _ := newAPI(t)
	m := decode[Meta](t, call(t, srv, http.MethodGet, "/api/meta", ""))
	if len(m.ItemKinds) != 6 || m.ItemKinds[0].Key != "runtime" || m.ItemKinds[4].Label != "Container images" || m.ItemKinds[4].One != "Container image" {
		t.Errorf("item kinds = %+v", m.ItemKinds)
	}
}

func TestStackShowsSourcesOfConfirmedItems(t *testing.T) {
	srv, st, _ := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindRuntime, Ecosystem: "runtime", Name: "python", Version: "3.8", Direct: true},
		{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "lodash", Version: "4.17.20", Direct: true},
		{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "follow-redirects", Version: "1.16.3"},
	})
	st.SaveDiscovery(ctx, "runtime:python", store.Discovery{Coverage: model.CoverageWatched, Sources: []model.Source{
		{URL: "https://endoflife.date/python", Kind: "eol", Status: model.SourceStatusOfficial, Probability: 0.97},
		{URL: "https://forum.example/python", Kind: "page", Status: model.SourceStatusRejected, Probability: 0.05},
	}})

	// Before confirming, no item shows coverage.
	for _, it := range decode[Stack](t, call(t, srv, http.MethodGet, "/api/workspaces/1/stack", "")).Items {
		if it.Coverage != "" {
			t.Errorf("%s has coverage %q before the stack was confirmed", it.Name, it.Coverage)
		}
	}

	got := decode[Stack](t, call(t, srv, http.MethodPost, "/api/workspaces/1/stack/confirm", ""))
	if fs := srv.sources.(*fakeSources); len(fs.started) != 1 || fs.started[0] != ws.ID {
		t.Errorf("sources started for %v", fs.started)
	}
	by := map[string]model.StackItem{}
	for _, it := range got.Items {
		by[it.Name] = it
	}
	if py := by["python"]; py.Coverage != model.CoverageWatched || len(py.Sources) != 1 || py.Sources[0].URL != "https://endoflife.date/python" {
		t.Errorf("python = %+v", py)
	}
	if by["lodash"].Coverage != model.CoverageLooking {
		t.Errorf("lodash coverage = %q, want looking", by["lodash"].Coverage)
	}
	if by["follow-redirects"].Coverage != "" {
		t.Errorf("an indirect package has coverage %q", by["follow-redirects"].Coverage)
	}
}

func TestRefreshSources(t *testing.T) {
	srv, st, _ := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{
		{Kind: model.ItemKindImage, Ecosystem: "docker", Name: "python", Version: "3.8-slim", Direct: true},
	})
	st.ConfirmStack(ctx, ws.ID)
	st.SaveDiscovery(ctx, "docker:python", store.Discovery{Coverage: model.CoverageNotFound})

	got := decode[Stack](t, call(t, srv, http.MethodGet, "/api/workspaces/1/stack", ""))
	if it := got.Items[0]; it.Coverage != model.CoverageNotFound || it.EOLURL != "https://endoflife.date/python" {
		t.Fatalf("before refreshing: %+v", it)
	}
	if rec := call(t, srv, http.MethodPost, "/api/workspaces/1/sources/refresh", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("refresh: %d", rec.Code)
	}
	if fs := srv.sources.(*fakeSources); len(fs.started) != 1 {
		t.Errorf("sources started %v", fs.started)
	}
	got = decode[Stack](t, call(t, srv, http.MethodGet, "/api/workspaces/1/stack", ""))
	if got.Items[0].Coverage != model.CoverageLooking {
		t.Errorf("after refreshing: coverage %q, want looking", got.Items[0].Coverage)
	}
}

// The owner marks an unsure source official, and the item is watched from
// it; or rejects it.
func TestOwnerMarksASource(t *testing.T) {
	srv, st, _ := newAPI(t)
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, ws.ID, "abc", []model.StackItem{{Kind: model.ItemKindService, Ecosystem: "service", Name: "mailgun", Label: "Mailgun", Direct: true}})
	st.ConfirmStack(ctx, ws.ID)
	items, _ := st.StackItems(ctx, ws.ID)
	page := "https://mailgun-changelog.example.net/api"
	st.SaveDiscovery(ctx, items[0].DepKey(), store.Discovery{Coverage: model.CoverageUnsure, Note: "held",
		Sources: []model.Source{{URL: page, Kind: "page", FoundBy: "web search", Status: model.SourceStatusUnsure, Probability: 0.95}}})
	path := "/api/items/" + strconv.FormatInt(items[0].ID, 10) + "/source"

	it := decode[model.StackItem](t, call(t, srv, http.MethodPatch, path, `{"url":"`+page+`","status":"official"}`))
	if it.Coverage != model.CoverageWatched || len(it.Sources) != 1 || it.Sources[0].Status != model.SourceStatusOfficial || it.Sources[0].DecidedBy != store.OwnerDecided {
		t.Errorf("after official: %+v", it)
	}
	for body, code := range map[string]int{
		`{"url":"` + page + `","status":"unsure"}`:                    http.StatusBadRequest,
		`{"url":"https://example.net/elsewhere","status":"official"}`: http.StatusNotFound,
	} {
		if rec := call(t, srv, http.MethodPatch, path, body); rec.Code != code {
			t.Errorf("%s: %d, want %d", body, rec.Code, code)
		}
	}
	if rec := call(t, srv, http.MethodPatch, "/api/items/999/source", `{"url":"x","status":"official"}`); rec.Code != http.StatusNotFound {
		t.Errorf("unknown item: %d", rec.Code)
	}
	it = decode[model.StackItem](t, call(t, srv, http.MethodPatch, path, `{"url":"`+page+`","status":"rejected"}`))
	if it.Coverage != model.CoverageNotFound || len(it.Sources) != 0 {
		t.Errorf("after rejected: %+v", it)
	}
}
