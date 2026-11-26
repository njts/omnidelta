// Package stack maps a workspace's repo in the background: it fetches the
// repo, runs the mapper over it and saves the items for the confirm screen.
package stack

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/mapper"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/workspace"
)

// Store is what the runner records.
type Store interface {
	SetMapState(ctx context.Context, id int64, state model.MapState, msg string) (model.Workspace, error)
	SaveMappedStack(ctx context.Context, id int64, sha string, items []model.StackItem) (model.Workspace, error)
	WorkspacesInState(ctx context.Context, state model.MapState) ([]model.Workspace, error)
}

// Runner maps workspaces, a few at a time, one run per workspace.
type Runner struct {
	store  Store
	fetch  workspace.Fetcher
	log    *slog.Logger
	notify func(model.Workspace)
	ctx    context.Context
	sem    chan struct{}

	mu      sync.Mutex
	running map[int64]bool
	wg      sync.WaitGroup
}

// New returns a runner whose mappings stop when ctx ends. notify is called
// with the workspace after each change of its mapping state.
func New(ctx context.Context, st Store, f workspace.Fetcher, log *slog.Logger, notify func(model.Workspace)) *Runner {
	return &Runner{store: st, fetch: f, log: log, notify: notify, ctx: ctx, sem: make(chan struct{}, 2), running: map[int64]bool{}}
}

// Start maps ws in the background. It reports false when ws is already
// being mapped.
func (r *Runner) Start(ws model.Workspace) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running[ws.ID] {
		return false
	}
	r.running[ws.ID] = true
	r.wg.Add(1)
	go r.run(ws)
	return true
}

// Resume restarts the mappings a restart interrupted.
func (r *Runner) Resume(ctx context.Context) {
	list, err := r.store.WorkspacesInState(ctx, model.MapStateMapping)
	if err != nil {
		r.log.Error("resume mappings", "err", err)
		return
	}
	for _, ws := range list {
		r.Start(ws)
	}
}

// Wait blocks until every running mapping has stopped.
func (r *Runner) Wait() { r.wg.Wait() }

func (r *Runner) run(ws model.Workspace) {
	defer r.wg.Done()
	defer func() {
		r.mu.Lock()
		delete(r.running, ws.ID)
		r.mu.Unlock()
	}()
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("mapping panicked", "repo", ws.FullName(), "panic", p)
			r.fail(ws, errors.New("internal error"))
		}
	}()

	r.set(ws.ID, model.MapStateMapping, "")
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-r.ctx.Done():
		return // left in the mapping state; Resume picks it up after a restart
	}
	ctx, cancel := context.WithTimeout(r.ctx, 15*time.Minute)
	defer cancel()

	start := time.Now()
	snap, err := r.fetch.Fetch(ctx, ws.Owner, ws.Repo)
	if err != nil {
		r.fail(ws, err)
		return
	}
	// The deadline covers the mapping too: past it, or at shutdown, it stops.
	res, err := mapper.MapContext(ctx, os.DirFS(snap.Dir), mapper.DefaultLimits)
	if err != nil {
		r.fail(ws, err)
		return
	}
	saved, err := r.store.SaveMappedStack(ctx, ws.ID, snap.SHA, res.Items)
	if err != nil {
		r.fail(ws, err)
		return
	}
	r.log.Info("mapped repo", "repo", ws.FullName(), "commit", snap.SHA, "items", len(res.Items),
		"files", res.Files, "truncated", res.Truncated, "took", time.Since(start).Round(time.Millisecond))
	r.notify(saved)
}

func (r *Runner) set(id int64, state model.MapState, msg string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), 5*time.Second)
	defer cancel()
	ws, err := r.store.SetMapState(ctx, id, state, msg)
	if err != nil {
		r.log.Error("record mapping state", "workspace", id, "state", state, "err", err)
		return
	}
	r.notify(ws)
}

func (r *Runner) fail(ws model.Workspace, err error) {
	if r.ctx.Err() != nil {
		return // shutting down; Resume retries after the restart
	}
	r.log.Warn("mapping failed", "repo", ws.FullName(), "err", err)
	r.set(ws.ID, model.MapStateFailed, Explain(err))
}

// Explain turns a mapping error into a sentence for the confirm screen.
func Explain(err error) string {
	var se *gateway.StatusError
	switch {
	case errors.Is(err, gateway.ErrNotConnected):
		return "The GitHub connector does not reach this Sprite. Connect GitHub in the Sprites dashboard, then try again."
	case errors.As(err, &se) && se.Status == http.StatusNotFound:
		return "GitHub has no such repo, or the connector's account cannot see it."
	case errors.As(err, &se) && (se.Status == http.StatusUnauthorized || se.Status == http.StatusForbidden):
		return fmt.Sprintf("GitHub refused access (HTTP %d). Check the connector's account and scopes.", se.Status)
	case errors.Is(err, workspace.ErrTooLarge):
		return "The repo is larger than the limits for reading it."
	case errors.Is(err, context.DeadlineExceeded):
		return "Reading the repo took too long."
	}
	msg := err.Error()
	if i := strings.Index(msg, "?"); i >= 0 {
		msg = msg[:i] // never show a query string; download URLs carry tokens
	}
	return "Reading the repo failed: " + msg
}
