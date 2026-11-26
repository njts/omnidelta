package discover

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// Store is what the runner reads and records.
type Store interface {
	StackItems(ctx context.Context, workspaceID int64) ([]model.StackItem, error)
	Discoveries(ctx context.Context, keys []string) (map[string]store.Discovery, error)
	SaveDiscovery(ctx context.Context, key string, d store.Discovery) error
}

// Discoverer finds the sources of one dependency.
type Discoverer interface {
	Discover(ctx context.Context, it model.StackItem) (Result, error)
}

// MaxAge is how long a dependency's sources stand before they are looked
// for again.
const MaxAge = 7 * 24 * time.Hour

// MaxDependencies is how many of an app's dependencies have their sources
// looked for. A repo's manifests can name many thousands, and each costs
// registry, GitHub, search and model calls.
const MaxDependencies = 300

// FailureWait is how long a dependency whose sources could not be looked
// for waits before it is tried again, rather than at every check.
const FailureWait = 6 * time.Hour

// Runner looks for the sources of a workspace's confirmed items in the
// background, a few dependencies at a time.
type Runner struct {
	store  Store
	find   Discoverer
	log    *slog.Logger
	notify func(workspaceID int64)
	ctx    context.Context

	// OnDone, when set, is called after each run for a workspace, whether or
	// not anything was due.
	OnDone func(workspaceID int64)

	mu      sync.Mutex
	running map[int64]bool
	again   map[int64]bool
	failed  map[string]time.Time // by dependency: when looking for its sources last failed
	wg      sync.WaitGroup
}

// NewRunner returns a runner whose work stops when ctx ends. notify is
// called as a workspace's items gain sources.
func NewRunner(ctx context.Context, st Store, find Discoverer, log *slog.Logger, notify func(workspaceID int64)) *Runner {
	return &Runner{store: st, find: find, log: log, notify: notify, ctx: ctx, running: map[int64]bool{}, again: map[int64]bool{},
		failed: map[string]time.Time{}}
}

// Start looks for sources for the workspace's confirmed items that have
// none, or whose sources are older than MaxAge. A call during a run makes
// the run go round once more, so newly confirmed items are not missed.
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

// Wait blocks until every run has stopped.
func (r *Runner) Wait() { r.wg.Wait() }

// Busy reports whether any run is going.
func (r *Runner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.running) > 0
}

func (r *Runner) loop(id int64) {
	defer r.wg.Done()
	for {
		r.run(id)
		if r.OnDone != nil && r.ctx.Err() == nil {
			r.OnDone(id)
		}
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

func (r *Runner) run(id int64) {
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("discovery panicked", "workspace", id, "panic", p)
		}
	}()
	items, err := r.store.StackItems(r.ctx, id)
	if err != nil {
		r.log.Error("discovery: read stack", "workspace", id, "err", err)
		return
	}
	due := r.due(items)
	if len(due) == 0 {
		return
	}
	start := time.Now()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		lastSent time.Time
		found    int
	)
	jobs := make(chan model.StackItem)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				ctx, cancel := context.WithTimeout(r.ctx, 3*time.Minute)
				res, err := r.find.Discover(ctx, it)
				if err == nil {
					err = r.store.SaveDiscovery(ctx, it.DepKey(), store.Discovery{Coverage: res.Coverage, Note: res.Note, Sources: res.Sources})
				}
				cancel()
				r.mu.Lock()
				if err != nil {
					r.failed[it.DepKey()] = time.Now()
				} else {
					delete(r.failed, it.DepKey())
				}
				r.mu.Unlock()
				if err != nil {
					r.log.Warn("discovery failed", "dependency", it.DepKey(), "err", err, "retry_in", FailureWait)
					continue
				}
				mu.Lock()
				found++
				if time.Since(lastSent) > 750*time.Millisecond {
					lastSent = time.Now()
					r.notify(id)
				}
				mu.Unlock()
			}
		}()
	}
	for _, it := range due {
		select {
		case jobs <- it:
		case <-r.ctx.Done():
		}
	}
	close(jobs)
	wg.Wait()
	r.notify(id)
	r.log.Info("discovered sources", "workspace", id, "dependencies", found, "of", len(due), "took", time.Since(start).Round(time.Millisecond))
}

// due returns one item per dependency that is confirmed, named by the repo
// itself, and has no fresh sources, for the first MaxDependencies of them
// in the stack's order: runtimes, services and platforms before libraries.
// A dependency whose last search failed waits FailureWait.
func (r *Runner) due(items []model.StackItem) []model.StackItem {
	var keys []string
	byKey := map[string]model.StackItem{}
	over := 0
	for _, it := range items {
		if it.State != model.ItemStateConfirmed || !it.Direct {
			continue
		}
		if _, dup := byKey[it.DepKey()]; dup {
			continue
		}
		if len(keys) >= MaxDependencies {
			over++
			continue
		}
		byKey[it.DepKey()] = it
		keys = append(keys, it.DepKey())
	}
	if over > 0 {
		r.log.Warn("discovery: the app names more dependencies than are looked for", "looked_for", MaxDependencies, "left_out", over)
	}
	known, err := r.store.Discoveries(r.ctx, keys)
	if err != nil {
		r.log.Error("discovery: read sources", "err", err)
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []model.StackItem
	for _, k := range keys {
		if t, ok := r.failed[k]; ok && time.Since(t) < FailureWait {
			continue
		}
		if d, ok := known[k]; !ok || time.Since(d.CheckedAt) > MaxAge {
			due = append(due, byKey[k])
		}
	}
	return due
}
