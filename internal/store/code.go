package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// CodeIndex is what the index searched by meaning holds of one app's code.
type CodeIndex struct {
	WorkspaceID int64
	Namespace   string // where in the index the app's pieces are
	SHA         string // the commit they come from; empty until the first one is in
	Pieces      int    // pieces in the index
	LeftOut     int    // pieces over the limit for one app
	Error       string // why the last attempt stopped, until one succeeds
	IndexedAt   *time.Time
}

// CodeIndex returns the app's index record, and whether it has one.
func (s *Store) CodeIndex(ctx context.Context, workspaceID int64) (CodeIndex, bool, error) {
	all, err := s.codeIndexes(ctx, `WHERE workspace_id = ?`, workspaceID)
	if err != nil || len(all) == 0 {
		return CodeIndex{}, false, err
	}
	return all[0], true, nil
}

// CodeIndexes lists every app's index record.
func (s *Store) CodeIndexes(ctx context.Context) ([]CodeIndex, error) {
	return s.codeIndexes(ctx, `ORDER BY workspace_id`)
}

func (s *Store) codeIndexes(ctx context.Context, where string, args ...any) ([]CodeIndex, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id, namespace, sha, pieces, left_out, error, indexed_at FROM code_index `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("code index: %w", err)
	}
	defer rows.Close()
	var out []CodeIndex
	for rows.Next() {
		var ci CodeIndex
		var at sql.NullString
		if err := rows.Scan(&ci.WorkspaceID, &ci.Namespace, &ci.SHA, &ci.Pieces, &ci.LeftOut, &ci.Error, &at); err != nil {
			return nil, err
		}
		if at.Valid {
			if t, err := time.Parse(time.RFC3339Nano, at.String); err == nil {
				ci.IndexedAt = &t
			}
		}
		out = append(out, ci)
	}
	return out, rows.Err()
}

// SetCodeIndex records what the index holds of an app's code. A record
// with an error keeps the commit and time of the last success.
func (s *Store) SetCodeIndex(ctx context.Context, ci CodeIndex) error {
	var at any
	if ci.Error == "" {
		at = now()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO code_index (workspace_id, namespace, sha, pieces, left_out, error, indexed_at) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (workspace_id) DO UPDATE SET
	namespace = excluded.namespace, error = excluded.error,
	sha = CASE WHEN excluded.error = '' THEN excluded.sha ELSE code_index.sha END,
	pieces = excluded.pieces,
	left_out = CASE WHEN excluded.error = '' THEN excluded.left_out ELSE code_index.left_out END,
	indexed_at = COALESCE(excluded.indexed_at, code_index.indexed_at)`,
		ci.WorkspaceID, ci.Namespace, ci.SHA, ci.Pieces, ci.LeftOut, ci.Error, at)
	if err != nil {
		return fmt.Errorf("set code index: %w", err)
	}
	return nil
}

// CodePieces returns the ids of the app's pieces in the index.
func (s *Store) CodePieces(ctx context.Context, workspaceID int64) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM code_pieces WHERE workspace_id = ?`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("code pieces: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// AddCodePieces records pieces written to the index.
func (s *Store) AddCodePieces(ctx context.Context, workspaceID int64, ids []string) error {
	return s.codePieces(ctx, `INSERT INTO code_pieces (workspace_id, id) VALUES (?, ?) ON CONFLICT DO NOTHING`, workspaceID, ids)
}

// RemoveCodePieces records pieces deleted from the index.
func (s *Store) RemoveCodePieces(ctx context.Context, workspaceID int64, ids []string) error {
	return s.codePieces(ctx, `DELETE FROM code_pieces WHERE workspace_id = ? AND id = ?`, workspaceID, ids)
}

func (s *Store) codePieces(ctx context.Context, query string, workspaceID int64, ids []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, workspaceID, id); err != nil {
			return fmt.Errorf("code pieces: %w", err)
		}
	}
	return tx.Commit()
}

// ClearCodePieces forgets every piece of the app, for when the index is
// emptied of them.
func (s *Store) ClearCodePieces(ctx context.Context, workspaceID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM code_pieces WHERE workspace_id = ?`, workspaceID)
	return err
}

// MeaningBacklog lists changes from the given sources, of the given kinds,
// that the workspace judged not to touch its code before any search by
// meaning ran for them: no line named them. Newest first, at most limit.
func (s *Store) MeaningBacklog(ctx context.Context, workspaceID int64, urls []string, kinds []model.Kind, limit int) ([]Change, error) {
	if len(urls) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	args := []any{workspaceID}
	for _, u := range urls {
		args = append(args, u)
	}
	for _, k := range kinds {
		args = append(args, string(k))
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
SELECT `+changeColumns+`
FROM changes c JOIN entries e ON e.id = c.entry_id
JOIN judgments j ON j.change_id = c.id AND j.workspace_id = ?
WHERE j.matched = 0 AND j.meaning_at IS NULL AND j.found_by = '' AND c.advisory IS NULL
  AND e.source_url IN (`+placeholders(len(urls))+`) AND c.kind IN (`+placeholders(len(kinds))+`)
ORDER BY e.published_at DESC, c.id
LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("meaning backlog: %w", err)
	}
	return scanChanges(rows)
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
