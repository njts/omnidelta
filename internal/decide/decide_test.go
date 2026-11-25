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
