package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/doctor"
)

// Connections reports what Omnidelta can use, for the Settings page. Each
// check calls its service once, so a result is kept for ten minutes unless
// a check is asked for.
type Connections struct {
	Run func(ctx context.Context) []doctor.Result
	TTL time.Duration // ten minutes when zero

	mu   sync.Mutex
	last api.Connections
}

// Status answers GET /api/settings/connections.
func (c *Connections) Status(w http.ResponseWriter, r *http.Request) { c.answer(w, r, false) }

// Check answers POST /api/settings/connections/check: every check again.
func (c *Connections) Check(w http.ResponseWriter, r *http.Request) { c.answer(w, r, true) }

func (c *Connections) answer(w http.ResponseWriter, r *http.Request, force bool) {
	ttl := c.TTL
	if ttl == 0 {
		ttl = 10 * time.Minute
	}
	c.mu.Lock() // one check at a time; a second request waits for the first's result
	if force || c.last.CheckedAt.IsZero() || time.Since(c.last.CheckedAt) > ttl {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		c.last = toAPI(c.Run(ctx))
		cancel()
	}
	out := c.last
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

func toAPI(results []doctor.Result) api.Connections {
	out := api.Connections{Ready: true, CheckedAt: time.Now().UTC(), Items: []api.Connection{}}
	for _, r := range results {
		st := api.ConnectionStatusOK
		switch r.Status {
		case doctor.Missing:
			st = api.ConnectionStatusMissing
		case doctor.Fail:
			st = api.ConnectionStatusFailing
		}
		if r.Required && st != api.ConnectionStatusOK {
			out.Ready = false
		}
		out.Items = append(out.Items, api.Connection{Key: r.Key, Name: r.Name, Role: r.Role, Required: r.Required, Status: st,
			Detail: r.Detail, Fallback: r.Fallback})
	}
	return out
}
