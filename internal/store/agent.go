package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// AgentFacts is what the agent watches, and the work it did since a time.
type AgentFacts struct {
	Apps         int // watched
	Dependencies int // confirmed, across watched apps
	Sources      int // official or unsure sources those dependencies are watched through
	LastFetch    time.Time

	Checked   int // sources fetched since
	Read      int // entries read: releases, changelog sections, pages
	Changes   int // changes found in them
	Compared  int // changes checked against an app's code
	ByName    int // found in the code by a name or version they give
	Searched  int // searched for in the code by meaning, no line naming them
	ByMeaning int // found so, Jev judging that the code uses what changed
	Judged    int // judged by Jev, or the model standing in for it
	Updates   int // judged to touch the code, as updates
	Drafted   int // fixes drafted
	Merged    int
	Deployed  int

	// The code kept for searching by meaning, now.
	Pieces      int // pieces in the index, across watched apps
	IndexedApps int // watched apps with code in it
}

// watchedDeps are the dependency keys of the confirmed items of watched apps.
const watchedDeps = `SELECT DISTINCT i.ecosystem || ':' || i.name FROM stack_items i JOIN workspaces w ON w.id = i.workspace_id
WHERE w.watching = 1 AND i.state = 'confirmed'`

// Agent counts what the agent watches and what it did since since.
func (s *Store) Agent(ctx context.Context, since time.Time) (AgentFacts, error) {
	return s.agentFacts(ctx, since, nil)
}

// AgentFor counts the same for the given apps alone: nothing in it comes
// from any other app. Reading counts what was read for their dependencies.
func (s *Store) AgentFor(ctx context.Context, since time.Time, ids []int64) (AgentFacts, error) {
	if len(ids) == 0 {
		return AgentFacts{}, nil
	}
	return s.agentFacts(ctx, since, ids)
}

// agentFacts counts for the apps ids names, or for every watched app when ids is nil.
func (s *Store) agentFacts(ctx context.Context, since time.Time, ids []int64) (AgentFacts, error) {
	at := since.UTC().Format(timeLayout)
	// only limits a column to the apps: " AND col IN (?, …)" and its arguments, or nothing.
	only := func(col string) (string, []any) {
		if ids == nil {
			return "", nil
		}
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		return " AND " + col + " IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ") + ")", args
	}
	with := func(first []any, more []any) []any { return append(append([]any{}, first...), more...) }
	wsIn, wsArgs := only("w.id")
	deps := watchedDeps + wsIn
	// The sources read for the apps' dependencies: every source when no apps are named.
	fromSources := func(col string) (string, []any) {
		if ids == nil {
			return "", nil
		}
		return " AND " + col + " IN (SELECT url FROM sources WHERE dep_key IN (" + deps + "))", wsArgs
	}
	fetchIn, fetchArgs := fromSources("url")
	readIn, readArgs := fromSources("source_url")
	changeIn, changeArgs := fromSources("e.source_url")
	judgedIn, judgedArgs := only("workspace_id")
	cardIn, cardArgs := only("workspace_id")
	runIn, runArgs := only("c.workspace_id")
	changes := `SELECT count(*) FROM changes WHERE created_at >= ?`
	if ids != nil {
		changes = `SELECT count(*) FROM changes c JOIN entries e ON e.id = c.entry_id WHERE c.created_at >= ?` + changeIn
	}
	runs := func(col string) string {
		if ids == nil {
			return `SELECT count(*) FROM runs WHERE ` + col + ` >= ?`
		}
		return `SELECT count(*) FROM runs r JOIN cards c ON c.id = r.card_id WHERE r.` + col + ` >= ?` + runIn
	}

	var f AgentFacts
	var last *string
	counts := []struct {
		dst   any
		query string
		args  []any
	}{
		{&f.Apps, `SELECT count(*) FROM workspaces w WHERE w.watching = 1` + wsIn, wsArgs},
		{&f.Dependencies, `SELECT count(*) FROM (` + deps + `)`, wsArgs},
		{&f.Sources, `SELECT count(DISTINCT url) FROM sources WHERE status <> 'rejected' AND dep_key IN (` + deps + `)`, wsArgs},
		{&last, `SELECT max(fetched_at) FROM source_fetches WHERE 1 = 1` + fetchIn, fetchArgs},
		{&f.Checked, `SELECT count(*) FROM source_fetches WHERE fetched_at >= ?` + fetchIn, with([]any{at}, fetchArgs)},
		{&f.Read, `SELECT count(*) FROM entries WHERE status = 'read' AND read_at >= ?` + readIn, with([]any{at}, readArgs)},
		{&f.Changes, changes, with([]any{at}, changeArgs)},
		{&f.Compared, `SELECT count(*) FROM judgments WHERE judged_at >= ?` + judgedIn, with([]any{at}, judgedArgs)},
		{&f.ByName, `SELECT count(*) FROM judgments WHERE matched = 1 AND found_by <> 'meaning' AND judged_at >= ?` + judgedIn, with([]any{at}, judgedArgs)},
		{&f.Searched, `SELECT count(*) FROM judgments WHERE meaning_at >= ?` + judgedIn, with([]any{at}, judgedArgs)},
		{&f.ByMeaning, `SELECT count(*) FROM judgments WHERE found_by = 'meaning' AND judged_at >= ?` + judgedIn, with([]any{at}, judgedArgs)},
		{&f.Judged, `SELECT count(*) FROM judgments WHERE decided_by <> '' AND (judged_at >= ? OR meaning_at >= ?)` + judgedIn, with([]any{at, at}, judgedArgs)},
		{&f.Pieces, `SELECT COALESCE(sum(c.pieces), 0) FROM code_index c JOIN workspaces w ON w.id = c.workspace_id WHERE w.watching = 1` + wsIn, wsArgs},
		{&f.IndexedApps, `SELECT count(*) FROM code_index c JOIN workspaces w ON w.id = c.workspace_id WHERE w.watching = 1 AND c.pieces > 0` + wsIn, wsArgs},
		{&f.Updates, `SELECT count(*) FROM cards WHERE created_at >= ? AND verdict <> 'ignore'` + cardIn, with([]any{at}, cardArgs)},
		{&f.Drafted, runs("started_at"), with([]any{at}, runArgs)},
		{&f.Merged, runs("merged_at"), with([]any{at}, runArgs)},
		{&f.Deployed, `SELECT count(*) FROM deploys WHERE state = 'done' AND finished_at >= ?` + cardIn, with([]any{at}, cardArgs)},
	}
	for _, c := range counts {
		if err := s.db.QueryRowContext(ctx, c.query, c.args...).Scan(c.dst); err != nil {
			return AgentFacts{}, fmt.Errorf("agent facts: %w", err)
		}
	}
	if last != nil {
		f.LastFetch = parseTime(*last)
	}
	return f, nil
}

// agentKey is where the agent's settings are kept, as JSON.
const agentKey = "agent"

// AgentSettings reads the agent's settings: the stored ones laid over the
// defaults, so an option added later starts at its default.
func (s *Store) AgentSettings(ctx context.Context) (model.AgentSettings, error) {
	out := model.DefaultAgentSettings()
	v, err := s.Setting(ctx, agentKey)
	if err != nil {
		return out, err
	}
	if v == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return model.DefaultAgentSettings(), fmt.Errorf("agent settings: %w", err)
	}
	return out, nil
}

// SetAgentSettings keeps the agent's settings, once they are valid.
func (s *Store) SetAgentSettings(ctx context.Context, a model.AgentSettings) error {
	if err := a.Valid(); err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, agentKey, string(b))
}
