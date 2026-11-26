package pinecone

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
)

// fakeGateway serves the gateway's list and, under /gw, a Pinecone that
// answers with handle.
func fakeGateway(t *testing.T, handle http.HandlerFunc) *Client {
	t.Helper()
	backoff, readyPoll = time.Millisecond, time.Millisecond
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list" {
			fmt.Fprintf(w, `{"connections":[{"provider":"pinecone","id":"c1","gateway_base_url":%q}]}`, srv.URL+"/gw")
			return
		}
		if got := r.Header.Get("X-Pinecone-Api-Version"); got != APIVersion {
			t.Errorf("%s %s: API version %q", r.Method, r.URL.Path, got)
		}
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/gw")
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Client{GW: &gateway.Client{HTTP: srv.Client(), ListURL: srv.URL + "/list"}}
}

func TestEnsureMakesTheIndexOnce(t *testing.T) {
	var mu sync.Mutex
	made, describes := false, 0
	var created map[string]any
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/indexes/omnidelta-code":
			if !made {
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"error":{"code":"NOT_FOUND","message":"Resource omnidelta-code not found"},"status":404}`)
				return
			}
			describes++
			fmt.Fprintf(w, `{"name":"omnidelta-code","status":{"ready":%v,"state":"x"},"embed":{"model":"llama-text-embed-v2","field_map":{"text":"text"}}}`, describes > 1)
		case r.Method == http.MethodPost && r.URL.Path == "/indexes/create-for-model":
			json.NewDecoder(r.Body).Decode(&created)
			made = true
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"name":"omnidelta-code","status":{"ready":false,"state":"Initializing"},"embed":{"model":"llama-text-embed-v2","field_map":{"text":"text"}}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	ctx := context.Background()
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	embed, _ := created["embed"].(map[string]any)
	if created["region"] != "us-east-1" || embed["model"] != Model || fmt.Sprint(embed["field_map"]) != "map[text:text]" {
		t.Errorf("created with %v", created)
	}
	if describes != 2 {
		t.Errorf("asked whether ready %d times, want 2, and not again once ready", describes)
	}
}

func TestEnsureRefusesAnIndexItDidNotMake(t *testing.T) {
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"name":"omnidelta-code","status":{"ready":true},"dimension":1536}`)
	})
	if err := c.Ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "not made by Omnidelta") {
		t.Errorf("err = %v", err)
	}
}

func TestUpsertWritesInBatches(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/indexes/omnidelta-code/records/namespaces/app-1/upsert" || r.Header.Get("Content-Type") != "application/x-ndjson" {
			t.Errorf("unexpected %s %s %s", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		n := 0
		sc := bufio.NewScanner(r.Body)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			var rec map[string]any
			if err := json.Unmarshal(sc.Bytes(), &rec); err != nil || rec["_id"] == "" || rec["text"] == "" || rec["file"] != "a.py" {
				t.Errorf("record %s: %v", sc.Text(), err)
			}
			n++
		}
		mu.Lock()
		sizes = append(sizes, n)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	})
	recs := make([]Record, 200)
	for i := range recs {
		recs[i] = Record{ID: fmt.Sprint("p", i), Text: "x = 1", Fields: map[string]any{"file": "a.py", "line": i + 1}}
	}
	if err := c.Upsert(context.Background(), "app-1", recs); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sizes) != "[96 96 8]" {
		t.Errorf("batches = %v, want [96 96 8]", sizes)
	}
}

func TestUpsertKeepsUnderTheRequestSize(t *testing.T) {
	var sizes []int
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if len(b) > 2<<20 {
			t.Errorf("request of %d bytes", len(b))
		}
		sizes = append(sizes, bytes.Count(b, []byte("\n")))
	})
	big := strings.Repeat("y", 40<<10)
	recs := make([]Record, 90)
	for i := range recs {
		recs[i] = Record{ID: fmt.Sprint(i), Text: big}
	}
	if err := c.Upsert(context.Background(), "ns", recs); err != nil {
		t.Fatal(err)
	}
	if len(sizes) < 2 {
		t.Errorf("90 records of 40 KB went in %v", sizes)
	}
}

