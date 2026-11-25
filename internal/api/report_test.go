package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// fakeOwners owns the repos listed, and fails for the ones in fail.
type fakeOwners struct {
	owned map[string]bool
	fail  map[string]bool
}

func (f fakeOwners) Owns(_ context.Context, owner, repo string) (bool, error) {
	if f.fail[owner+"/"+repo] {
		return false, errors.New("github is down")
	}
	return f.owned[owner+"/"+repo], nil
}

type fakeFixes struct{ started []int64 }

func (f *fakeFixes) Start(id int64) bool {
	f.started = append(f.started, id)
	return true
}

func TestReposYouDoNotOwnAreReportOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owners := fakeOwners{owned: map[string]bool{"njts/omnidelta-demo": true}, fail: map[string]bool{"njts/flaky": true}}
	fixes := &fakeFixes{}
	srv := New(Config{Store: st, Hub: NewHub(), Mapper: &fakeMapper{}, Fixes: fixes, Owners: owners,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"})

	for _, tt := range []struct {
		repo       string
		reportOnly bool
	}{
		{"njts/omnidelta-demo", false},
		{"pallets/flask", true},
		{"njts/flaky", true}, // a new repo whose owner cannot be told
	} {
		rec := call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"`+tt.repo+`"}`)
		if ws := decode[model.Workspace](t, rec); rec.Code != http.StatusCreated || ws.ReportOnly != tt.reportOnly {
			t.Errorf("%s: %d, report-only %v", tt.repo, rec.Code, ws.ReportOnly)
		}
	}

	// A repo seen before keeps its mode when the check fails.
	ctx := context.Background()
	demo, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SaveMappedStack(ctx, demo.ID, "abc", nil)
	owners.fail["njts/omnidelta-demo"] = true
	if ws := decode[model.Workspace](t, call(t, srv, http.MethodPost, "/api/workspaces", `{"repo":"njts/omnidelta-demo"}`)); ws.ReportOnly {
		t.Error("a failed check made an owned repo report-only")
	}

	// Nothing is drafted for a repo the user does not own.
	flask, _ := st.CreateWorkspace(ctx, "pallets", "flask")
	c := addCard(t, st, flask.ID, model.Card{Title: "Werkzeug 3 removes url_quote", Kind: model.KindAPIChange,
		Verdict: model.VerdictBreaking, Confidence: 0.9})
	if rec := call(t, srv, http.MethodPost, "/api/cards/1/move", `{"column":"do_it"}`); rec.Code != http.StatusOK {
		t.Fatalf("move = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, srv, http.MethodPost, "/api/cards/1/fix", ""); rec.Code != http.StatusConflict {
		t.Errorf("fix on a report-only repo = %d %s", rec.Code, rec.Body)
	}
	if len(fixes.started) != 0 {
		t.Errorf("fixes started for card %d: %v", c.ID, fixes.started)
	}
	// An owned repo's card gets its fix.
	d := addCard(t, st, demo.ID, model.Card{Title: "openai 1.0 renames ChatCompletion", Kind: model.KindAPIChange,
		Verdict: model.VerdictBreaking, Confidence: 0.9})
	call(t, srv, http.MethodPost, "/api/cards/2/move", `{"column":"do_it"}`)
	if len(fixes.started) != 1 || fixes.started[0] != d.ID {
		t.Errorf("fixes started = %v", fixes.started)
	}
}
