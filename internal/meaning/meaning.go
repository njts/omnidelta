// Package meaning finds the code an upstream change is about when no line
// of it names what changed. Each app's code is kept in a Pinecone index in
// pieces, one namespace per app, and a change's words are searched there
// by meaning. What a search finds is only a candidate: Jev decides whether
// the code uses what the change describes.
package meaning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/match"
	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/pinecone"
	"github.com/njts/omnidelta/internal/store"
)

// Vectors is the index the pieces are kept in: Pinecone, or a fake in tests.
type Vectors interface {
	Ensure(ctx context.Context) error
	Upsert(ctx context.Context, ns string, recs []pinecone.Record) error
	Delete(ctx context.Context, ns string, ids []string) error
	Clear(ctx context.Context, ns string) error
	Search(ctx context.Context, ns, text string, topK int, fields []string) ([]pinecone.Hit, pinecone.Usage, error)
	Stats(ctx context.Context) (pinecone.Stats, error)
}

// DefaultLimit is how many pieces of one app are kept: about 70,000 lines
// of code, more than most apps have, and at most about 600,000 embedding
// tokens, an eighth of the free plan's month.
const DefaultLimit = 4000

// Finder keeps each app's code in the index, at the commit Omnidelta last
// read, and searches it.
type Finder struct {
	Store   *store.Store
	Vectors Vectors
	Log     *slog.Logger
	Limit   int // pieces per app; DefaultLimit when zero

	// Settle is how long to wait, after writing, for new pieces to be
	// searchable: Pinecone makes writes visible within seconds, not at once.
	Settle time.Duration
}

// group is how many pieces are written before they are recorded, so an
// interrupted sync keeps what it wrote.
const group = 384

// Namespace is where an app's pieces are kept: a hash of the repo's name,
// so the index holds no names.
func Namespace(owner, repo string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(owner + "/" + repo)))
	return "app-" + hex.EncodeToString(sum[:8])
}

// Sync brings the index up to the app's commit: pieces the commit adds are
// written, pieces it no longer has are deleted, and the rest are left as
// they are. It returns what the index holds of the app afterwards.
// deps name the app's dependencies, so the code that imports them is
// kept first when an app has more pieces than the limit.
func (f *Finder) Sync(ctx context.Context, ws model.Workspace, ix *match.Index, sha string, deps []string) (store.CodeIndex, error) {
	ns := Namespace(ws.Owner, ws.Repo)
	ci, ok, err := f.Store.CodeIndex(ctx, ws.ID)
	if err != nil {
		return ci, err
	}
	limit := f.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	// Up to date, unless pieces were left out and the limit now has room.
	if ok && ci.SHA == sha && ci.Namespace == ns && ci.Error == "" && (ci.LeftOut == 0 || ci.Pieces >= limit) {
		return ci, nil
	}
	fail := func(held int, err error) (store.CodeIndex, error) {
		rec := store.CodeIndex{WorkspaceID: ws.ID, Namespace: ns, Pieces: held, Error: err.Error()}
		if serr := f.Store.SetCodeIndex(context.WithoutCancel(ctx), rec); serr != nil {
			f.Log.Error("meaning: record the index", "workspace", ws.ID, "err", serr)
		}
		return rec, err
	}
	if err := f.Vectors.Ensure(ctx); err != nil {
		return fail(ci.Pieces, err)
	}
	have, err := f.Store.CodePieces(ctx, ws.ID)
	if err != nil {
		return ci, err
	}
	if !ok || ci.Namespace != ns {
		// The namespace may hold pieces from before this database: start clean.
		if err := f.Vectors.Clear(ctx, ns); err != nil {
			return fail(0, err)
		}
		if err := f.Store.ClearCodePieces(ctx, ws.ID); err != nil {
			return ci, err
		}
		have = map[string]bool{}
	}

	pieces, left := ix.Pieces(limit, deps)
	want := make(map[string]bool, len(pieces))
	var add []pinecone.Record
	for _, p := range pieces {
		want[p.ID] = true
		if !have[p.ID] {
			add = append(add, pinecone.Record{ID: p.ID, Text: p.Text, Fields: map[string]any{"file": p.File, "from": p.From, "to": p.To}})
		}
	}
	var gone []string
	for id := range have {
		if !want[id] {
			gone = append(gone, id)
		}
	}
	held := len(have)
	for start := 0; start < len(add); start += group {
		part := add[start:min(start+group, len(add))]
		if err := f.Vectors.Upsert(ctx, ns, part); err != nil {
			return fail(held, err)
		}
		ids := make([]string, len(part))
		for i, r := range part {
			ids[i] = r.ID
		}
		if err := f.Store.AddCodePieces(ctx, ws.ID, ids); err != nil {
			return ci, err
		}
		held += len(part)
	}
	if len(gone) > 0 {
		if err := f.Vectors.Delete(ctx, ns, gone); err != nil {
			return fail(held, err)
		}
		if err := f.Store.RemoveCodePieces(ctx, ws.ID, gone); err != nil {
			return ci, err
		}
	}
	if len(add) > 0 {
		f.settle(ctx, ns, len(pieces))
	}
	ci = store.CodeIndex{WorkspaceID: ws.ID, Namespace: ns, SHA: sha, Pieces: len(pieces), LeftOut: left}
	if err := f.Store.SetCodeIndex(ctx, ci); err != nil {
		return ci, err
	}
	f.Log.Info("meaning: code indexed", "workspace", ws.ID, "pieces", len(pieces), "written", len(add), "deleted", len(gone), "left_out", left)
	return ci, nil
}

// settle waits until the index counts n pieces for the namespace, or for
// Settle at most, so a search right after a write finds what was written.
func (f *Finder) settle(ctx context.Context, ns string, n int) {
	wait := f.Settle
	if wait == 0 {
		wait = time.Minute
	}
	deadline := time.Now().Add(wait)
	for {
		st, err := f.Vectors.Stats(ctx)
		if err == nil && st.Namespaces[ns] >= n {
			return
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			f.Log.Warn("meaning: new pieces not all searchable yet", "namespace", ns, "want", n, "have", st.Namespaces[ns], "err", err)
			return
		}
		t := time.NewTimer(min(2*time.Second, wait))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// Found is a piece of code a search found.
type Found struct {
	File  string
	From  int
	To    int
	Score float64 // how close in meaning, as Pinecone measures it
}

// Location names the piece as file:first-last.
func (f Found) Location() string { return fmt.Sprintf("%s:%d-%d", f.File, f.From, f.To) }

// Search finds up to k pieces of the app's code closest in meaning to
// text, each at least floor close.
func (f *Finder) Search(ctx context.Context, ws model.Workspace, text string, k int, floor float64) ([]Found, error) {
	hits, _, err := f.Vectors.Search(ctx, Namespace(ws.Owner, ws.Repo), text, k, []string{"file", "from", "to"})
	if err != nil {
		return nil, err
	}
	var out []Found
	for _, h := range hits {
		file, _ := h.Fields["file"].(string)
		from, to := number(h.Fields["from"]), number(h.Fields["to"])
		if h.Score < floor || file == "" || from < 1 || to < from {
			continue
		}
		out = append(out, Found{File: file, From: from, To: to, Score: h.Score})
	}
	return out, nil
}

// number reads a field Pinecone returns: JSON numbers come back as floats.
func number(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// IsQuota reports whether err is the plan's monthly limit.
func IsQuota(err error) bool { return errors.Is(err, pinecone.ErrQuota) }
