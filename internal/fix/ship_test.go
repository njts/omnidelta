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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/github"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// fakeHub is GitHub through the connector: it records what it was asked
// and refuses merges when refuse is set.
type fakeHub struct {
	mu     sync.Mutex
	calls  []string
	refuse bool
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
		refuse := f.refuse
		f.mu.Unlock()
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
			s.ship(ctx, w, card, ws, run, github.PullRequest{Number: 5, NodeID: "PR_node5"}, "t3st3d", tt.passed, tt.left)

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
