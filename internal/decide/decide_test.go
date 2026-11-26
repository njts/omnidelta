package decide

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/model"
)

func TestThresholds(t *testing.T) {
	th := DefaultThresholds
	for p, want := range map[float64]model.SourceStatus{0.91: model.SourceStatusOfficial, 0.7: model.SourceStatusOfficial, 0.5: model.SourceStatusUnsure, 0.3: model.SourceStatusRejected, 0.09: model.SourceStatusRejected} {
		if got := th.Official(p); got != want {
			t.Errorf("Official(%v) = %s, want %s", p, got, want)
		}
	}
}

// fakeJev serves a gateway list and /v1/systemone. The first request gets
// 529, to exercise the retry.
func fakeJev(t *testing.T, answer func(req jevRequest) any) (*Jev, *atomic.Int32) {
	t.Helper()
	saved := jevBackoff
	jevBackoff = time.Millisecond
	t.Cleanup(func() { jevBackoff = saved })
	var calls atomic.Int32
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"connections":[{"id":"t1","provider":"typesafe","gateway_base_url":%q}]}`, srv.URL+"/gw")
	})
	mux.HandleFunc("POST /gw/v1/systemone", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "overloaded", 529)
			return
		}
		var req jevRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		json.NewEncoder(w).Encode(answer(req))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Jev{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}}, &calls
}

func TestJevOfficialSources(t *testing.T) {
	var got jevRequest
	j, calls := fakeJev(t, func(req jevRequest) any {
		got = req
		return map[string]any{"model": "jev-1.14.0", "answers": map[string]any{
			"c1": map[string]any{"type": "noul", "noul": 0.91},
			"c2": map[string]any{"type": "noul", "noul": 0.09},
		}}
	})
	dep := Dependency{Kind: "library", Ecosystem: "PyPI", Name: "openai", Label: "openai"}
	answers, err := j.OfficialSources(context.Background(), dep, []Candidate{
		{URL: "https://github.com/openai/openai-python/releases", FoundBy: "PyPI project URL Source"},
		{URL: "https://www.reddit.com/r/OpenAI/", FoundBy: "web search"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want a retry after 529", calls.Load())
	}
	if answers["c1"].P != 0.91 || answers["c2"].P != 0.09 || answers["c1"].Model != "jev-1.14.0" {
		t.Errorf("answers = %+v", answers)
	}
	if got.Model != "jev-latest" || got.Questions["c2"].Type != "noul" || !strings.Contains(got.Questions["c2"].Instructions, "candidates.c2.url") {
		t.Errorf("request = %+v", got)
	}
	raw, _ := json.Marshal(got.State)
	var state struct {
		Dependency Dependency           `json:"dependency"`
		Candidates map[string]Candidate `json:"candidates"`
	}
	json.Unmarshal(raw, &state)
	if state.Dependency.Name != "openai" || state.Candidates["c1"].URL != "https://github.com/openai/openai-python/releases" {
		t.Errorf("state = %s", raw)
	}
}

func TestJevMissingAnswerIsAnError(t *testing.T) {
	j, _ := fakeJev(t, func(jevRequest) any {
		return map[string]any{"model": "jev-1.14.0", "answers": map[string]any{}}
	})
	_, err := j.OfficialSources(context.Background(), Dependency{Name: "x"}, []Candidate{{URL: "https://x.test"}})
	if err == nil {
		t.Fatal("a missing answer was not reported")
	}
}

func TestFake(t *testing.T) {
	f := &Fake{ByURL: map[string]float64{"https://a": 0.9}, P: 0.2}
	got, _ := f.OfficialSources(context.Background(), Dependency{}, candidateIDs([]Candidate{{URL: "https://a"}, {URL: "https://b"}}))
	if got["c1"].P != 0.9 || got["c2"].P != 0.2 {
		t.Errorf("fake answers = %+v", got)
	}
	_ = io.Discard
}

func TestJevTouchesAsksWhichPieceTenChangesAtATime(t *testing.T) {
	var questions []map[string]jevQuestion
	var states []string
	j, _ := fakeJev(t, func(req jevRequest) any {
		questions = append(questions, req.Questions)
		b, _ := json.Marshal(req.State)
		states = append(states, string(b))
		answers := map[string]any{}
		for k := range req.Questions {
			answers[k] = map[string]any{"type": "choice", "choice": "a", "confidence": 0.7,
				"probabilities": map[string]float64{"a": 0.8, "b": 0.05, NoPiece: 0.15}}
		}
		return map[string]any{"model": "jev-1.14.0", "answers": answers}
	})
	tc := TouchCase{Changes: map[string]CaseTouch{}}
	for i := range 12 {
		tc.Changes[fmt.Sprintf("c%02d", i)] = CaseTouch{
			Dependency: Dependency{Kind: "library", Name: "stripe"},
			Change:     CaseChange{Kind: "api_change", Title: "stripe 15.0.0 drops Python 3.8", Quote: "Drops support for Python 3.7 and 3.8"},
			Code: map[string]CodePiece{
				"a": {Location: "api/Dockerfile:1-4", Code: "FROM python:3.8-slim-bullseye"},
				"b": {Location: "api/crumb/orders.py:40-52", Code: "charge = stripe.Charge.create("},
			},
		}
	}
	got, err := j.Touches(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	if len(questions) != 2 || len(questions[0]) != 10 || len(questions[1]) != 2 {
		t.Fatalf("asked %d requests: %v", len(questions), questions)
	}
	q := questions[0]["c00"]
	crit, _ := q.Criteria.(map[string]any)
	if q.Type != "choice" || !strings.Contains(q.Instructions, "changes.c00.code") || len(crit) != 3 || crit[NoPiece] == nil {
		t.Errorf("question = %+v", q)
	}
	if strings.Contains(states[1], "c00") || !strings.Contains(states[1], "c11") {
		t.Errorf("the second request carries other changes: %s", states[1])
	}
	c := got["c05"]
	if c.Answer != "a" || c.P != 0.8 || c.Model != "jev-1.14.0" || Touched(c) < 0.849 || Touched(c) > 0.851 {
		t.Errorf("answer = %+v, touched %v", c, Touched(c))
	}
}

func TestTouchThresholds(t *testing.T) {
	th := DefaultThresholds
	for none, want := range map[float64]bool{0.1: true, 0.3: true, 0.31: false, 0.5: false, 0.95: false} {
		if got := th.Touch(Choice{Probabilities: map[string]float64{NoPiece: none, "a": 1 - none}}); got != want {
			t.Errorf("none at %v: touched %v, want %v", none, got, want)
		}
	}
	if th.Touch(Choice{Probabilities: map[string]float64{"a": 1}}) {
		t.Errorf("an answer without none's probability counts as not touched")
	}
}
