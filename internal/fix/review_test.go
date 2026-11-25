package fix

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/njts/omnidelta/internal/model"
	"github.com/njts/omnidelta/internal/store"
)

type fakePulls map[string]string // owner/repo#n → state

func (f fakePulls) PullState(_ context.Context, owner, repo string, n int) (string, error) {
	s, ok := f[fmt.Sprintf("%s/%s#%d", owner, repo, n)]
	if !ok {
		return "", fmt.Errorf("no such pull request")
	}
	return s, nil
}

func TestMergedPullRequestsMoveTheirCardsToDone(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ws, _ := st.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	st.SetReportOnly(ctx, ws.ID, false)
	other, _ := st.CreateWorkspace(ctx, "pallets", "flask") // report-only: never has pull requests checked

	withPR := func(wsID int64, title string, pr int, col model.Column) model.Card {
		c, err := st.InsertCard(ctx, model.Card{WorkspaceID: wsID, Title: title, Kind: model.KindAPIChange, Verdict: model.VerdictBreaking, Confidence: 0.9})
		if err != nil {
			t.Fatal(err)
		}
		run, _ := st.StartRun(ctx, c.ID, "Drafting")
		st.FinishRun(ctx, run, store.RunEnd{Step: "Opened", PRURL: fmt.Sprintf("https://github.com/x/y/pull/%d", pr), PRNumber: pr})
		st.MoveCard(ctx, c.ID, model.ColumnInReview)
		if col != model.ColumnInReview {
			st.MoveCard(ctx, c.ID, col) // a person moved it after the pull request opened
		}
		return c
	}
	merged := withPR(ws.ID, "openai 1.0", 2, model.ColumnInReview)
	closed := withPR(ws.ID, "werkzeug 3", 3, model.ColumnInReview)
	open := withPR(ws.ID, "stripe 13", 4, model.ColumnInReview)
	movedAway := withPR(ws.ID, "lodash", 5, model.ColumnDoIt)
	withPR(other.ID, "not ours", 6, model.ColumnInReview)

	pulls := fakePulls{"njts/omnidelta-demo#2": "merged", "njts/omnidelta-demo#3": "closed", "njts/omnidelta-demo#4": "open",
		"njts/omnidelta-demo#5": "merged"}
	var told []int64
	r := &Reviews{Store: st, GitHub: pulls, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Notify: func(c model.Card) { told = append(told, c.ID) }}
	if n := r.Check(ctx); n != 1 {
		t.Errorf("moved %d cards, want 1", n)
	}
	for _, tt := range []struct {
		card  model.Card
		col   model.Column
		state string
	}{
		{merged, model.ColumnDone, "merged"},
		{closed, model.ColumnInReview, "closed"},
		{open, model.ColumnInReview, "open"},
		{movedAway, model.ColumnDoIt, "merged"},
	} {
		c, _ := st.Card(ctx, tt.card.ID)
		if c.Column != tt.col || c.Work == nil || c.Work.PRState != tt.state {
			t.Errorf("%s: in %s, pull request %+v", c.Title, c.Column, c.Work)
		}
	}
	if len(told) != 3 {
		t.Errorf("notified about %v", told)
	}
	// Merged and closed pull requests are not read again.
	prs, _ := st.OpenPRs(ctx)
	if len(prs) != 1 || prs[0].CardID != open.ID {
		t.Errorf("still followed: %+v", prs)
	}
}
