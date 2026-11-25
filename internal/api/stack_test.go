package api

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/njts/omnidelta/internal/model"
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
