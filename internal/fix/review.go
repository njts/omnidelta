package fix

import (
	"context"
	"log/slog"
	"sync"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

// PullStates tells what became of a pull request; *github.Client does.
type PullStates interface {
	PullState(ctx context.Context, owner, repo string, number int) (string, error)
}

// Reviews follows the draft pull requests Omnidelta opened. When one is
// merged, its card moves from In review to Done; a card a person moved
// elsewhere meanwhile stays where they put it. One closed without merging
// keeps its column and says so: whether to draft it again or dismiss the
// card is the person's call.
type Reviews struct {
	Store  *store.Store
	GitHub PullStates
	Log    *slog.Logger
	Notify func(model.Card)

	mu sync.Mutex // one check at a time
}

// Check looks at every pull request last seen open and reports how many
// cards it moved.
func (r *Reviews) Check(ctx context.Context) int {
	if !r.mu.TryLock() {
		return 0
	}
	defer r.mu.Unlock()
	prs, err := r.Store.OpenPRs(ctx)
	if err != nil {
		r.Log.Error("reviews: list pull requests", "err", err)
		return 0
	}
	moved := 0
	for _, pr := range prs {
		state, err := r.GitHub.PullState(ctx, pr.Owner, pr.Repo, pr.PRNumber)
		if err != nil {
			r.Log.Warn("reviews: read pull request", "repo", pr.Owner+"/"+pr.Repo, "pr", pr.PRNumber, "err", err)
			continue
		}
		if state == "open" {
			r.Store.SetPRState(ctx, pr.RunID, state)
			continue
		}
		save := r.Store.SetPRState(ctx, pr.RunID, state)
		if state == "merged" {
			// Merged by a person on GitHub: recorded like an auto-update
			// merge, for the activity list.
			save = r.Store.SetMerged(ctx, pr.RunID, "", "Merged on GitHub.")
		}
		if err := save; err != nil {
			r.Log.Error("reviews: save state", "pr", pr.PRNumber, "err", err)
			continue
		}
		card, err := r.Store.Card(ctx, pr.CardID)
		if state == "merged" {
			c, ok, merr := r.Store.MoveCardIf(ctx, pr.CardID, model.ColumnInReview, model.ColumnDone)
			if merr != nil {
				r.Log.Error("reviews: move card", "card", pr.CardID, "err", merr)
			}
			if ok {
				card, err = c, nil
				moved++
				r.Store.MoveSiblingsDone(ctx, c)
			}
		}
		r.Log.Info("pull request "+state, "repo", pr.Owner+"/"+pr.Repo, "pr", pr.PRNumber, "card", pr.CardID)
		if err == nil && r.Notify != nil {
			r.Notify(card)
		}
	}
	return moved
}
