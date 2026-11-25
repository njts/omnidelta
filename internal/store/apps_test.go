package store

import (
	"context"
	"testing"

	"github.com/njts/omnidelta/internal/model"
)

func TestAppCountsCountUpgradesAsTheUpdatesPageShowsThem(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, err := s.CreateWorkspace(ctx, "njts", "demo")
	if err != nil {
		t.Fatal(err)
	}
	add := func(dep, target string, v model.Verdict, col model.Column) {
		t.Helper()
		if _, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: dep + " " + target, Kind: model.KindAPIChange,
			Verdict: v, Confidence: 0.8, Column: col, Dependency: dep, Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	// One upgrade with two changes: its row shows the more urgent one.
	add("npm:lodash", "4.18.0", model.VerdictWorthImplementing, model.ColumnNew)
	add("npm:lodash", "4.18.0", model.VerdictIgnore, model.ColumnNeedsYou)
	add("PyPI:flask", "3.1.3", model.VerdictWorthImplementing, model.ColumnNeedsYou)
	add("runtime:python", "", model.VerdictBreaking, model.ColumnNew)
	add("runtime:node", "", model.VerdictBreaking, model.ColumnDone)

	counts, err := s.AppCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[ws.ID]; got.Updates != 3 || got.NeedsYou != 1 {
		t.Errorf("counts = %+v, want 3 updates, 1 for you to decide", got)
	}
}
