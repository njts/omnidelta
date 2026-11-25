package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/njts/omnidelta/internal/model"
)

const itemColumns = `i.id, i.workspace_id, i.kind, i.ecosystem, i.name, i.label, i.version, i.constraint_text,
i.direct, i.dev, i.state, i.added, i.evidence`

// stackOrder lists items as the confirm screen groups them: by kind, then
// direct before indirect, then by name.
const stackOrder = `CASE i.kind WHEN 'runtime' THEN 0 WHEN 'service' THEN 1 WHEN 'platform' THEN 2
WHEN 'library' THEN 3 WHEN 'image' THEN 4 ELSE 5 END, i.direct DESC, i.dev, lower(i.label), i.ecosystem, i.version, i.id`

// SetMapState records how far mapping a workspace has got. msg says why a
// mapping failed and is cleared otherwise.
func (s *Store) SetMapState(ctx context.Context, id int64, state model.MapState, msg string) (model.Workspace, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE workspaces SET map_state = ?, map_error = ? WHERE id = ?`, string(state), msg, id)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("set map state: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Workspace{}, ErrNotFound
	}
	return s.Workspace(ctx, id)
}

// SaveMappedStack replaces what the mapper found for a workspace with items
// mapped from commit sha. Decisions survive a new mapping: an item you
// confirmed or removed keeps its state when it is found again. Items you
// added by hand are kept, and gain the mapper's evidence when it finds them.
func (s *Store) SaveMappedStack(ctx context.Context, id int64, sha string, items []model.StackItem) (model.Workspace, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	defer tx.Rollback()

	states := map[string]model.ItemState{}
	rows, err := tx.QueryContext(ctx, `SELECT kind, ecosystem, name, version, state FROM stack_items WHERE workspace_id = ? AND added = 0`, id)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	for rows.Next() {
		var it model.StackItem
		var state string
		if err := rows.Scan(&it.Kind, &it.Ecosystem, &it.Name, &it.Version, &state); err != nil {
			rows.Close()
			return model.Workspace{}, fmt.Errorf("save stack: %w", err)
		}
		states[it.Key()] = model.ItemState(state)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM stack_items WHERE workspace_id = ? AND added = 0`, id); err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	insert, err := tx.PrepareContext(ctx, `
INSERT INTO stack_items (workspace_id, kind, ecosystem, name, label, version, constraint_text, direct, dev, state,
                         added, evidence, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)
ON CONFLICT (workspace_id, kind, ecosystem, name, version) DO UPDATE SET
	evidence = excluded.evidence, constraint_text = excluded.constraint_text,
	direct = excluded.direct, dev = excluded.dev, updated_at = excluded.updated_at`)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	defer insert.Close()
	ts := now()
	for _, it := range items {
		if err := validateItem(it); err != nil {
			return model.Workspace{}, err
		}
		state, ok := states[it.Key()]
		if !ok {
			state = model.ItemStateProposed
		}
		ev, err := encodeEvidence(it.Evidence)
		if err != nil {
			return model.Workspace{}, err
		}
		if _, err := insert.ExecContext(ctx, id, string(it.Kind), it.Ecosystem, it.Name, labelOf(it), it.Version, it.Constraint,
			it.Direct, it.Dev, string(state), ev, ts, ts); err != nil {
			return model.Workspace{}, fmt.Errorf("save item %s %s: %w", it.Ecosystem, it.Name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET map_state = 'mapped', map_error = '', commit_sha = ?, mapped_at = ? WHERE id = ?`,
		sha, ts, id); err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return model.Workspace{}, fmt.Errorf("save stack: %w", err)
	}
	return s.Workspace(ctx, id)
}

// StackItems lists a workspace's items in the order the confirm screen shows them.
func (s *Store) StackItems(ctx context.Context, workspaceID int64) ([]model.StackItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemColumns+` FROM stack_items i WHERE i.workspace_id = ? ORDER BY `+stackOrder, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list stack: %w", err)
	}
	defer rows.Close()
	out := []model.StackItem{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// StackItem returns one item.
func (s *Store) StackItem(ctx context.Context, id int64) (model.StackItem, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM stack_items i WHERE i.id = ?`, id))
}

