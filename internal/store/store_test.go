package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func date(s string) *time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestOpenTwiceKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(context.Background(), "njts", "omnidelta-demo"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path) // migrations must not run again
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, err := s.WorkspaceSummaries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 {
		t.Fatalf("got %d workspaces after reopen, want 1", len(ws))
	}
}

func TestCreateWorkspaceIsIdempotentAndCaseInsensitive(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	a, err := s.CreateWorkspace(ctx, "njts", "omnidelta-demo")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateWorkspace(ctx, "NJTS", "Omnidelta-Demo")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID {
		t.Fatalf("same repo got two workspaces: %d and %d", a.ID, b.ID)
	}
	if a.FullName() != "njts/omnidelta-demo" {
		t.Fatalf("FullName = %q", a.FullName())
	}
	if _, err := s.Workspace(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing workspace: got %v, want ErrNotFound", err)
	}
}

func TestInsertCardValidation(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	valid := model.Card{WorkspaceID: ws.ID, Title: "t", Kind: model.KindSecurity, Verdict: model.VerdictBreaking, Confidence: 0.9}

	tests := []struct {
		name   string
		change func(*model.Card)
	}{
		{"no workspace", func(c *model.Card) { c.WorkspaceID = 0 }},
		{"no title", func(c *model.Card) { c.Title = "  " }},
		{"bad kind", func(c *model.Card) { c.Kind = "rumour" }},
		{"bad verdict", func(c *model.Card) { c.Verdict = "panic" }},
		{"confidence above 1", func(c *model.Card) { c.Confidence = 1.2 }},
		{"confidence below 0", func(c *model.Card) { c.Confidence = -0.1 }},
		{"bad column", func(c *model.Card) { c.Column = "later" }},
		{"severity on non-security", func(c *model.Card) { c.Kind = model.KindFeature; c.Severity = model.SeverityHigh }},
		{"bad severity", func(c *model.Card) { c.Severity = "spicy" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := valid
			tt.change(&c)
			if _, err := s.InsertCard(ctx, c); err == nil {
				t.Fatal("InsertCard accepted an invalid card")
			}
		})
	}
	if _, err := s.InsertCard(ctx, valid); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
}

func TestInsertCardRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	in := model.Card{
		WorkspaceID: ws.ID,
		Title:       "Draft PR: upgrade lodash to 4.17.21",
		Kind:        model.KindSecurity,
		Verdict:     model.VerdictBreaking,
		Confidence:  0.87,
		Deadline:    date("2026-12-01"),
		Severity:    model.SeverityHigh,
		Evidence:    []model.Evidence{{File: "web/src/receipt.js", Line: 12, Snippet: "_.template(src)"}},
		SourceURL:   "https://osv.dev/vulnerability/GHSA-35jh-r3h4-6jhm",
	}
	out, err := s.InsertCard(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Column != model.ColumnNew {
		t.Errorf("Column = %q, want new", out.Column)
	}
	if out.Deadline == nil || out.Deadline.Format("2006-01-02") != "2026-12-01" {
		t.Errorf("Deadline = %v", out.Deadline)
	}
	if out.Severity != model.SeverityHigh || out.Confidence != 0.87 {
		t.Errorf("Severity/Confidence = %q/%v", out.Severity, out.Confidence)
	}
	if len(out.Evidence) != 1 || out.Evidence[0].Location() != "web/src/receipt.js:12" {
		t.Errorf("Evidence = %+v", out.Evidence)
	}
	if out.CreatedAt.IsZero() {
		t.Error("CreatedAt not set")
	}
}

func TestMoveCardRecordsMoves(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	c, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "t", Kind: model.KindDeprecation, Verdict: model.VerdictActByDate, Confidence: 0.6})
	if err != nil {
		t.Fatal(err)
	}

	moved, err := s.MoveCard(ctx, c.ID, model.ColumnDoIt)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Column != model.ColumnDoIt {
		t.Fatalf("Column = %q, want do_it", moved.Column)
	}
	if _, err := s.MoveCard(ctx, c.ID, model.ColumnDoIt); err != nil { // no-op move
		t.Fatal(err)
	}
	moves, err := s.Moves(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(moves) != 1 || moves[0].From != model.ColumnNew || moves[0].To != model.ColumnDoIt {
		t.Fatalf("moves = %+v, want one new→do_it", moves)
	}

	if _, err := s.MoveCard(ctx, c.ID, "later"); err == nil {
		t.Error("unknown column accepted")
	}
	if _, err := s.MoveCard(ctx, 999, model.ColumnDone); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing card: got %v, want ErrNotFound", err)
	}
}

