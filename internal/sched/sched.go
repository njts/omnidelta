// Package sched decides when work runs. A paused Sprite runs nothing and
// wakes only for an HTTP request, so the work is driven by ticks: one each
// period while the Sprite is awake, and one for each request an outside
// waker makes to /api/tick. Each tick catches up on whatever fell due
// meanwhile.
// While work runs, a Sprite task keeps the Sprite from pausing.
package sched

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// Ticker runs a tick at start, once a period, and on request. The period
// can change while it runs: it is read again each minute.
type Ticker struct {
	Tick    func(ctx context.Context) // starts whatever is due
	Every   time.Duration             // one hour when zero
	EveryOf func() time.Duration      // the period as the settings have it now; Every when nil
	Log     *slog.Logger

	mu   sync.Mutex
	last time.Time
}

// Run ticks until ctx ends.
func (t *Ticker) Run(ctx context.Context) {
	t.Now(ctx)
	tk := time.NewTicker(time.Minute)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			if time.Since(t.Last()) >= t.Period() {
				t.Now(ctx)
			}
		}
	}
}

// Now ticks at once, unless a tick ran in the last minute.
func (t *Ticker) Now(ctx context.Context) bool {
	t.mu.Lock()
	if time.Since(t.last) < time.Minute {
		t.mu.Unlock()
		return false
	}
	t.last = time.Now()
	t.mu.Unlock()
	t.Tick(ctx)
	return true
}

type forcedKey struct{}

// Force ticks at once, whenever the last tick ran, and tells the tick so:
// a person asked for every source to be read now.
func (t *Ticker) Force(ctx context.Context) {
	t.mu.Lock()
	t.last = time.Now()
	t.mu.Unlock()
	t.Tick(context.WithValue(ctx, forcedKey{}, true))
}

// Forced reports whether a person asked for this tick.
func Forced(ctx context.Context) bool {
	v, _ := ctx.Value(forcedKey{}).(bool)
	return v
}

// Last reports when the last tick ran.
func (t *Ticker) Last() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last
}

// Period is the time between ticks while the Sprite is awake.
func (t *Ticker) Period() time.Duration {
	if t.EveryOf != nil {
		if d := t.EveryOf(); d > 0 {
			return d
		}
	}
	if t.Every == 0 {
		return time.Hour
	}
	return t.Every
}

// SpriteSocket is the Sprite's local API, reachable only inside a Sprite.
const SpriteSocket = "/.sprite/api.sock"

// KeepAwake holds a Sprite task while busy reports true, so the Sprite does
// not pause in the middle of work: a five-minute task, refreshed every
// minute and released when the work is done. Outside a Sprite it does
// nothing.
func KeepAwake(ctx context.Context, log *slog.Logger, name string, busy func() bool) {
	if _, err := os.Stat(SpriteSocket); err != nil {
		return
	}
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", SpriteSocket)
		},
	}}
	call := func(method, path string, body any) error {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), method, "http://sprite"+path, &buf)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("%s %s: HTTP %d", method, path, resp.StatusCode)
		}
		return nil
	}
	if err := call(http.MethodPost, "/v1/tasks", map[string]string{"name": name, "expire": "5m"}); err != nil {
		log.Warn("keep awake: create task", "err", err)
		return
	}
	defer func() {
		if err := call(http.MethodDelete, "/v1/tasks/"+name, nil); err != nil {
			log.Warn("keep awake: release task", "err", err)
		}
	}()
	tk := time.NewTicker(time.Minute)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			if !busy() {
				return
			}
			if err := call(http.MethodPut, "/v1/tasks/"+name, map[string]string{"expire": "5m"}); err != nil {
				log.Warn("keep awake: refresh task", "err", err)
			}
		}
	}
}
