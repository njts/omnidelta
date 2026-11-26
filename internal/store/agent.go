package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// AgentFacts is what the agent watches, and the work it did since a time.
type AgentFacts struct {
	Apps         int // watched
	Dependencies int // confirmed, across watched apps
	Sources      int // official or unsure sources those dependencies are watched through
	LastFetch    time.Time

	Checked  int // sources fetched since
	Read     int // entries read: releases, changelog sections, pages
	Changes  int // changes found in them
	Judged   int // changes judged against an app's code
	Updates  int // judged to touch the code, as updates
	Drafted  int // fixes drafted
	Merged   int
	Deployed int
}

// watchedDeps are the dependency keys of the confirmed items of watched apps.
const watchedDeps = `SELECT DISTINCT i.ecosystem || ':' || i.name FROM stack_items i JOIN workspaces w ON w.id = i.workspace_id
WHERE w.watching = 1 AND i.state = 'confirmed'`

// Agent counts what the agent watches and what it did since since.
func (s *Store) Agent(ctx context.Context, since time.Time) (AgentFacts, error) {
	at := since.UTC().Format(timeLayout)
	var f AgentFacts
	var last *string
	counts := []struct {
		dst   any
		query string
		args  []any
	}{
		{&f.Apps, `SELECT count(*) FROM workspaces WHERE watching = 1`, nil},
		{&f.Dependencies, `SELECT count(*) FROM (` + watchedDeps + `)`, nil},
		{&f.Sources, `SELECT count(DISTINCT url) FROM sources WHERE status <> 'rejected' AND dep_key IN (` + watchedDeps + `)`, nil},
		{&last, `SELECT max(fetched_at) FROM source_fetches`, nil},
		{&f.Checked, `SELECT count(*) FROM source_fetches WHERE fetched_at >= ?`, []any{at}},
		{&f.Read, `SELECT count(*) FROM entries WHERE status = 'read' AND read_at >= ?`, []any{at}},
		{&f.Changes, `SELECT count(*) FROM changes WHERE created_at >= ?`, []any{at}},
		{&f.Judged, `SELECT count(*) FROM judgments WHERE judged_at >= ?`, []any{at}},
		{&f.Updates, `SELECT count(*) FROM cards WHERE created_at >= ? AND verdict <> 'ignore'`, []any{at}},
		{&f.Drafted, `SELECT count(*) FROM runs WHERE started_at >= ?`, []any{at}},
		{&f.Merged, `SELECT count(*) FROM runs WHERE merged_at >= ?`, []any{at}},
		{&f.Deployed, `SELECT count(*) FROM deploys WHERE state = 'done' AND finished_at >= ?`, []any{at}},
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