func TestAttentionCards(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	a, _ := s.CreateWorkspace(ctx, "o", "a")
	b, _ := s.CreateWorkspace(ctx, "o", "b")
	add := func(ws int64, title string, k model.Kind, v model.Verdict, deadline *time.Time, col model.Column) {
		t.Helper()
		if _, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws, Title: title, Kind: k, Verdict: v, Confidence: 0.8, Deadline: deadline, Column: col}); err != nil {
			t.Fatal(err)
		}
	}
	add(a.ID, "breaking api", model.KindAPIChange, model.VerdictBreaking, nil, "")
	add(b.ID, "dated deprecation", model.KindDeprecation, model.VerdictActByDate, date("2026-12-15"), "")
	add(b.ID, "security", model.KindSecurity, model.VerdictWorthImplementing, nil, "")
	add(a.ID, "feature", model.KindFeature, model.VerdictWorthImplementing, nil, "")              // not attention
	add(a.ID, "ignored security", model.KindSecurity, model.VerdictIgnore, nil, "")               // ignored
	add(a.ID, "done breaking", model.KindAPIChange, model.VerdictBreaking, nil, model.ColumnDone) // closed
	add(a.ID, "dated soonest", model.KindEndOfLife, model.VerdictActByDate, date("2026-12-01"), "")

	got, err := s.AttentionCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, c := range got {
		titles = append(titles, c.Title)
		if !c.NeedsAttention() {
			t.Errorf("%q returned but NeedsAttention() is false", c.Title)
		}
	}
	want := []string{"dated soonest", "dated deprecation", "breaking api", "security"}
	if len(titles) != len(want) {
		t.Fatalf("got %q, want %q", titles, want)
	}
	for i := range want {
		if titles[i] != want[i] {
			t.Fatalf("got %q, want %q", titles, want)
		}
	}
	if got[0].Workspace != "o/a" {
		t.Errorf("Workspace = %q, want o/a", got[0].Workspace)
	}
}

func TestWorkspaceSummariesCountOpenCards(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "o", "r")
	s.CreateWorkspace(ctx, "o", "empty")
	add := func(k model.Kind, v model.Verdict, col model.Column, deadline *time.Time) {
		t.Helper()
		if _, err := s.InsertCard(ctx, model.Card{WorkspaceID: ws.ID, Title: "t", Kind: k, Verdict: v, Confidence: 0.5, Column: col, Deadline: deadline}); err != nil {
			t.Fatal(err)
		}
	}
	add(model.KindAPIChange, model.VerdictBreaking, "", nil)
	add(model.KindDeprecation, model.VerdictWorthImplementing, model.ColumnNeedsYou, date("2026-12-01")) // dated by deadline
	add(model.KindSecurity, model.VerdictActByDate, model.ColumnDoIt, nil)                               // dated and security
	add(model.KindSecurity, model.VerdictIgnore, "", nil)                                                // open, counts nowhere else
	add(model.KindAPIChange, model.VerdictBreaking, model.ColumnDone, nil)                               // closed
	add(model.KindSecurity, model.VerdictBreaking, model.ColumnDismissed, nil)                           // closed

	got, err := s.WorkspaceSummaries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Repo != "empty" || got[0].Open != 0 {
		t.Fatalf("summaries = %+v", got)
	}
	r := got[1]
	if r.Open != 4 || r.Breaking != 1 || r.Dated != 2 || r.Security != 1 {
		t.Fatalf("o/r = open %d, breaking %d, dated %d, security %d; want 4, 1, 2, 1", r.Open, r.Breaking, r.Dated, r.Security)
	}
}
