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
	for path, answer := range map[string]string{
		"njts/secret-app":  `{"default_branch":"main","private":true,"visibility":"private","owner":{"login":"njts"},"permissions":{"push":true}}`,
		"njts/inner-app":   `{"default_branch":"main","private":true,"visibility":"internal","owner":{"login":"njts"},"permissions":{"push":true}}`,
		"njts/private-lib": `{"private":true,"visibility":"private","owner":{"login":"njts"}}`,
		"up/public-lib":    `{"private":false,"visibility":"public","owner":{"login":"up"}}`,
	} {
		mux.HandleFunc("GET /gw/repos/"+path, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, answer) })
	}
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
		notHeld bool // another update held the app
	}{
		{"tests passed", &yes, nil, false, model.ColumnDone, true, "Merged after the tests passed", false},
		{"tests failed", &no, nil, false, model.ColumnNeedsYou, false, "the tests failed after the change", false},
		{"no tests", nil, nil, false, model.ColumnNeedsYou, false, "no tests to run", false},
		{"workflow left out", &yes, []string{".github/workflows/ci.yml"}, false, model.ColumnNeedsYou, false, "lacks the change to .github/workflows/ci.yml", false},
		{"merge refused", &yes, nil, true, model.ColumnNeedsYou, false, "branch protection", false},
		{"another update held the app", &yes, nil, false, model.ColumnNeedsYou, false, "another update of this app was running", true},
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
				running: map[int64]bool{}, deploying: map[int64]bool{}, redeploy: map[int64]int64{}}
			s.ship(ctx, w, shipping{card: card, wsID: ws.ID, held: !tt.notHeld, runID: run, pr: github.PullRequest{Number: 5, NodeID: "PR_node5"},
				head: "t3st3d", passed: tt.passed, left: tt.left})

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
			case tt.passed == nil || !*tt.passed || len(tt.left) > 0 || tt.notHeld:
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
				running: map[int64]bool{}, deploying: map[int64]bool{}, redeploy: map[int64]int64{},
				Fetch:    dirFetcher{t.TempDir()},
				Deployer: &workers.Deployer{Factory: flyFactory{m}, TokenFile: token},
				Fly:      &fly.Client{TokenFile: token},
				Options: func() model.AgentSettings {
					o := model.DefaultAgentSettings()
					o.Paused = tt.paused
					return o
				}}
			s.ship(ctx, w, shipping{card: card, wsID: ws.ID, auto: tt.auto, held: true, runID: run,
				pr: github.PullRequest{Number: 5, NodeID: "PR_node5"}, head: "t3st3d", passed: &yes})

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

