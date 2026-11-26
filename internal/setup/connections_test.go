package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/doctor"
)

func TestConnectionsAreReadyWhenEveryRequiredOneWorks(t *testing.T) {
	runs := 0
	results := []doctor.Result{
		{Key: "github", Name: "GitHub", Required: true, Status: doctor.OK, Detail: "Signed in as njts."},
		{Key: "claude", Name: "Claude", Required: true, Status: doctor.OK},
		{Key: "exa", Name: "Exa", Status: doctor.Missing, Fallback: "Sources come from registries."},
	}
	c := &Connections{Run: func(context.Context) []doctor.Result { runs++; return results }}
	get := func(method, path string) api.Connections {
		rec := httptest.NewRecorder()
		h := c.Status
		if method == http.MethodPost {
			h = c.Check
		}
		h(rec, httptest.NewRequest(method, path, nil))
		var out api.Connections
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	got := get(http.MethodGet, "/api/settings/connections")
	if !got.Ready || len(got.Items) != 3 || got.Items[2].Status != api.ConnectionStatusMissing || got.Items[2].Fallback == "" {
		t.Errorf("connections = %+v", got)
	}
	// Kept for a while, unless a check is asked for.
	get(http.MethodGet, "/api/settings/connections")
	if runs != 1 {
		t.Errorf("checks run %d times, want 1", runs)
	}
	results[1].Status = doctor.Fail
	if got := get(http.MethodPost, "/api/settings/connections/check"); got.Ready || runs != 2 || got.Items[1].Status != api.ConnectionStatusFailing {
		t.Errorf("after a check: ready %v, runs %d, %+v", got.Ready, runs, got.Items[1])
	}
	// A missing optional connection never makes it unready; a missing required one does.
	results[1].Status, results[0].Status = doctor.OK, doctor.Missing
	if got := get(http.MethodPost, "/api/settings/connections/check"); got.Ready {
		t.Error("ready without GitHub")
	}
}

func TestTheLastCheckOutlivesARestart(t *testing.T) {
	var kept []api.Connections
	results := []doctor.Result{{Key: "claude", Name: "Claude", Required: true, Status: doctor.Fail, Detail: "limit reached", Via: doctor.ViaSprite}}
	c := &Connections{Run: func(context.Context) []doctor.Result { return results }, Save: func(x api.Connections) { kept = append(kept, x) }}
	if !c.Last().CheckedAt.IsZero() {
		t.Fatal("a result before any check")
	}
	c.Check(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/settings/connections/check", nil))
	if len(kept) != 1 || kept[0].Items[0].Via != "sprite" || kept[0].Items[0].Status != api.ConnectionStatusFailing {
		t.Fatalf("kept %+v", kept)
	}
	// After a restart, the kept result is the latest, and reading it checks nothing.
	runs := 0
	again := &Connections{Run: func(context.Context) []doctor.Result { runs++; return nil }}
	again.Seed(kept[0])
	if got := again.Last(); runs != 0 || len(got.Items) != 1 || got.Items[0].Detail != "limit reached" {
		t.Errorf("seeded: runs %d, %+v", runs, got)
	}
}