func TestSearchRetriesRateLimitsAndStopsOnTheMonthlyLimit(t *testing.T) {
	calls := 0
	monthly := false
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case monthly:
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"code":"RESOURCE_EXHAUSTED","message":"Request failed. You've reached your read unit limit for the current month."}}`)
		case calls == 1:
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"code":"RESOURCE_EXHAUSTED","message":"You've reached the max embedding tokens per minute"}}`)
		default:
			var req struct {
				Query struct {
					Inputs struct{ Text string } `json:"inputs"`
					TopK   int                   `json:"top_k"`
				} `json:"query"`
				Fields []string `json:"fields"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Query.Inputs.Text != "drops Python 3.8" || req.Query.TopK != 3 || len(req.Fields) != 2 {
				t.Errorf("search %+v", req)
			}
			io.WriteString(w, `{"result":{"hits":[{"_id":"p1","_score":0.42,"fields":{"file":"api/Dockerfile","line":1}}]},"usage":{"embed_total_tokens":8,"read_units":1}}`)
		}
	})
	ctx := context.Background()
	hits, usage, err := c.Search(ctx, "app-1", "drops Python 3.8", 3, []string{"file", "line"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != "p1" || hits[0].Score != 0.42 || hits[0].Fields["file"] != "api/Dockerfile" || usage.ReadUnits != 1 {
		t.Errorf("hits = %+v, usage = %+v", hits, usage)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want a retry after the rate limit", calls)
	}

	monthly = true
	calls = 0
	_, _, err = c.Search(ctx, "app-1", "drops Python 3.8", 3, []string{"file", "line"})
	if !errors.Is(err, ErrQuota) || calls != 1 {
		t.Errorf("err = %v after %d calls, want ErrQuota at once", err, calls)
	}
}

func TestClearAndDeleteAcceptAMissingNamespace(t *testing.T) {
	var bodies []string
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"code":5,"message":"Namespace not found"}`)
	})
	ctx := context.Background()
	if err := c.Clear(ctx, "app-1"); err != nil {
		t.Error(err)
	}
	ids := make([]string, 1500)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	if err := c.Delete(ctx, "app-1", ids); err != nil {
		t.Error(err)
	}
	if len(bodies) != 3 || !strings.Contains(bodies[0], `"deleteAll":true`) {
		t.Errorf("requests = %d: %.80v", len(bodies), bodies)
	}
}

func TestStats(t *testing.T) {
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"namespaces":{"app-1":{"vectorCount":48},"app-2":{"vectorCount":2}},"totalVectorCount":50,"dimension":1024}`)
	})
	s, err := c.Stats(context.Background())
	if err != nil || !s.Exists || s.Total != 50 || s.Namespaces["app-1"] != 48 {
		t.Errorf("stats = %+v, %v", s, err)
	}
}

func TestErrorsSayWhatPineconeSaid(t *testing.T) {
	c := fakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"code":"INVALID_ARGUMENT","message":"Missing field_mapping field 'text' in record _id='x'"},"status":400}`)
	})
	err := c.Upsert(context.Background(), "ns", []Record{{ID: "x", Text: "t"}})
	if err == nil || !strings.Contains(err.Error(), "Missing field_mapping field 'text'") {
		t.Errorf("err = %v", err)
	}
	var se *gateway.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusBadRequest {
		t.Errorf("err is not a status error: %v", err)
	}
}

func TestPaceWaitsForRoom(t *testing.T) {
	p := &Pace{PerMinute: 100, Window: 50 * time.Millisecond}
	ctx := context.Background()
	start := time.Now()
	p.Wait(ctx, 60)
	p.Wait(ctx, 30)
	if time.Since(start) > 20*time.Millisecond {
		t.Errorf("waited with room to spare")
	}
	p.Wait(ctx, 30)
	if time.Since(start) < 45*time.Millisecond {
		t.Errorf("did not wait for the window: %v", time.Since(start))
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	p.Wait(ctx, 100)
	if err := p.Wait(cctx, 100); err == nil {
		t.Errorf("a cancelled wait returned nil")
	}
}
