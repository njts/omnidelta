package store

import (
	"context"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

func TestCodeIndexKeepsTheLastGoodCommitOnAFailure(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "acme", "shop")
	if _, ok, _ := s.CodeIndex(ctx, ws.ID); ok {
		t.Fatal("a record before any index")
	}
	if err := s.SetCodeIndex(ctx, CodeIndex{WorkspaceID: ws.ID, Namespace: "app-1", SHA: "a1", Pieces: 40, LeftOut: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCodeIndex(ctx, CodeIndex{WorkspaceID: ws.ID, Namespace: "app-1", SHA: "b2", Pieces: 41, Error: "HTTP 503"}); err != nil {
		t.Fatal(err)
	}
	ci, ok, err := s.CodeIndex(ctx, ws.ID)
	if err != nil || !ok || ci.SHA != "a1" || ci.Pieces != 41 || ci.LeftOut != 2 || ci.Error != "HTTP 503" || ci.IndexedAt == nil {
		t.Errorf("after a failure: %+v, %v", ci, err)
	}

	s.AddCodePieces(ctx, ws.ID, []string{"p1", "p2", "p3"})
	s.RemoveCodePieces(ctx, ws.ID, []string{"p2"})
	have, _ := s.CodePieces(ctx, ws.ID)
	if len(have) != 2 || !have["p1"] || !have["p3"] {
		t.Errorf("pieces = %v", have)
	}
	s.ClearCodePieces(ctx, ws.ID)
	if have, _ := s.CodePieces(ctx, ws.ID); len(have) != 0 {
		t.Errorf("after clearing: %v", have)
	}
}

func TestAChangeFoundByMeaningLaterBecomesAnUpdate(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	ws, _ := s.CreateWorkspace(ctx, "acme", "shop")
	const src = "https://github.com/stripe/stripe-python/releases"
	s.AddEntries(ctx, []Entry{{SourceURL: src, Key: "v16", Title: "v16", URL: src + "/tag/v16", Version: "16.0.0"}})
	entries, _ := s.NewEntries(ctx, []string{src})
	s.SaveRead(ctx, entries[0].ID, []Change{
		{Kind: model.KindAPIChange, Title: "positional path parameters", Quote: "q1", QuoteURL: src},
		{Kind: model.KindFeature, Title: "payment links", Quote: "q2", QuoteURL: src},
		{Kind: model.KindDeprecation, Title: "agent toolkit removed", Quote: "q3", QuoteURL: src},
	}, "m", 0)
	changes, _ := s.Changes(ctx, []string{src})
	byTitle := map[string]Change{}
	for _, c := range changes {
		byTitle[c.Title] = c
		if _, err := s.SaveJudgment(ctx, Judgment{WorkspaceID: ws.ID, ChangeID: c.ID}, nil); err != nil {
			t.Fatal(err)
		}
	}
	kinds := []model.Kind{model.KindAPIChange, model.KindDeprecation, model.KindEndOfLife}
	waiting, err := s.MeaningBacklog(ctx, ws.ID, []string{src}, kinds, 10)
	if err != nil || len(waiting) != 2 {
		t.Fatalf("waiting = %v, %v; want the API change and the deprecation", waiting, err)
	}

	// The deprecation: Jev finds no use of it.
	toolkit := byTitle["agent toolkit removed"]
	if _, err := s.SaveJudgment(ctx, Judgment{WorkspaceID: ws.ID, ChangeID: toolkit.ID, Searched: true, MeaningP: 0.08, DecidedBy: "jev-1.14.0"}, nil); err != nil {
		t.Fatal(err)
	}
	// The API change: found by meaning, it becomes an update.
	api := byTitle["positional path parameters"]
	card, err := s.SaveJudgment(ctx, Judgment{WorkspaceID: ws.ID, ChangeID: api.ID, Matched: true, Verdict: model.VerdictBreaking, Confidence: 0.8,
		DecidedBy: "jev-1.14.0", FoundBy: FoundByMeaning, Searched: true, MeaningP: 0.86},
		&model.Card{WorkspaceID: ws.ID, Title: api.Title, Kind: model.KindAPIChange, Verdict: model.VerdictBreaking, Confidence: 0.8,
			Evidence: []model.Evidence{{File: "api/orders.py", Line: 5, Snippet: "stripe.Refund.create(", Found: model.FoundByMeaning, Score: 0.41, Touch: 0.86}}})
	if err != nil || card.ID == 0 {
		t.Fatalf("card = %+v, %v", card, err)
	}
	if ev := card.Evidence[0]; ev.Found != model.FoundByMeaning || ev.Score != 0.41 || ev.Touch != 0.86 {
		t.Errorf("evidence read back = %+v", card.Evidence)
	}
	if waiting, _ := s.MeaningBacklog(ctx, ws.ID, []string{src}, kinds, 10); len(waiting) != 0 {
		t.Errorf("still waiting: %v", waiting)
	}
	// A matched change is never judged again.
	if _, err := s.SaveJudgment(ctx, Judgment{WorkspaceID: ws.ID, ChangeID: api.ID}, nil); err != nil {
		t.Fatal(err)
	}

	f, err := s.Agent(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if f.Compared != 3 || f.ByName != 0 || f.ByMeaning != 1 || f.Searched != 2 || f.Judged != 2 {
		t.Errorf("facts = compared %d, by name %d, by meaning %d, searched %d, judged %d", f.Compared, f.ByName, f.ByMeaning, f.Searched, f.Judged)
	}
}
