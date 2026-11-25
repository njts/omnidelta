package watch

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Runner checks workspaces in the background, one check per workspace at a
// time. A request during a check makes it go round once more.
type Runner struct {
	w      *Watcher
	log    *slog.Logger
	notify func(workspaceID int64, rep Report)
	ctx    context.Context

	mu      sync.Mutex
	running map[int64]bool
	again   map[int64]bool
	wg      sync.WaitGroup
}

// NewRunner returns a runner whose checks stop when ctx ends.
func NewRunner(ctx context.Context, w *Watcher, log *slog.Logger, notify func(workspaceID int64, rep Report)) *Runner {
	return &Runner{w: w, log: log, notify: notify, ctx: ctx, running: map[int64]bool{}, again: map[int64]bool{}}
}

// Start checks the workspace in the background.
func (r *Runner) Start(workspaceID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running[workspaceID] {
		r.again[workspaceID] = true
		return false
	}
	r.running[workspaceID] = true
	r.wg.Add(1)
	go r.loop(workspaceID)
	return true
}

// Busy reports whether any check is running.
func (r *Runner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.running) > 0
}

// Wait blocks until every check has stopped.
func (r *Runner) Wait() { r.wg.Wait() }

func (r *Runner) loop(id int64) {
	defer r.wg.Done()
	for {
		r.check(id)
		r.mu.Lock()
		if !r.again[id] || r.ctx.Err() != nil {
			delete(r.running, id)
			delete(r.again, id)
			r.mu.Unlock()
			return
		}
		delete(r.again, id)
		r.mu.Unlock()
	}
}

func (r *Runner) check(id int64) {
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("watch panicked", "workspace", id, "panic", p)
		}
	}()
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Minute)
	defer cancel()
	start := time.Now()
	rep, err := r.w.Check(ctx, id)
	if err != nil {
		r.log.Error("watch failed", "workspace", id, "err", err)
		return
	}
	r.log.Info("checked sources", "workspace", id, "sources", rep.Sources, "fetched", rep.Fetched, "failed", rep.Failed,
		"new_entries", rep.NewEntries, "read", rep.Read, "skipped", rep.Skipped, "changes", rep.Changes, "dropped", rep.Dropped,
		"judged", rep.Judged, "matched", rep.Matched, "cards", rep.Cards,
		"took", time.Since(start).Round(time.Millisecond))
	r.notify(id, rep)
}
