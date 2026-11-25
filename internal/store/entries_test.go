package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

func TestEntriesAndChanges(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	const rel = "https://github.com/openai/openai-python/releases"
	const log = "https://github.com/openai/openai-python/blob/main/CHANGELOG.md"
	pub := time.Date(2023, 11, 6, 19, 27, 0, 0, time.UTC)
	v1 := Entry{SourceURL: rel, Key: "v1.0.0", Title: "v1.0.0", URL: rel + "/tag/v1.0.0", Version: "1.0.0", Published: &pub,
		Docs: []Doc{{URL: rel + "/tag/v1.0.0", Text: "A new major version"}}}

	n, err := s.AddEntries(ctx, []Entry{v1, {SourceURL: rel, Key: "v2.0.0", Title: "v2.0.0", URL: rel, Version: "2.0.0"}})
	if err != nil || n != 2 {
		t.Fatalf("added %d, err %v", n, err)
	}
	if n, _ := s.AddEntries(ctx, []Entry{v1}); n != 0 {
		t.Errorf("a known entry was added again")
	}
	fresh, err := s.NewEntries(ctx, []string{rel})
	if err != nil || len(fresh) != 2 || fresh[0].Docs[0].Text != "A new major version" || !fresh[0].Published.Equal(pub) {
		t.Fatalf("new entries = %+v, err %v", fresh, err)
	}

	deadline := time.Date(2024, 9, 13, 0, 0, 0, 0, time.UTC)
	err = s.SaveRead(ctx, fresh[0].ID, []Change{{Kind: model.KindAPIChange, Title: "Use a client", Quote: "openai.ChatCompletion.create",
		QuoteURL: rel, Deadline: &deadline, Symbols: []string{"openai.ChatCompletion.create"}}}, "claude-haiku-5-5", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRead(ctx, fresh[1].ID, []Change{{Kind: "rumour", Title: "x"}}, "m", 0); err == nil {
		t.Error("an unknown kind was saved")
	}
	if err := s.MarkEntry(ctx, fresh[1].ID, "skipped", "already read from the changelog"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkEntry(ctx, fresh[1].ID, "done", ""); err == nil {
		t.Error("an unknown status was accepted")
	}
	if left, _ := s.NewEntries(ctx, []string{rel}); len(left) != 0 {
		t.Errorf("entries still new: %+v", left)
	}
	if read, _ := s.VersionRead(ctx, []string{log, rel}, "1.0.0"); !read {
		t.Error("version 1.0.0 was read from the releases")
	}
	if read, _ := s.VersionRead(ctx, []string{log}, "1.0.0"); read {
		t.Error("version 1.0.0 was not read from the changelog")
	}

	changes, err := s.Changes(ctx, []string{rel})
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes = %+v, err %v", changes, err)
	}
	c := changes[0]
	if c.EntryVersion != "1.0.0" || c.Symbols[0] != "openai.ChatCompletion.create" || !c.Deadline.Equal(deadline) || c.SourceURL != rel {
		t.Errorf("change = %+v", c)
	}
}

func TestFetches(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	const u = "https://platform.openai.com/docs/deprecations"
	if _, ok, err := s.LastFetch(ctx, u); ok || err != nil {
		t.Fatalf("never fetched: ok %v, err %v", ok, err)
	}
	s.SaveFetch(ctx, Fetch{URL: u, OK: true, SnapshotKey: "snapshots/a/1.txt", Entries: 1})
	s.SaveFetch(ctx, Fetch{URL: u, OK: false, Error: "HTTP 403"})
	f, ok, err := s.LastFetch(ctx, u)
	if err != nil || !ok || f.OK || f.Error != "HTTP 403" || f.SnapshotKey != "snapshots/a/1.txt" || f.FetchedAt.IsZero() {
		t.Errorf("after a failed read = %+v", f)
	}
	if err := s.SaveRead(ctx, 999, nil, "m", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("reading a missing entry: err = %v", err)
	}
}
