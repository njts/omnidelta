package store

import (
	"context"
	"errors"
	"testing"

	"github.com/njts/omnidelta/internal/model"
)

func lib(name, version string, line int) model.StackItem {
	return model.StackItem{Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: name, Version: version, Direct: true,
		Evidence: []model.Evidence{{File: "web/package.json", Line: line}}}
}

func states(t *testing.T, s *Store, wsID int64) map[string]model.StackItem {
	t.Helper()
	items, err := s.StackItems(context.Background(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.StackItem{}
	for _, it := range items {
		out[it.Name+"@"+it.Version] = it
	}
	return out
}

func TestSaveMappedStackKeepsDecisions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")

	first := []model.StackItem{lib("lodash", "4.17.20", 13), lib("axios", "0.21.1", 12), lib("left-pad", "1.3.0", 14)}
	got, err := s.SaveMappedStack(ctx, ws.ID, "aaa", first)
	if err != nil {
		t.Fatal(err)
	}
	if got.MapState != model.MapStateMapped || got.CommitSHA != "aaa" || got.MappedAt == nil {
		t.Fatalf("workspace after mapping = %+v", got)
	}
	now := states(t, s, ws.ID)
	if _, err := s.SetStackItemState(ctx, now["lodash@4.17.20"].ID, model.ItemStateRemoved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStackItemState(ctx, now["axios@0.21.1"].ID, model.ItemStateConfirmed); err != nil {
		t.Fatal(err)
	}
	added, err := s.AddStackItem(ctx, model.StackItem{WorkspaceID: ws.ID, Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "express", Version: "4.18.2"})
	if err != nil {
		t.Fatal(err)
	}

	// The second mapping no longer finds left-pad, finds a new package, and
	// finds the one added by hand.
	second := []model.StackItem{lib("lodash", "4.17.20", 20), lib("axios", "0.21.1", 21), lib("chalk", "5.3.0", 22), lib("express", "4.18.2", 23)}
	if _, err := s.SaveMappedStack(ctx, ws.ID, "bbb", second); err != nil {
		t.Fatal(err)
	}
	now = states(t, s, ws.ID)
	if len(now) != 4 {
		t.Fatalf("items after the second mapping = %v", now)
	}
	if _, ok := now["left-pad@1.3.0"]; ok {
		t.Error("an item the mapper no longer finds was kept")
	}
	for name, want := range map[string]model.ItemState{
		"lodash@4.17.20": model.ItemStateRemoved, "axios@0.21.1": model.ItemStateConfirmed,
		"chalk@5.3.0": model.ItemStateProposed, "express@4.18.2": model.ItemStateConfirmed,
	} {
		if got := now[name].State; got != want {
			t.Errorf("%s state = %s, want %s", name, got, want)
		}
	}
	ex := now["express@4.18.2"]
	if ex.ID != added.ID || !ex.Added || len(ex.Evidence) != 1 || ex.Evidence[0].Line != 23 {
		t.Errorf("the hand-added item = %+v, want the same row with the mapper's evidence", ex)
	}
	if now["lodash@4.17.20"].Evidence[0].Line != 20 {
		t.Errorf("evidence was not refreshed: %+v", now["lodash@4.17.20"].Evidence)
	}
}

func TestSaveMappedStackRejectsBadItems(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	if _, err := s.SaveMappedStack(ctx, ws.ID, "aaa", []model.StackItem{lib("ok", "1.0.0", 1)}); err != nil {
		t.Fatal(err)
	}
	bad := []model.StackItem{lib("fine", "1.0.0", 1), {Kind: "gadget", Ecosystem: "npm", Name: "x"}}
	if _, err := s.SaveMappedStack(ctx, ws.ID, "bbb", bad); err == nil {
		t.Fatal("an unknown kind was saved")
	}
	// The failed save changed nothing.
	now := states(t, s, ws.ID)
	if len(now) != 1 || now["ok@1.0.0"].ID == 0 {
		t.Fatalf("items after a failed save = %v", now)
	}
	w, _ := s.Workspace(ctx, ws.ID)
	if w.CommitSHA != "aaa" {
		t.Fatalf("commit after a failed save = %q", w.CommitSHA)
	}
}

func TestConfirmStack(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	s.SaveMappedStack(ctx, ws.ID, "aaa", []model.StackItem{lib("a", "1", 1), lib("b", "1", 2)})
	now := states(t, s, ws.ID)
	s.SetStackItemState(ctx, now["b@1"].ID, model.ItemStateRemoved)

	got, err := s.ConfirmStack(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ConfirmedAt == nil {
		t.Error("confirmedAt not set")
	}
	now = states(t, s, ws.ID)
	if now["a@1"].State != model.ItemStateConfirmed || now["b@1"].State != model.ItemStateRemoved {
		t.Errorf("states after confirming = %s, %s", now["a@1"].State, now["b@1"].State)
	}
	if _, err := s.ConfirmStack(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("confirming a missing workspace: err = %v", err)
	}
}

func TestAddStackItem(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	s.SaveMappedStack(ctx, ws.ID, "aaa", []model.StackItem{lib("lodash", "4.17.20", 13)})

	for name, it := range map[string]model.StackItem{
		"unknown kind":         {WorkspaceID: ws.ID, Kind: "gadget", Name: "x"},
		"no name":              {WorkspaceID: ws.ID, Kind: model.ItemKindService, Name: "  "},
		"library, no registry": {WorkspaceID: ws.ID, Kind: model.ItemKindLibrary, Name: "x"},
	} {
		if _, err := s.AddStackItem(ctx, it); err == nil {
			t.Errorf("%s: added", name)
		}
	}
	if _, err := s.AddStackItem(ctx, model.StackItem{WorkspaceID: 999, Kind: model.ItemKindService, Name: "Twilio"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown workspace: err = %v", err)
	}

	svc, err := s.AddStackItem(ctx, model.StackItem{WorkspaceID: ws.ID, Kind: model.ItemKindService, Name: "Twilio"})
	if err != nil {
		t.Fatal(err)
	}
	if svc.Ecosystem != "service" || svc.Label != "Twilio" || svc.State != model.ItemStateConfirmed || !svc.Added {
		t.Errorf("added service = %+v", svc)
	}

	// Adding what the mapper already found confirms it.
	again, err := s.AddStackItem(ctx, model.StackItem{WorkspaceID: ws.ID, Kind: model.ItemKindLibrary, Ecosystem: "npm", Name: "lodash", Version: "4.17.20"})
	if err != nil {
		t.Fatal(err)
	}
	if again.State != model.ItemStateConfirmed || again.Added || len(again.Evidence) != 1 {
		t.Errorf("re-added mapped item = %+v", again)
	}
}

func TestSetMapState(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	if ws.MapState != model.MapStateNone {
		t.Fatalf("new workspace map state = %q", ws.MapState)
	}
	got, err := s.SetMapState(ctx, ws.ID, model.MapStateFailed, "GitHub said 404")
	if err != nil {
		t.Fatal(err)
	}
	if got.MapState != model.MapStateFailed || got.MapError != "GitHub said 404" {
		t.Errorf("after failing = %+v", got)
	}
	if list, _ := s.WorkspacesInState(ctx, model.MapStateFailed); len(list) != 1 || list[0].ID != ws.ID {
		t.Errorf("failed workspaces = %+v", list)
	}
	got, _ = s.SetMapState(ctx, ws.ID, model.MapStateMapping, "")
	if got.MapError != "" {
		t.Errorf("error kept after restarting: %q", got.MapError)
	}
	if _, err := s.SetMapState(ctx, 999, model.MapStateMapping, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing workspace: err = %v", err)
	}
	if _, err := s.SetStackItemState(ctx, 999, model.ItemStateRemoved); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing item: err = %v", err)
	}
	if _, err := s.SetStackItemState(ctx, 1, "gone"); err == nil {
		t.Error("an unknown item state was accepted")
	}
}
