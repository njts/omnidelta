package fix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/fly"
	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/workers"
	"github.com/njts/omnidelta/internal/workspace"
)

// fakeHub is GitHub through the connector: it records what it was asked
// and refuses merges when refuse is set. on, when set, runs as each call
// arrives, before it is answered.
type fakeHub struct {
	mu     sync.Mutex
	calls  []string
	refuse bool
	on     func(method, path string)
}

func (f *fakeHub) server(t *testing.T) *github.Client {
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"connections":[{"id":"g","provider":"github","gateway_base_url":%q}]}`, srv.URL+"/gw")
	})
	mux.HandleFunc("GET /gw/user", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"login":"njts"}`) })
	mux.HandleFunc("GET /gw/repos/njts/demo", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"default_branch":"main","owner":{"login":"njts"},"permissions":{"push":true}}`)
	})
	mux.HandleFunc("/gw/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/gw")+" "+string(b))
		refuse, on := f.refuse, f.on
		f.mu.Unlock()
		if on != nil {
			on(r.Method, strings.TrimPrefix(r.URL.Path, "/gw"))
		}
		switch {
		case r.URL.Path == "/gw/graphql":
			io.WriteString(w, `{"data":{"markPullRequestReadyForReview":{"pullRequest":{"isDraft":false}}}}`)
		case strings.HasSuffix(r.URL.Path, "/merge") && refuse:
			http.Error(w, `{"message":"Required status check is expected"}`, http.StatusMethodNotAllowed)
		case strings.HasSuffix(r.URL.Path, "/merge"):
			io.WriteString(w, `{"sha":"m3rg3d","merged":true,"message":"Pull Request successfully merged"}`)
		default:
			http.NotFound(w, r)
		}
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &github.Client{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}}
}

func TestShipMergesOnlyWhatTheTestsPassed(t *testing.T) {
	yes, no := true, false
	for _, tt := range []struct {
		name    string
		passed  *bool
		left    []string // tested files the commit could not include
		refuse  bool
		col     model.Column
		merged  bool
		stepHas string
	}{
		{"tests passed", &yes, nil, false, model.ColumnDone, true, "Merged after the tests passed"},
		{"tests failed", &no, nil, false, model.ColumnNeedsYou, false, "the tests failed after the change"},
		{"no tests", nil, nil, false, model.ColumnNeedsYou, false, "no tests to run"},
		{"workflow left out", &yes, []string{".github/workflows/ci.yml"}, false, model.ColumnNeedsYou, false, "lacks the change to .github/workflows/ci.yml"},
		{"merge refused", &yes, nil, true, model.ColumnNeedsYou, false, "branch protection"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			ctx := context.Background()
			ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
			ws, _ = st.SetReportOnly(ctx, ws.ID, false)
			ws, _ = st.SetAutoUpdate(ctx, ws.ID, true)
			card, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "openai 1.0 renames ChatCompletion", Kind: model.KindAPIChange,
				Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnInReview})
			run, _ := st.StartRun(ctx, card.ID, "Drafting")
			st.FinishRun(ctx, run, store.RunEnd{Step: "Opened", PRNumber: 5, PRNodeID: "PR_node5", HeadSHA: "t3st3d", TestsPassed: tt.passed})

			hub := &fakeHub{refuse: tt.refuse}
			gh := hub.server(t)
			w, err := gh.ForOwnedRepo(ctx, "njts", "demo", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Service{Store: st, GitHub: gh, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
				running: map[int64]bool{}, deploying: map[int64]bool{}}
			s.ship(ctx, w, card, ws.ID, false, run, github.PullRequest{Number: 5, NodeID: "PR_node5"}, "t3st3d", tt.passed, tt.left)

			got, _ := st.Card(ctx, card.ID)
			if got.Column != tt.col || !strings.Contains(got.Work.Step, tt.stepHas) {
				t.Errorf("card in %s, step %q", got.Column, got.Work.Step)
			}
			if (got.Work.MergedSHA == "m3rg3d") != tt.merged {
				t.Errorf("merged sha %q", got.Work.MergedSHA)
			}
			var merge string
			for _, c := range hub.calls {
				if strings.Contains(c, "/merge") {
					merge = c
				}
			}
			switch {
			case tt.passed == nil || !*tt.passed || len(tt.left) > 0:
				if len(hub.calls) != 0 {
					t.Errorf("GitHub was asked %v", hub.calls)
				}
			default:
				// Out of draft first, then a merge of exactly the tested commit.
				if !strings.HasPrefix(hub.calls[0], "POST /graphql") || !strings.Contains(hub.calls[0], "PR_node5") {
					t.Errorf("first call %q", hub.calls[0])
				}
				var body map[string]string
				json.Unmarshal([]byte(merge[strings.Index(merge, "{"):]), &body)
				if body["sha"] != "t3st3d" || body["merge_method"] != "squash" {
					t.Errorf("merge %q", merge)
				}
			}
		})
	}
}

// flyMachine is a deploy worker that runs nothing and records the commands.
type flyMachine struct {
	mu   sync.Mutex
	cmds []string
}

func (m *flyMachine) Run(ctx context.Context, env []string, dir string, stdin io.Reader, name string, args ...string) (workers.Output, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cmds = append(m.cmds, strings.Join(append([]string{name}, args...), " "))
	return workers.Output{}, nil
}

func (m *flyMachine) Delete(ctx context.Context) error { return nil }

func (m *flyMachine) deployedTo() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var apps []string
	for _, c := range m.cmds {
		if i := strings.Index(c, " deploy --remote-only --yes -a "); i >= 0 {
			apps = append(apps, strings.Fields(c[i+len(" deploy --remote-only --yes -a "):])[0])
		}
	}
	return apps
}

type flyFactory struct{ m *flyMachine }

func (f flyFactory) New(ctx context.Context, name string, allow []string) (workers.Machine, error) {
	return f.m, nil
}

type dirFetcher struct{ dir string }

func (f dirFetcher) Fetch(ctx context.Context, owner, repo string) (workspace.Snapshot, error) {
	return workspace.Snapshot{Dir: f.dir, SHA: "m3rg3d"}, nil
}

// The owner's switches stop an update that is already running: ship reads
// the app and the settings again before each step that cannot be undone,
// and deploys to the Fly.io app linked at that moment.
func TestShipFollowsWhatTheOwnerChangesWhileAnUpdateRuns(t *testing.T) {
	yes := true
	for _, tt := range []struct {
		name     string
		auto     bool // Auto-update started the run on its own
		paused   bool
		before   func(*store.Store, int64) // before ship starts
		at       string                    // a GitHub call: change is made as it arrives
		change   func(*store.Store, int64)
		merged   bool
		col      model.Column
		deployed []string
		stepHas  string
	}{
		{name: "nothing changes", merged: true, col: model.ColumnDone, deployed: []string{"demo-app"}, stepHas: "Merged after the tests passed"},
		{name: "Auto-update turned off", before: autoOff, col: model.ColumnNeedsYou, stepHas: "Auto-update was turned off"},
		{name: "Watch turned off", before: watchOff, col: model.ColumnNeedsYou, stepHas: "Auto-update was turned off"},
		{name: "paused, an update the agent started", auto: true, paused: true, col: model.ColumnNeedsYou, stepHas: "the agent was paused"},
		{name: "paused, an update a person started", paused: true, merged: true, col: model.ColumnDone, deployed: []string{"demo-app"}},
		{name: "turned off while the pull request leaves draft", at: "/graphql", change: autoOff, col: model.ColumnNeedsYou, stepHas: "Auto-update was turned off"},
		{name: "turned off as it merges", at: "/merge", change: autoOff, merged: true, col: model.ColumnDone, stepHas: "Not deployed: Auto-update was turned off"},
		{name: "linked to another app as it merges", at: "/merge", change: relink, merged: true, col: model.ColumnDone, deployed: []string{"other-app"}},
		{name: "unlinked as it merges", at: "/merge", change: unlink, merged: true, col: model.ColumnDone},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			ctx := context.Background()
			ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
			st.SetReportOnly(ctx, ws.ID, false)
			st.SetAutoUpdate(ctx, ws.ID, true)
			ws, _ = st.SetFlyApp(ctx, ws.ID, "demo-app", "", "user")
			card, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "openai 1.0 renames ChatCompletion", Kind: model.KindAPIChange,
				Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnInReview})
			run, _ := st.StartRun(ctx, card.ID, "Drafting")
			st.FinishRun(ctx, run, store.RunEnd{Step: "Opened", PRNumber: 5, PRNodeID: "PR_node5", HeadSHA: "t3st3d", TestsPassed: &yes})
			if tt.before != nil {
				tt.before(st, ws.ID)
			}

			hub := &fakeHub{}
			if tt.at != "" {
				hub.on = func(method, path string) {
					if strings.HasSuffix(path, tt.at) {
						tt.change(st, ws.ID)
					}
				}
			}
			gh := hub.server(t)
			w, err := gh.ForOwnedRepo(ctx, "njts", "demo", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			token := filepath.Join(t.TempDir(), "fly_token")
			os.WriteFile(token, []byte("FlyV1 dummy\n"), 0o600)
			m := &flyMachine{}
			s := &Service{Store: st, GitHub: gh, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
				running: map[int64]bool{}, deploying: map[int64]bool{},
				Fetch:    dirFetcher{t.TempDir()},
				Deployer: &workers.Deployer{Factory: flyFactory{m}, TokenFile: token},
				Fly:      &fly.Client{TokenFile: token},
				Options: func() model.AgentSettings {
					o := model.DefaultAgentSettings()
					o.Paused = tt.paused
					return o
				}}
			s.ship(ctx, w, card, ws.ID, tt.auto, run, github.PullRequest{Number: 5, NodeID: "PR_node5"}, "t3st3d", &yes, nil)

			got, _ := st.Card(ctx, card.ID)
			if got.Column != tt.col || !strings.Contains(got.Work.Step, tt.stepHas) {
				t.Errorf("card in %s, step %q", got.Column, got.Work.Step)
			}
			if (got.Work.MergedSHA == "m3rg3d") != tt.merged {
				t.Errorf("merged sha %q", got.Work.MergedSHA)
			}
			if d := m.deployedTo(); strings.Join(d, ",") != strings.Join(tt.deployed, ",") {
				t.Errorf("deployed to %v, want %v", d, tt.deployed)
			}
		})
	}
}

func autoOff(st *store.Store, id int64)  { st.SetAutoUpdate(context.Background(), id, false) }
func watchOff(st *store.Store, id int64) { st.SetWatching(context.Background(), id, false) }
func relink(st *store.Store, id int64)   { st.SetFlyApp(context.Background(), id, "other-app", "", "user") }
func unlink(st *store.Store, id int64)   { st.SetFlyApp(context.Background(), id, "", "", "user") }

func TestAutoUpdateTakesTheMostUrgentCardAndWaitsAfterAFailure(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
	st.SetReportOnly(ctx, ws.ID, false)
	st.SetAutoUpdate(ctx, ws.ID, true)
	add := func(title string, v model.Verdict, col model.Column) model.Card {
		c, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: title, Kind: model.KindAPIChange, Verdict: v, Confidence: 0.9, Column: col})
		return c
	}
	add("worth doing", model.VerdictWorthImplementing, model.ColumnNew)
	breaking := add("breaking", model.VerdictBreaking, model.ColumnNew)
	add("unsure", model.VerdictBreaking, model.ColumnNeedsYou)
	add("ignored", model.VerdictIgnore, model.ColumnNew)

	next, err := st.NextAutoUpdate(ctx, ws.ID, model.Kinds)
	if err != nil || next.ID != breaking.ID {
		t.Fatalf("next = %q, %v", next.Title, err)
	}
	// Settings that let Auto-update apply security fixes only leave API changes to a person.
	if _, err := st.NextAutoUpdate(ctx, ws.ID, []model.Kind{model.KindSecurity}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("with security fixes only, an API change was taken: %v", err)
	}
	// A failed update makes the app wait.
	run, _ := st.StartRun(ctx, breaking.ID, "Drafting")
	st.FinishRun(ctx, run, store.RunEnd{Failed: true, Error: "boom"})
	if failed, _ := st.FailedSince(ctx, ws.ID, time.Now().Add(-time.Hour)); !failed {
		t.Error("a failure an instant ago is not seen")
	}
	next, err = st.NextAutoUpdate(ctx, ws.ID, model.Kinds)
	if err != nil || next.Title != "worth doing" {
		t.Errorf("after the breaking card was tried: %q, %v", next.Title, err)
	}
}
