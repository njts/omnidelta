package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

type fakeShip struct{ auto atomic.Int32 }

func (f *fakeShip) DeployNow(model.Workspace) error { return nil }
func (f *fakeShip) Launch(model.Workspace) error    { return nil }
func (f *fakeShip) AutoUpdate(context.Context)      { f.auto.Add(1) }

func newAppsAPI(t *testing.T) (*Server, *store.Store, *fakeMapper) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mapper := &fakeMapper{}
	repos := func(context.Context) ([]github.UserRepo, error) {
		return []github.UserRepo{
			{Owner: "njts", Name: "shop", DefaultBranch: "main", PushedAt: time.Now()},
			{Owner: "njts", Name: "blog", DefaultBranch: "main", PushedAt: time.Now().Add(-time.Hour)},
			{Owner: "njts", Name: "old", Archived: true},
		}, nil
	}
	owners := fakeOwners{owned: map[string]bool{"njts/shop": true, "njts/blog": true}}
	srv := New(Config{Store: st, Hub: NewHub(), Mapper: mapper, Owners: owners, Repos: repos, Ship: &fakeShip{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"})
	return srv, st, mapper
}

func TestAppsListsTheUsersReposAndTheirSwitches(t *testing.T) {
	srv, st, mapper := newAppsAPI(t)
	ctx := context.Background()

	apps := decode[Apps](t, call(t, srv, http.MethodGet, "/api/apps", ""))
	if len(apps.Apps) != 2 || apps.Apps[0].Repo.Name != "shop" || apps.Apps[0].Workspace != nil || apps.Fly.Ready {
		t.Fatalf("apps = %+v", apps)
	}

	// Auto-update needs Watch first.
	if rec := call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"autoUpdate":false}`); rec.Code != http.StatusConflict {
		t.Errorf("changing an unwatched app = %d", rec.Code)
	}
	// Watching adds the repo and maps it.
	rec := call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"watching":true}`)
	app := decode[App](t, rec)
	if rec.Code != http.StatusOK || app.Workspace == nil || !app.Workspace.Watching || app.Workspace.ReportOnly || len(mapper.started) != 1 {
		t.Fatalf("watch = %d %+v, mapped %v", rec.Code, app.Workspace, mapper.started)
	}
	ws := *app.Workspace

	// Auto-update on, then Watch off turns Auto-update off too.
	app = decode[App](t, call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"autoUpdate":true}`))
	if !app.Workspace.AutoUpdate || !waitFor(func() bool { return srv.ship.(*fakeShip).auto.Load() > 0 }) {
		t.Errorf("auto-update on = %+v", app.Workspace)
	}
	app = decode[App](t, call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"watching":false}`))
	if app.Workspace.Watching || app.Workspace.AutoUpdate {
		t.Errorf("watch off = %+v", app.Workspace)
	}

	// A Fly.io app name is checked, and linked by the user's choice.
	if rec := call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"flyApp":"Not a name!"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad fly app = %d", rec.Code)
	}
	app = decode[App](t, call(t, srv, http.MethodPatch, "/api/apps/njts/shop", `{"flyApp":"shop-api"}`))
	if app.Workspace.FlyApp != "shop-api" || app.Workspace.FlySource != "chosen" {
		t.Errorf("fly link = %+v", app.Workspace)
	}

	// A report-only repo cannot update itself.
	other, _ := st.CreateWorkspace(ctx, "pallets", "flask")
	if rec := call(t, srv, http.MethodPatch, "/api/apps/pallets/flask", `{"autoUpdate":true}`); rec.Code != http.StatusConflict {
		t.Errorf("auto-update on someone else's repo = %d", rec.Code)
	}
	apps = decode[Apps](t, call(t, srv, http.MethodGet, "/api/apps", ""))
	if len(apps.Others) != 1 || apps.Others[0].Workspace.ID != other.ID {
		t.Errorf("others = %+v", apps.Others)
	}
	_ = ws
}

func TestUpdatesListYourOwnAppsFirst(t *testing.T) {
	srv, st, _ := newAppsAPI(t)
	ctx := context.Background()
	mine, _ := st.CreateWorkspace(ctx, "njts", "shop")
	st.SetReportOnly(ctx, mine.ID, false)
	theirs, _ := st.CreateWorkspace(ctx, "pallets", "flask")
	st.SaveMappedStack(ctx, mine.ID, "abc", []model.StackItem{{Kind: model.ItemKindLibrary, Ecosystem: "PyPI", Name: "openai", Label: "openai", Version: "0.28.1", Direct: true}})
	st.ConfirmStack(ctx, mine.ID)
	add := func(ws int64, title string, v model.Verdict, col model.Column) {
		st.InsertCard(ctx, model.Card{WorkspaceID: ws, Title: title, Kind: model.KindAPIChange, Verdict: v, Confidence: 0.9, Column: col,
			Dependency: "PyPI:openai", Target: "1.0.0"})
	}
	add(theirs.ID, "breaking for them", model.VerdictBreaking, model.ColumnNew)
	add(mine.ID, "worth doing for me", model.VerdictWorthImplementing, model.ColumnNew)
	add(mine.ID, "skipped", model.VerdictBreaking, model.ColumnDismissed)

	u := decode[Updates](t, call(t, srv, http.MethodGet, "/api/updates", ""))
	if len(u.Apps) != 2 || u.Apps[0].Workspace.Repo != "shop" || len(u.Apps[0].Updates) != 1 {
		t.Fatalf("updates = %+v", u)
	}
	first := u.Apps[0].Updates[0]
	if first.Name != "openai" || first.Current != "0.28.1" || first.Card.Target != "1.0.0" {
		t.Errorf("row = %+v", first)
	}
}