// AddStackItem adds an item by hand. It is confirmed at once. Adding an item
// that is already listed confirms that item instead.
func (s *Store) AddStackItem(ctx context.Context, it model.StackItem) (model.StackItem, error) {
	if it.Ecosystem == "" {
		it.Ecosystem = it.Kind.DefaultEcosystem()
	}
	if err := validateItem(it); err != nil {
		return model.StackItem{}, err
	}
	ev, err := encodeEvidence(it.Evidence)
	if err != nil {
		return model.StackItem{}, err
	}
	ts := now()
	var id int64
	err = s.db.QueryRowContext(ctx, `
INSERT INTO stack_items (workspace_id, kind, ecosystem, name, label, version, constraint_text, direct, dev, state,
                         added, evidence, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, '', 1, 0, 'confirmed', 1, ?, ?, ?)
ON CONFLICT (workspace_id, kind, ecosystem, name, version) DO UPDATE SET state = 'confirmed', updated_at = excluded.updated_at
RETURNING id`,
		it.WorkspaceID, string(it.Kind), it.Ecosystem, it.Name, labelOf(it), it.Version, ev, ts, ts).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return model.StackItem{}, ErrNotFound
		}
		return model.StackItem{}, fmt.Errorf("add item: %w", err)
	}
	return s.StackItem(ctx, id)
}

// SetStackItemState confirms, removes or restores one item.
func (s *Store) SetStackItemState(ctx context.Context, id int64, state model.ItemState) (model.StackItem, error) {
	if !state.Valid() {
		return model.StackItem{}, fmt.Errorf("unknown item state %q", state)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE stack_items SET state = ?, updated_at = ? WHERE id = ?`, string(state), now(), id)
	if err != nil {
		return model.StackItem{}, fmt.Errorf("set item state: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.StackItem{}, ErrNotFound
	}
	return s.StackItem(ctx, id)
}

// ConfirmStack confirms every proposed item of a workspace and records when.
func (s *Store) ConfirmStack(ctx context.Context, workspaceID int64) (model.Workspace, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("confirm stack: %w", err)
	}
	defer tx.Rollback()
	ts := now()
	res, err := tx.ExecContext(ctx, `UPDATE workspaces SET confirmed_at = ? WHERE id = ?`, ts, workspaceID)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("confirm stack: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Workspace{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE stack_items SET state = 'confirmed', updated_at = ? WHERE workspace_id = ? AND state = 'proposed'`,
		ts, workspaceID); err != nil {
		return model.Workspace{}, fmt.Errorf("confirm stack: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return model.Workspace{}, fmt.Errorf("confirm stack: %w", err)
	}
	return s.Workspace(ctx, workspaceID)
}

func validateItem(it model.StackItem) error {
	switch {
	case !it.Kind.Valid():
		return fmt.Errorf("item: unknown kind %q", it.Kind)
	case strings.TrimSpace(it.Name) == "":
		return errors.New("item: name is required")
	case strings.TrimSpace(it.Ecosystem) == "":
		return errors.New("item: ecosystem is required")
	case len(it.Name) > 200 || len(it.Version) > 200 || len(it.Ecosystem) > 40:
		return errors.New("item: name, version or ecosystem is too long")
	}
	return nil
}

func labelOf(it model.StackItem) string {
	if it.Label != "" {
		return it.Label
	}
	return it.Name
}

func encodeEvidence(ev []model.Evidence) (string, error) {
	if ev == nil {
		ev = []model.Evidence{}
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return "", fmt.Errorf("encode evidence: %w", err)
	}
	return string(b), nil
}

func scanItem(row scanner) (model.StackItem, error) {
	var it model.StackItem
	var kind, state, evidence string
	if err := row.Scan(&it.ID, &it.WorkspaceID, &kind, &it.Ecosystem, &it.Name, &it.Label, &it.Version, &it.Constraint,
		&it.Direct, &it.Dev, &state, &it.Added, &evidence); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.StackItem{}, ErrNotFound
		}
		return model.StackItem{}, fmt.Errorf("scan item: %w", err)
	}
	it.Kind, it.State = model.ItemKind(kind), model.ItemState(state)
	if err := json.Unmarshal([]byte(evidence), &it.Evidence); err != nil {
		return model.StackItem{}, fmt.Errorf("decode evidence of item %d: %w", it.ID, err)
	}
	return it, nil
}