// A run carries the other changes of its upgrade. Merged with no person
// present, each must pass the rule Auto-update picks its own cards by, and
// only the cards the run carried are closed.
func TestShipCarriesSiblingsOnlyWhenTheRuleAllows(t *testing.T) {
	yes := true
	for _, tt := range []struct {
		name     string
		reserved bool // carry a sibling the rule leaves to a person
		merged   bool
	}{
		{"every sibling may be applied", false, true},
		{"a sibling is left to a person", true, false},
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
			ws, _ = st.SetAutoUpdate(ctx, ws.ID, true)
			add := func(title string, kind model.Kind, v model.Verdict, conf float64, col model.Column) model.Card {
				c, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: title, Kind: kind, Verdict: v, Confidence: conf,
					Column: model.ColumnInReview, Dependency: "PyPI:requests", Target: "2.32.0"})
				c.Column = col // as the run found it, before it moved the card along
				return c
			}
			lead := add("requests 2.32.0 fixes a certificate check", model.KindSecurity, model.VerdictBreaking, 0.92, model.ColumnNew)
			carried := []model.Card{add("A new connection option", model.KindFeature, model.VerdictWorthImplementing, 0.9, model.ColumnNew)}
			if tt.reserved {
				carried = append(carried, add("get_connection is deprecated", model.KindDeprecation, model.VerdictBreaking, 0.41, model.ColumnNeedsYou))
			}
			other := add("Not carried by this run", model.KindFeature, model.VerdictWorthImplementing, 0.9, model.ColumnNew)
			run, _ := st.StartRun(ctx, lead.ID, "Drafting")
			st.FinishRun(ctx, run, store.RunEnd{Step: "Opened", PRNumber: 5, PRNodeID: "PR_node5", HeadSHA: "t3st3d", TestsPassed: &yes})

			hub := &fakeHub{}
			gh := hub.server(t)
			w, _ := gh.ForOwnedRepo(ctx, "njts", "demo", nil, nil)
			s := &Service{Store: st, GitHub: gh, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
				running: map[int64]bool{}, deploying: map[int64]bool{}, redeploy: map[int64]int64{}}
			s.ship(ctx, w, shipping{card: lead, siblings: carried, wsID: ws.ID, auto: true, held: true, runID: run,
				pr: github.PullRequest{Number: 5, NodeID: "PR_node5"}, head: "t3st3d", passed: &yes})

			got, _ := st.Card(ctx, lead.ID)
			if (got.Work.MergedSHA == "m3rg3d") != tt.merged {
				t.Fatalf("merged %q, step %q", got.Work.MergedSHA, got.Work.Step)
			}
			if tt.reserved && !strings.Contains(got.Work.Step, "leaves to you: get_connection is deprecated") {
				t.Errorf("step %q", got.Work.Step)
			}
			want := model.ColumnInReview
			if tt.merged {
				want = model.ColumnDone
			}
			for _, c := range carried {
				if g, _ := st.Card(ctx, c.ID); g.Column != want {
					t.Errorf("%q in %s, want %s", c.Title, g.Column, want)
				}
			}
			if g, _ := st.Card(ctx, other.ID); g.Column != model.ColumnInReview {
				t.Errorf("a card the run did not carry moved to %s", g.Column)
			}
		})
	}
}

// A change that edits what decides how it is tested passed tests it may
// have rewritten: it waits for a person, however its tests went.
func TestShipLeavesChangesToTheirOwnTestsToAPerson(t *testing.T) {
	yes := true
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
	st.SetReportOnly(ctx, ws.ID, false)
	ws, _ = st.SetAutoUpdate(ctx, ws.ID, true)
	card, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "fastlib 2.0 removes fetch()", Kind: model.KindAPIChange,
		Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnInReview})
	run, _ := st.StartRun(ctx, card.ID, "Drafting")
	st.FinishRun(ctx, run, store.RunEnd{Step: "Opened", PRNumber: 5, PRNodeID: "PR_node5", HeadSHA: "t3st3d", TestsPassed: &yes})
	hub := &fakeHub{}
	gh := hub.server(t)
	w, _ := gh.ForOwnedRepo(ctx, "njts", "demo", nil, nil)
	s := &Service{Store: st, GitHub: gh, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
		running: map[int64]bool{}, deploying: map[int64]bool{}, redeploy: map[int64]int64{}}
	s.ship(ctx, w, shipping{card: card, wsID: ws.ID, auto: true, held: true, runID: run, pr: github.PullRequest{Number: 5, NodeID: "PR_node5"},
		head: "t3st3d", passed: &yes, gate: []string{".github/workflows/ci.yml", "tests/check.sh"}})
	got, _ := st.Card(ctx, card.ID)
	if got.Column != model.ColumnNeedsYou || !strings.Contains(got.Work.Step, "edits .github/workflows/ci.yml, tests/check.sh, which decide how it is tested") {
		t.Errorf("card in %s, step %q", got.Column, got.Work.Step)
	}
	if len(hub.calls) != 0 {
		t.Errorf("GitHub was asked %v", hub.calls)
	}
}

