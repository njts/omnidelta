package meaning

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/njts/omnidelta/internal/match"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/pinecone"
	"github.com/njts/omnidelta/internal/store"
)

// fakeVectors keeps records in memory and scores a search by the words a
// record shares with it.
type fakeVectors struct {
	mu       sync.Mutex
	ns       map[string]map[string]pinecone.Record
	written  int
	deleted  int
	cleared  int
	failNext error
}

func (v *fakeVectors) Ensure(context.Context) error { return nil }

func (v *fakeVectors) Upsert(_ context.Context, ns string, recs []pinecone.Record) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.failNext; err != nil {
		v.failNext = nil
		return err
	}
	if v.ns == nil {
		v.ns = map[string]map[string]pinecone.Record{}
	}
	if v.ns[ns] == nil {
		v.ns[ns] = map[string]pinecone.Record{}
	}
	for _, r := range recs {
		v.ns[ns][r.ID] = r
	}
	v.written += len(recs)
	return nil
}

func (v *fakeVectors) Delete(_ context.Context, ns string, ids []string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, id := range ids {
		delete(v.ns[ns], id)
	}
	v.deleted += len(ids)
	return nil
}

func (v *fakeVectors) Clear(_ context.Context, ns string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.ns, ns)
	v.cleared++
	return nil
}

func (v *fakeVectors) Search(_ context.Context, ns, text string, k int, _ []string) ([]pinecone.Hit, pinecone.Usage, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	words := strings.Fields(strings.ToLower(text))
	var hits []pinecone.Hit
	for id, r := range v.ns[ns] {
		n := 0
		for _, w := range words {
			if strings.Contains(strings.ToLower(r.Text), w) {
				n++
			}
		}
		fields := map[string]any{}
		for k, f := range r.Fields { // as JSON returns them
			if i, ok := f.(int); ok {
				fields[k] = float64(i)
			} else {
				fields[k] = f
			}
		}
		hits = append(hits, pinecone.Hit{ID: id, Score: float64(n) / float64(len(words)), Fields: fields})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits[:min(k, len(hits))], pinecone.Usage{}, nil
}

func (v *fakeVectors) Stats(context.Context) (pinecone.Stats, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	st := pinecone.Stats{Exists: true, Namespaces: map[string]int{}}
	for ns, recs := range v.ns {
		st.Namespaces[ns] = len(recs)
		st.Total += len(recs)
	}
	return st, nil
}

func setup(t *testing.T) (*store.Store, model.Workspace, *fakeVectors, *Finder) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, _ := st.CreateWorkspace(context.Background(), "njts", "omnidelta-demo")
	v := &fakeVectors{}
	return st, ws, v, &Finder{Store: st, Vectors: v, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Settle: time.Second}
}

