package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/njts/omnidelta/internal/api"
	"github.com/njts/omnidelta/internal/doctor"
)

// Connections reports what Omnidelta can use, for the Settings page. Each
// check calls its service once, so a result is kept for ten minutes unless
// a check is asked for.
type Connections struct {
	Run  func(ctx context.Context) []doctor.Result
	TTL  time.Duration         // ten minutes when zero
	Save func(api.Connections) // keeps each result past a restart; nil keeps it in memory only

	mu   sync.Mutex                      // one check at a time
	last atomic.Pointer[api.Connections] // the latest result, read without waiting for a check
}

// Last is the latest result, without checking again: the zero value before
// the first check.
func (c *Connections) Last() api.Connections {
	if l := c.last.Load(); l != nil {
		return *l
	}
	return api.Connections{}
}

// Seed sets the latest result from before a restart, as Save kept it.
func (c *Connections) Seed(last api.Connections) { c.last.Store(&last) }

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
	if last := c.Last(); force || last.CheckedAt.IsZero() || time.Since(last.CheckedAt) > ttl {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		res := toAPI(c.Run(ctx))
		c.last.Store(&res)
		cancel()
		if c.Save != nil {
			c.Save(res)
		}
	}
	out := c.Last()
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
			Detail: r.Detail, Fallback: r.Fallback, Via: r.Via})
	}
	return out
}
