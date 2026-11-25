package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/gateway"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
	"github.com/njts/omnidelta/internal/workspace"
)

type dirFetcher struct {
	dir  string
	err  error
	wait chan struct{}
}

func (f *dirFetcher) Fetch(ctx context.Context, owner, repo string) (workspace.Snapshot, error) {
	if f.wait != nil {
		select {
		case <-f.wait:
		case <-ctx.Done():
			return workspace.Snapshot{}, ctx.Err()
		}
	}
	if f.err != nil {
		return workspace.Snapshot{}, f.err
	}
	return workspace.Snapshot{Dir: f.dir, SHA: "abc123"}, nil
}

type recorder struct {
	mu     sync.Mutex
	states []model.MapState
	done   chan model.Workspace
}

func (r *recorder) notify(ws model.Workspace) {
	r.mu.Lock()
	r.states = append(r.states, ws.MapState)
	r.mu.Unlock()
	if ws.MapState == model.MapStateMapped || ws.MapState == model.MapStateFailed {
		r.done <- ws
	}
}

func setup(t *testing.T, f workspace.Fetcher) (*store.Store, *Runner, *recorder, model.Workspace) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, _ := st.CreateWorkspace(context.Background(), "njts", "omnidelta-demo")
	rec := &recorder{done: make(chan model.Workspace, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	r := New(ctx, st, f, slog.New(slog.NewTextHandler(io.Discard, nil)), rec.notify)
	t.Cleanup(func() { cancel(); r.Wait() })
	return st, r, rec, ws
}

func wait(t *testing.T, rec *recorder) model.Workspace {
	t.Helper()
	select {
	case ws := <-rec.done:
		return ws
	case <-time.After(10 * time.Second):
		t.Fatal("mapping did not finish")
	}
	return model.Workspace{}
}

func TestRunnerMapsAndSaves(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "requirements.txt"), []byte("flask==2.2.2\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".nvmrc"), []byte("16\n"), 0o644)
	st, r, rec, ws := setup(t, &dirFetcher{dir: dir})

	if !r.Start(ws) {
		t.Fatal("Start refused a new mapping")
	}
	got := wait(t, rec)
	if got.MapState != model.MapStateMapped || got.CommitSHA != "abc123" {
		t.Fatalf("workspace = %+v", got)
	}
	items, _ := st.StackItems(context.Background(), ws.ID)
	if len(items) != 2 || items[0].Name != "nodejs" || items[1].Name != "flask" {
		t.Errorf("items = %+v", items)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if fmt.Sprint(rec.states) != "[mapping mapped]" {
		t.Errorf("notified states = %v", rec.states)
	}
}

func TestRunnerRunsOnceAtATimeAndRecordsFailures(t *testing.T) {
	f := &dirFetcher{err: &gateway.StatusError{Provider: "github", Status: http.StatusNotFound}, wait: make(chan struct{})}
	_, r, rec, ws := setup(t, f)
	if !r.Start(ws) || r.Start(ws) {
		t.Fatal("a second mapping of the same workspace started")
	}
	close(f.wait)
	got := wait(t, rec)
	if got.MapState != model.MapStateFailed || !strings.Contains(got.MapError, "no such repo") {
		t.Fatalf("workspace = %+v", got)
	}
	if !r.Start(ws) {
		t.Error("a failed mapping could not be retried")
	}
	wait(t, rec)
}

func TestResumeRestartsInterruptedMappings(t *testing.T) {
	st, r, rec, ws := setup(t, &dirFetcher{dir: t.TempDir()})
	st.SetMapState(context.Background(), ws.ID, model.MapStateMapping, "")
	r.Resume(context.Background())
	if got := wait(t, rec); got.MapState != model.MapStateMapped {
		t.Fatalf("workspace = %+v", got)
	}
}

func TestExplain(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("github: %w", gateway.ErrNotConnected), "GitHub connector does not reach"},
		{&gateway.StatusError{Status: 403}, "refused access (HTTP 403)"},
		{workspace.ErrTooLarge, "larger than the limits"},
		{context.DeadlineExceeded, "took too long"},
		{errors.New(`Get "https://codeload.github.com/x?token=SECRET": EOF`), "Reading the repo failed"},
	} {
		got := Explain(tt.err)
		if !strings.Contains(got, tt.want) || strings.Contains(got, "SECRET") {
			t.Errorf("Explain(%v) = %q", tt.err, got)
		}
	}
}