func index(t *testing.T, files map[string]string) *match.Index {
	t.Helper()
	fsys := fstest.MapFS{}
	for p, s := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(s)}
	}
	ix, err := match.NewIndex(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

const (
	dockerfile = "FROM python:3.8-slim-bullseye\nWORKDIR /app\nCOPY requirements.txt .\nRUN pip install -r requirements.txt\n"
	orders     = "import stripe\n\ndef charge(total, token):\n    return stripe.Charge.create(amount=total, currency='usd', source=token)\n"
)

func TestSyncWritesOnlyWhatTheCommitChanged(t *testing.T) {
	st, ws, v, f := setup(t)
	ctx := context.Background()
	ns := Namespace(ws.Owner, ws.Repo)
	if !strings.HasPrefix(ns, "app-") || strings.Contains(ns, "omnidelta") {
		t.Errorf("namespace %q names the repo", ns)
	}

	ci, err := f.Sync(ctx, ws, index(t, map[string]string{"api/Dockerfile": dockerfile, "api/orders.py": orders}), "sha1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ci.SHA != "sha1" || ci.Pieces != 2 || v.written != 2 || v.cleared != 1 {
		t.Fatalf("first sync: %+v, written %d, cleared %d", ci, v.written, v.cleared)
	}
	if rec, ok, _ := st.CodeIndex(ctx, ws.ID); !ok || rec.IndexedAt == nil || rec.Namespace != ns {
		t.Errorf("recorded %+v", rec)
	}

	if _, err := f.Sync(ctx, ws, index(t, map[string]string{"api/Dockerfile": dockerfile, "api/orders.py": orders}), "sha1", nil); err != nil || v.written != 2 {
		t.Errorf("the same commit is written again: %d, %v", v.written, err)
	}

	edited := strings.Replace(dockerfile, "3.8", "3.12", 1)
	ci, err = f.Sync(ctx, ws, index(t, map[string]string{"api/Dockerfile": edited, "api/orders.py": orders}), "sha2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.written != 3 || v.deleted != 1 || v.cleared != 1 || ci.Pieces != 2 || len(v.ns[ns]) != 2 {
		t.Errorf("second commit: written %d deleted %d cleared %d, %+v, %d in the index", v.written, v.deleted, v.cleared, ci, len(v.ns[ns]))
	}
	have, _ := st.CodePieces(ctx, ws.ID)
	for id := range v.ns[ns] {
		if !have[id] {
			t.Errorf("piece %s is in the index but not recorded", id)
		}
	}
}

func TestSyncAddsWhatWasLeftOutWhenTheLimitGrows(t *testing.T) {
	_, ws, v, f := setup(t)
	ctx := context.Background()
	ix := index(t, map[string]string{"api/Dockerfile": dockerfile, "api/orders.py": orders})
	f.Limit = 1
	if ci, err := f.Sync(ctx, ws, ix, "sha1", nil); err != nil || ci.Pieces != 1 || ci.LeftOut != 1 {
		t.Fatalf("with room for one: %+v, %v", ci, err)
	}
	if _, err := f.Sync(ctx, ws, ix, "sha1", nil); err != nil || v.written != 1 {
		t.Errorf("synced again with no more room: written %d, %v", v.written, err)
	}
	f.Limit = 10
	if ci, err := f.Sync(ctx, ws, ix, "sha1", nil); err != nil || ci.Pieces != 2 || ci.LeftOut != 0 || v.written != 2 {
		t.Errorf("with room for all: %+v, written %d, %v", ci, v.written, err)
	}
}

func TestSyncRecordsAFailureAndTriesAgain(t *testing.T) {
	st, ws, v, f := setup(t)
	ctx := context.Background()
	ix := index(t, map[string]string{"api/Dockerfile": dockerfile})
	v.failNext = errors.New("pinecone: write 1 records: HTTP 500")
	if _, err := f.Sync(ctx, ws, ix, "sha1", nil); err == nil {
		t.Fatal("no error")
	}
	rec, _, _ := st.CodeIndex(ctx, ws.ID)
	if rec.Error == "" || rec.SHA != "" {
		t.Errorf("after a failure: %+v", rec)
	}
	if _, err := f.Sync(ctx, ws, ix, "sha1", nil); err != nil {
		t.Fatal(err)
	}
	rec, _, _ = st.CodeIndex(ctx, ws.ID)
	if rec.Error != "" || rec.SHA != "sha1" || rec.Pieces != 1 {
		t.Errorf("after trying again: %+v", rec)
	}
}

func TestSearchKeepsWhatIsCloseEnough(t *testing.T) {
	_, ws, _, f := setup(t)
	ctx := context.Background()
	if _, err := f.Sync(ctx, ws, index(t, map[string]string{"api/Dockerfile": dockerfile, "api/orders.py": orders}), "sha1", nil); err != nil {
		t.Fatal(err)
	}
	found, err := f.Search(ctx, ws, "python 3.8 slim image", 3, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].File != "api/Dockerfile" || found[0].From != 1 || found[0].To != 4 || found[0].Location() != "api/Dockerfile:1-4" {
		t.Errorf("found %+v", found)
	}
}