// Release notes read through the connector from a private repo stay off a
// repo that shows its pull requests to more people.
func TestPrivateSourcesStayOffPublicRepos(t *testing.T) {
	ctx := context.Background()
	hub := &fakeHub{}
	gh := hub.server(t)
	s := &Service{GitHub: gh}
	writer := func(repo string) *github.Writer {
		w, err := gh.ForOwnedRepo(ctx, "njts", repo, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	read := func(source string, quotes ...string) model.Card {
		c := model.Card{Title: "a change", SourceURL: source}
		for _, q := range quotes {
			c.Evidence = append(c.Evidence, model.Evidence{Quote: "Removed `OldLogin()`.", URL: q})
		}
		return c
	}
	for _, tt := range []struct {
		name    string
		target  string
		cards   []model.Card
		refused string // the source named in the refusal, or "" when allowed
	}{
		{"private source, public repo", "demo", []model.Card{read("https://github.com/njts/private-lib/releases/tag/v2.0.0")}, "njts/private-lib"},
		{"public source, public repo", "demo", []model.Card{read("https://github.com/up/public-lib/releases/tag/v2.0.0")}, ""},
		{"private quote, public repo", "demo", []model.Card{read("https://github.com/up/public-lib/releases",
			"https://github.com/njts/private-lib/blob/main/MIGRATING.md#v2")}, "njts/private-lib"},
		{"a sibling read from a private repo", "demo", []model.Card{read("https://github.com/up/public-lib/releases"),
			read("https://github.com/njts/private-lib/releases")}, "njts/private-lib"},
		{"a source GitHub does not answer for", "demo", []model.Card{read("https://github.com/up/gone-lib/releases")}, "up/gone-lib"},
		{"sources that are not repos", "demo", []model.Card{read("https://osv.dev/vulnerability/GHSA-4q2v-9m8c-3p7r",
			"https://github.com/advisories/GHSA-4q2v-9m8c-3p7r")}, ""},
		{"private source, private repo", "secret-app", []model.Card{read("https://github.com/njts/private-lib/releases")}, ""},
		{"private source, internal repo", "inner-app", []model.Card{read("https://github.com/njts/private-lib/releases")}, "njts/private-lib"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := s.publishable(ctx, writer(tt.target), model.Workspace{Owner: "njts", Repo: tt.target}, tt.cards)
			switch {
			case tt.refused == "" && err != nil:
				t.Errorf("refused: %v", err)
			case tt.refused != "" && (err == nil || !strings.Contains(err.Error(), tt.refused)):
				t.Errorf("err = %v, want a refusal naming %s", err, tt.refused)
			}
		})
	}
}

type failingFetcher struct{}

func (failingFetcher) Fetch(ctx context.Context, owner, repo string) (workspace.Snapshot, error) {
	return workspace.Snapshot{}, errors.New("no network in tests")
}

// Passes start on their own for every new card, tick and finished run. The
// app is claimed before anything about it is read, so passes at once start
// one update of an app between them, and none while another update holds it.
func TestAutoUpdateStartsOneUpdatePerAppAtATime(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
	st.SetReportOnly(ctx, ws.ID, false)
	st.SetAutoUpdate(ctx, ws.ID, true)
	for _, title := range []string{"first", "second"} {
		st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: title, Kind: model.KindAPIChange, Verdict: model.VerdictBreaking,
			Confidence: 0.9, Column: model.ColumnNew})
	}
	hub := &fakeHub{}
	s := &Service{Store: st, GitHub: hub.server(t), Fetch: failingFetcher{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.Init(ctx)
	left := func() int {
		cards, _ := st.Cards(ctx, ws.ID)
		n := 0
		for _, c := range cards {
			if c.Column != model.ColumnNew {
				n++
			}
		}
		return n
	}

	// An update holds the app even while its run has no row yet, or has
	// ended and is merging.
	if !s.claimApp(ws.ID) {
		t.Fatal("the app could not be claimed")
	}
	s.AutoUpdate(ctx)
	if n := left(); n != 0 {
		t.Fatalf("%d cards started while another update held the app", n)
	}
	s.releaseApp(ws.ID)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.AutoUpdate(ctx)
		}()
	}
	wg.Wait()
	s.Wait()
	// The update failed, as there is no network, so the app waits before
	// the next: one card left New in all.
	if n := left(); n != 1 {
		t.Errorf("%d updates started, want 1", n)
	}
}