// waitFor polls a condition a goroutine sets, for up to a second.
func waitFor(ok func() bool) bool {
	for range 100 {
		if ok() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestTheBoardGetsClosedUpdatesAndMovesWholeUpgrades(t *testing.T) {
	srv, st, _ := newAppsAPI(t)
	ctx := context.Background()
	shop, _ := st.CreateWorkspace(ctx, "njts", "shop")
	st.SetReportOnly(ctx, shop.ID, false)
	st.ConfirmStack(ctx, shop.ID)
	quiet, _ := st.CreateWorkspace(ctx, "njts", "quiet")
	st.SetReportOnly(ctx, quiet.ID, false)
	st.ConfirmStack(ctx, quiet.ID)
	add := func(ws int64, title, target string, v model.Verdict, col model.Column) model.Card {
		c, err := st.InsertCard(ctx, model.Card{WorkspaceID: ws, Title: title, Kind: model.KindAPIChange, Verdict: v, Confidence: 0.9,
			Column: col, Dependency: "PyPI:openai", Target: target})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	lead := add(shop.ID, "client renamed", "1.0.0", model.VerdictBreaking, model.ColumnNeedsYou)
	add(shop.ID, "errors moved", "1.0.0", model.VerdictWorthImplementing, model.ColumnNeedsYou)
	add(shop.ID, "merged earlier", "0.9.0", model.VerdictWorthImplementing, model.ColumnDone)
	add(quiet.ID, "merged", "1.0.0", model.VerdictWorthImplementing, model.ColumnDone)

	plain := decode[Updates](t, call(t, srv, http.MethodGet, "/api/updates", ""))
	if len(plain.Apps) != 1 || len(plain.Apps[0].Closed) != 0 {
		t.Fatalf("without ?closed=1: %+v", plain)
	}
	board := decode[Updates](t, call(t, srv, http.MethodGet, "/api/updates?closed=1", ""))
	if len(board.Apps) != 2 || len(board.Apps[0].Closed) != 1 || board.Apps[1].Workspace.Repo != "quiet" || len(board.Apps[1].Closed) != 1 {
		t.Fatalf("with ?closed=1, want both apps with their closed updates: %+v", board)
	}

	// Skipping the upgrade skips both of its changes.
	rec := call(t, srv, http.MethodPost, fmt.Sprintf("/api/cards/%d/move", lead.ID), `{"column":"dismissed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	after := decode[Updates](t, call(t, srv, http.MethodGet, "/api/updates?closed=1", ""))
	for _, a := range after.Apps {
		if a.Workspace.Repo == "shop" && (len(a.Updates) != 0 || len(a.Closed) != 3) {
			t.Errorf("after skipping: %d open, %d closed; want 0 and 3", len(a.Updates), len(a.Closed))
		}
	}
}

func TestAgentSaysWhatItWatches(t *testing.T) {
	srv, st, _ := newAppsAPI(t)
	ctx := context.Background()
	st.CreateWorkspace(ctx, "njts", "shop")
	got := decode[Agent](t, call(t, srv, http.MethodGet, "/api/agent", ""))
	if got.Apps != 1 || got.Busy == nil {
		t.Errorf("agent = %+v, want 1 watched app and a list of work in progress", got)
	}
}

func TestAgentSettingsAreReadKeptAndChecked(t *testing.T) {
	srv, st, _ := newAppsAPI(t)
	got := decode[model.AgentSettings](t, call(t, srv, http.MethodGet, "/api/settings/agent", ""))
	if got.FixModel != "claude-opus-5-5" || got.CheckHours != 1 || got.Paused {
		t.Fatalf("defaults = %+v", got)
	}
	got.Paused, got.CheckHours, got.ReaderModel = true, 6, "claude-sonnet-5-5"
	body, _ := json.Marshal(got)
	if rec := call(t, srv, http.MethodPut, "/api/settings/agent", string(body)); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	kept, _ := st.AgentSettings(context.Background())
	if !kept.Paused || kept.CheckHours != 6 || kept.ReaderModel != "claude-sonnet-5-5" {
		t.Errorf("kept = %+v", kept)
	}
	agent := decode[Agent](t, call(t, srv, http.MethodGet, "/api/agent", ""))
	if !agent.Paused || agent.CheckHours != 6 {
		t.Errorf("the agent says paused=%v every %dh, want paused every 6h", agent.Paused, agent.CheckHours)
	}
	got.CheckHours = 2
	body, _ = json.Marshal(got)
	if rec := call(t, srv, http.MethodPut, "/api/settings/agent", string(body)); rec.Code != http.StatusBadRequest {
		t.Errorf("every 2 hours: %d, want 400", rec.Code)
	}
}
