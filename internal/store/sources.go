package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// Discovery is what is known about one dependency's sources.
type Discovery struct {
	Coverage  model.Coverage
	Note      string
	CheckedAt time.Time
	Sources   []model.Source // every judged source, rejected ones included
}

// OwnerDecided marks a source whose status the owner set. Discovery keeps
// such a source as the owner left it, whatever it finds again.
const OwnerDecided = "owner"

// SaveDiscovery replaces what was found for the dependency key, but for the
// sources the owner decided on. Its coverage follows the sources kept.
func (s *Store) SaveDiscovery(ctx context.Context, key string, d Discovery) error {
	switch d.Coverage {
	case model.CoverageWatched, model.CoverageUnsure, model.CoverageNotFound:
	default:
		return fmt.Errorf("discovery of %s: unknown coverage %q", key, d.Coverage)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save discovery: %w", err)
	}
	defer tx.Rollback()
	ts := now()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sources WHERE dep_key = ? AND decided_by <> ?`, key, OwnerDecided); err != nil {
		return fmt.Errorf("save discovery: %w", err)
	}
	for _, src := range d.Sources {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO sources (dep_key, url, kind, title, found_by, status, probability, decided_by, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (dep_key, url) DO NOTHING`,
			key, src.URL, src.Kind, src.Title, src.FoundBy, string(src.Status), src.Probability, src.DecidedBy, ts, ts); err != nil {
			return fmt.Errorf("save source %s: %w", src.URL, err)
		}
	}
	coverage, err := coverageOf(ctx, tx, key, d.Coverage)
	if err != nil {
		return err
	}
	note := d.Note
	if coverage != d.Coverage {
		note = "" // the owner's decision, not what was found, sets it
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO discoveries (dep_key, coverage, note, checked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (dep_key) DO UPDATE SET coverage = excluded.coverage, note = excluded.note, checked_at = excluded.checked_at`,
		key, string(coverage), note, ts); err != nil {
		return fmt.Errorf("save discovery: %w", err)
	}
	return tx.Commit()
}

// coverageOf is what the dependency's sources add up to: watched with one
// official, unsure with one unsure, and otherwise none, as found.
func coverageOf(ctx context.Context, tx *sql.Tx, key string, none model.Coverage) (model.Coverage, error) {
	var official, unsure int
	err := tx.QueryRowContext(ctx, `
SELECT COALESCE(SUM(status = 'official'), 0), COALESCE(SUM(status = 'unsure'), 0) FROM sources WHERE dep_key = ?`, key).Scan(&official, &unsure)
	switch {
	case err != nil:
		return "", fmt.Errorf("count sources of %s: %w", key, err)
	case official > 0:
		return model.CoverageWatched, nil
	case unsure > 0:
		return model.CoverageUnsure, nil
	case none == model.CoverageWatched || none == model.CoverageUnsure:
		return model.CoverageNotFound, nil
	}
	return none, nil
}

// SetSourceStatus records the owner's word on one of a dependency's
// sources: official, so it is watched, or rejected. It returns ErrNotFound
// when the dependency has no such source.
func (s *Store) SetSourceStatus(ctx context.Context, key, url string, status model.SourceStatus) error {
	if status != model.SourceStatusOfficial && status != model.SourceStatusRejected {
		return fmt.Errorf("a source's status can be set to official or rejected, not %q", status)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set source status: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE sources SET status = ?, decided_by = ?, updated_at = ? WHERE dep_key = ? AND url = ?`,
		string(status), OwnerDecided, now(), key, url)
	if err != nil {
		return fmt.Errorf("set source status: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	coverage, err := coverageOf(ctx, tx, key, model.CoverageNotFound)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE discoveries SET coverage = ?, note = CASE WHEN coverage = ? THEN note ELSE '' END WHERE dep_key = ?`,
		string(coverage), string(coverage), key); err != nil {
		return fmt.Errorf("set source status: %w", err)
	}
	return tx.Commit()
}

// Discoveries returns what is known for each of keys. Keys never looked
// for are missing from the map.
func (s *Store) Discoveries(ctx context.Context, keys []string) (map[string]Discovery, error) {
	out := map[string]Discovery{}
	for start := 0; start < len(keys); start += 400 {
		chunk := keys[start:min(start+400, len(keys))]
		args := make([]any, len(chunk))
		for i, k := range chunk {
			args[i] = k
		}
		in := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		if err := s.readDiscoveries(ctx, in, args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) readDiscoveries(ctx context.Context, in string, args []any, out map[string]Discovery) error {
	rows, err := s.db.QueryContext(ctx, `SELECT dep_key, coverage, note, checked_at FROM discoveries WHERE dep_key IN (`+in+`)`, args...)
	if err != nil {
		return fmt.Errorf("read discoveries: %w", err)
	}
	for rows.Next() {
		var key, coverage, note, checked string
		if err := rows.Scan(&key, &coverage, &note, &checked); err != nil {
			rows.Close()
			return fmt.Errorf("read discoveries: %w", err)
		}
		out[key] = Discovery{Coverage: model.Coverage(coverage), Note: note, CheckedAt: parseTime(checked)}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read discoveries: %w", err)
	}

	rows, err = s.db.QueryContext(ctx, `
SELECT dep_key, url, kind, title, found_by, status, probability, decided_by
FROM sources WHERE dep_key IN (`+in+`)
ORDER BY dep_key, CASE status WHEN 'official' THEN 0 WHEN 'unsure' THEN 1 ELSE 2 END, probability DESC, id`, args...)
	if err != nil {
		return fmt.Errorf("read sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, status string
		var src model.Source
		var p sql.NullFloat64
		if err := rows.Scan(&key, &src.URL, &src.Kind, &src.Title, &src.FoundBy, &status, &p, &src.DecidedBy); err != nil {
			return fmt.Errorf("read sources: %w", err)
		}
		src.Status, src.Probability = model.SourceStatus(status), p.Float64
		d, ok := out[key]
		if !ok {
			continue // sources without a discovery are leftovers, never shown
		}
		d.Sources = append(d.Sources, src)
		out[key] = d
	}
	return rows.Err()
}

// ForgetDiscoveries drops what was found for keys, so their sources are
// looked for again.
func (s *Store) ForgetDiscoveries(ctx context.Context, keys []string) error {
	for start := 0; start < len(keys); start += 400 {
		chunk := keys[start:min(start+400, len(keys))]
		args := make([]any, len(chunk))
		for i, k := range chunk {
			args[i] = k
		}
		in := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		if _, err := s.db.ExecContext(ctx, `DELETE FROM discoveries WHERE dep_key IN (`+in+`)`, args...); err != nil {
			return fmt.Errorf("forget discoveries: %w", err)
		}
		// The owner's word on a source outlasts what is forgotten.
		if _, err := s.db.ExecContext(ctx, `DELETE FROM sources WHERE dep_key IN (`+in+`) AND decided_by <> ?`, append(args, OwnerDecided)...); err != nil {
			return fmt.Errorf("forget discoveries: %w", err)
		}
	}
	return nil
}