// A merge whose deploy finds another deploy of the app running is deployed
// once that one ends, not dropped.
func TestDeployRunsAgainForAMergeThatLandedMeanwhile(t *testing.T) {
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
	card, _ := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "a security fix", Kind: model.KindSecurity,
		Verdict: model.VerdictBreaking, Confidence: 0.9, Column: model.ColumnDone})

	hub := &fakeHub{}
	token := filepath.Join(t.TempDir(), "fly_token")
	os.WriteFile(token, []byte("FlyV1 dummy\n"), 0o600)
	m := &flyMachine{}
	s := &Service{Store: st, GitHub: hub.server(t), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Fetch: dirFetcher{t.TempDir()}, Deployer: &workers.Deployer{Factory: flyFactory{m}, TokenFile: token}, Fly: &fly.Client{TokenFile: token}}
	s.Init(ctx)

	if !s.claimDeploy(ws.ID) { // a deploy someone pressed is running
		t.Fatal("could not claim the deploy")
	}
	s.deploy(ctx, ws, card.ID, model.DeployKindUpdate) // a merge lands meanwhile
	if d := m.deployedTo(); len(d) != 0 {
		t.Fatalf("deployed %v while another deploy held the app", d)
	}
	s.deployHeld(ctx, ws, 0, model.DeployKindManual) // the running deploy, then the one that waited
	if d := m.deployedTo(); strings.Join(d, ",") != "demo-app,demo-app" {
		t.Errorf("deployed to %v, want the running deploy and the merge's", d)
	}
	if !s.claimDeploy(ws.ID) {
		t.Error("the deploy was not released")
	}
}

func autoOff(st *store.Store, id int64)  { st.SetAutoUpdate(context.Background(), id, false) }
func watchOff(st *store.Store, id int64) { st.SetWatching(context.Background(), id, false) }
func relink(st *store.Store, id int64) {
	st.SetFlyApp(context.Background(), id, "other-app", "", "user")
}
func unlink(st *store.Store, id int64) { st.SetFlyApp(context.Background(), id, "", "", "user") }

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

// A run carries the other open changes of its upgrade: of the same version
// or, with none known, of the same verdict, and none with a run of their own.
func TestSiblingsAreTheOtherOpenChangesOfTheUpgrade(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "demo")
	add := func(dep, target string, v model.Verdict, col model.Column) model.Card {
		t.Helper()
		c, err := st.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep, Kind: model.KindDeprecation, Verdict: v,
			Confidence: 0.8, Column: col, Dependency: dep, Target: target})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	lead := add("github-actions:runner", "", model.VerdictActByDate, model.ColumnNew)
	same := add("github-actions:runner", "", model.VerdictActByDate, model.ColumnNeedsYou)
	add("github-actions:runner", "", model.VerdictIgnore, model.ColumnNeedsYou)    // another verdict
	add("github-actions:runner", "24.04", model.VerdictActByDate, model.ColumnNew) // a version: another upgrade
	add("PyPI:stripe", "", model.VerdictActByDate, model.ColumnNew)                // another dependency
	worked := add("github-actions:runner", "", model.VerdictActByDate, model.ColumnNew)
	if _, err := st.StartRun(ctx, worked.ID, "Drafting"); err != nil {
		t.Fatal(err)
	}

	s := &Service{Store: st}
	got := s.siblings(ctx, lead)
	if len(got) != 1 || got[0].ID != same.ID {
		ids := make([]int64, len(got))
		for i, c := range got {
			ids[i] = c.ID
		}
		t.Errorf("siblings %v, want only %d", ids, same.ID)
	}
}
