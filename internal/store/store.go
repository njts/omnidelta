// Package store keeps the board state in SQLite on the Sprite's disk.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/njts/omnidelta/internal/model"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

const (
	timeLayout = time.RFC3339Nano
	dateLayout = "2006-01-02"
)

// Store is the board state.
type Store struct{ db *sql.DB }

// Open opens the database at path, creating it if needed, and applies
// pending migrations.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// One connection serialises writes and keeps SQLite free of SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var current int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	for v := current + 1; v <= len(migrations); v++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("migration %d: %w", v, err)
		}
		if _, err := tx.ExecContext(ctx, migrations[v-1]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, v, now()); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", v, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", v, err)
		}
	}
	return nil
}

func now() string { return time.Now().UTC().Format(timeLayout) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(timeLayout, s)
	return t
}

type scanner interface{ Scan(dest ...any) error }

// ---- workspaces ----

const workspaceColumns = `w.id, w.owner, w.repo, w.created_at, w.map_state, w.map_error, w.commit_sha, w.mapped_at, w.confirmed_at,
w.report_only, w.watching, w.auto_update, w.fly_app, w.fly_config, w.fly_source`

// CreateWorkspace adds owner/repo, or returns the existing workspace for it.
// Names compare case-insensitively, as on GitHub.
func (s *Store) CreateWorkspace(ctx context.Context, owner, repo string) (model.Workspace, error) {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO workspaces (owner, repo, created_at) VALUES (?, ?, ?) ON CONFLICT (owner, repo) DO NOTHING`,
		owner, repo, now()); err != nil {
		return model.Workspace{}, fmt.Errorf("insert workspace: %w", err)
	}
	return scanWorkspace(s.db.QueryRowContext(ctx,
		`SELECT `+workspaceColumns+` FROM workspaces w WHERE w.owner = ? AND w.repo = ?`, owner, repo))
}

// Workspaces lists every workspace.
func (s *Store) Workspaces(ctx context.Context) ([]model.Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workspaceColumns+` FROM workspaces w ORDER BY w.id`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []model.Workspace
	for rows.Next() {
		ws, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// SetReportOnly records whether a workspace is watched in report-only
// mode, because the user does not own the repo.
func (s *Store) SetReportOnly(ctx context.Context, id int64, reportOnly bool) (model.Workspace, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE workspaces SET report_only = ? WHERE id = ?`, reportOnly, id)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("set report-only: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Workspace{}, ErrNotFound
	}
	return s.Workspace(ctx, id)
}

// Workspace returns one workspace.
func (s *Store) Workspace(ctx context.Context, id int64) (model.Workspace, error) {
	return scanWorkspace(s.db.QueryRowContext(ctx, `SELECT `+workspaceColumns+` FROM workspaces w WHERE w.id = ?`, id))
}

// WorkspacesInState lists the workspaces whose mapping is in state.
func (s *Store) WorkspacesInState(ctx context.Context, state model.MapState) ([]model.Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workspaceColumns+` FROM workspaces w WHERE w.map_state = ? ORDER BY w.id`, string(state))
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []model.Workspace
	for rows.Next() {
		ws, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// WorkspaceSummary is a workspace with counts of its open cards: all of
// them, the breaking ones, the dated ones and the security ones that matter.
type WorkspaceSummary struct {
	model.Workspace
	Open     int
	Breaking int
	Dated    int
	Security int
}

// WorkspaceSummaries lists every workspace, sorted by name.
func (s *Store) WorkspaceSummaries(ctx context.Context) ([]WorkspaceSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT `+workspaceColumns+`,
       COUNT(c.id),
       COUNT(c.id) FILTER (WHERE c.verdict = 'breaking'),
       COUNT(c.id) FILTER (WHERE c.verdict <> 'ignore' AND (c.verdict = 'act_by_date' OR c.deadline IS NOT NULL)),
       COUNT(c.id) FILTER (WHERE c.kind = 'security' AND c.verdict <> 'ignore')
FROM workspaces w
LEFT JOIN cards c ON c.workspace_id = w.id AND c.column_name NOT IN ('done', 'dismissed')
GROUP BY w.id
ORDER BY w.owner, w.repo`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []WorkspaceSummary
	for rows.Next() {
		var ws WorkspaceSummary
		w, err := scanWorkspace(rows, &ws.Open, &ws.Breaking, &ws.Dated, &ws.Security)
		if err != nil {
			return nil, err
		}
		ws.Workspace = w
		out = append(out, ws)
	}
	return out, rows.Err()
}

func scanWorkspace(row scanner, extra ...any) (model.Workspace, error) {
	var w model.Workspace
	var created, state string
	var mapped, confirmed sql.NullString
	dest := append([]any{&w.ID, &w.Owner, &w.Repo, &created, &state, &w.MapError, &w.CommitSHA, &mapped, &confirmed, &w.ReportOnly,
		&w.Watching, &w.AutoUpdate, &w.FlyApp, &w.FlyConfig, &w.FlySource}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Workspace{}, ErrNotFound
		}
		return model.Workspace{}, fmt.Errorf("scan workspace: %w", err)
	}
	w.CreatedAt = parseTime(created)
	w.MapState = model.MapState(state)
	w.MappedAt = parseNullTime(mapped)
	w.ConfirmedAt = parseNullTime(confirmed)
	return w, nil
}

func parseNullTime(s sql.NullString) *time.Time {
	if !s.Valid {
		return nil
	}
	t := parseTime(s.String)
	return &t
}

// ---- cards ----

const cardColumns = `c.id, c.workspace_id, c.title, c.summary, c.kind, c.verdict, c.confidence, c.deadline,
c.severity, c.column_name, c.evidence, c.source_url, c.created_at, c.updated_at,
COALESCE(j.probabilities, '{}'), COALESCE(j.decided_by, ''), c.dep_key, c.findings, c.target,
r.id, r.state, r.step, r.error, r.pr_url, r.pr_number, r.tests, r.started_at, r.finished_at, r.pr_state, r.tests_passed, r.merged_sha`

// cardJudgment joins each card to the judgment it was made from and to its
// latest run, if any.
const cardJudgment = ` LEFT JOIN judgments j ON j.workspace_id = c.workspace_id AND j.change_id = c.change_id
LEFT JOIN runs r ON r.id = (SELECT MAX(id) FROM runs WHERE card_id = c.id)`

// boardOrder puts breaking items first, then the nearest deadlines.
const boardOrder = `CASE c.verdict WHEN 'breaking' THEN 0 WHEN 'act_by_date' THEN 1 WHEN 'worth_implementing' THEN 2 ELSE 3 END,
c.deadline IS NULL, c.deadline, c.id`

func validateCard(c model.Card) error {
	switch {
	case c.WorkspaceID == 0:
		return errors.New("card: workspace is required")
	case strings.TrimSpace(c.Title) == "":
		return errors.New("card: title is required")
	case !c.Kind.Valid():
		return fmt.Errorf("card: unknown kind %q", c.Kind)
	case !c.Verdict.Valid():
		return fmt.Errorf("card: unknown verdict %q", c.Verdict)
	case c.Confidence < 0 || c.Confidence > 1:
		return fmt.Errorf("card: confidence %v is outside 0..1", c.Confidence)
	case c.Column != "" && !c.Column.Valid():
		return fmt.Errorf("card: unknown column %q", c.Column)
	case c.Severity != "" && c.Kind != model.KindSecurity:
		return errors.New("card: severity applies to security items only")
	case c.Severity != "" && !c.Severity.Valid():
		return fmt.Errorf("card: unknown severity %q", c.Severity)
	}
	return nil
}

// InsertCard stores a new card. An empty column means New.
func (s *Store) InsertCard(ctx context.Context, c model.Card) (model.Card, error) {
	if err := validateCard(c); err != nil {
		return model.Card{}, err
	}
	if c.Column == "" {
		c.Column = model.ColumnNew
	}
	evidence := c.Evidence
	if evidence == nil {
		evidence = []model.Evidence{}
	}
	ev, err := json.Marshal(evidence)
	if err != nil {
		return model.Card{}, fmt.Errorf("encode evidence: %w", err)
	}
	var deadline, severity any
	if c.Deadline != nil {
		deadline = c.Deadline.UTC().Format(dateLayout)
	}
	if c.Severity != "" {
		severity = string(c.Severity)
	}
	ts := now()
	res, err := s.db.ExecContext(ctx, `
INSERT INTO cards (workspace_id, title, summary, kind, verdict, confidence, deadline, severity,
                   column_name, evidence, source_url, dep_key, target, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.WorkspaceID, c.Title, c.Summary, string(c.Kind), string(c.Verdict), c.Confidence, deadline, severity,
		string(c.Column), string(ev), c.SourceURL, c.Dependency, c.Target, ts, ts)
	if err != nil {
		return model.Card{}, fmt.Errorf("insert card: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.Card{}, fmt.Errorf("insert card: %w", err)
	}
	return s.Card(ctx, id)
}

// Card returns one card.
func (s *Store) Card(ctx context.Context, id int64) (model.Card, error) {
	return scanCard(s.db.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM cards c`+cardJudgment+` WHERE c.id = ?`, id))
}

// Cards lists a workspace's cards in board order.
func (s *Store) Cards(ctx context.Context, workspaceID int64) ([]model.Card, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+cardColumns+` FROM cards c`+cardJudgment+` WHERE c.workspace_id = ? ORDER BY `+boardOrder, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list cards: %w", err)
	}
	defer rows.Close()
	var out []model.Card
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AttentionCard is a card on the all-repos view, with its repo name.
type AttentionCard struct {
	model.Card
	Workspace string
}

// AttentionCards lists open, non-ignored cards that are breaking, dated or
// security, across every workspace, nearest deadline first.
func (s *Store) AttentionCards(ctx context.Context) ([]AttentionCard, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT `+cardColumns+`, w.owner || '/' || w.repo
FROM cards c JOIN workspaces w ON w.id = c.workspace_id`+cardJudgment+`
WHERE c.column_name NOT IN ('done', 'dismissed')
  AND c.verdict <> 'ignore'
  AND (c.verdict IN ('breaking', 'act_by_date') OR c.deadline IS NOT NULL OR c.kind = 'security')
ORDER BY c.deadline IS NULL, c.deadline, `+boardOrder)
	if err != nil {
		return nil, fmt.Errorf("list attention cards: %w", err)
	}
	defer rows.Close()
	var out []AttentionCard
	for rows.Next() {
		var ac AttentionCard
		c, err := scanCard(rows, &ac.Workspace)
		if err != nil {
			return nil, err
		}
		ac.Card = c
		out = append(out, ac)
	}
	return out, rows.Err()
}

// Move is one recorded column change of a card.
type Move struct {
	CardID int64
	From   model.Column
	To     model.Column
	At     time.Time
}

// MoveCardIf moves a card only while it is in column from, so a move
// Omnidelta makes on its own never undoes one a person made meanwhile. It
// reports whether the card moved.
func (s *Store) MoveCardIf(ctx context.Context, id int64, from, to model.Column) (model.Card, bool, error) {
	if !to.Valid() {
		return model.Card{}, false, fmt.Errorf("unknown column %q", to)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Card{}, false, fmt.Errorf("move card: %w", err)
	}
	defer tx.Rollback()
	ts := now()
	res, err := tx.ExecContext(ctx, `UPDATE cards SET column_name = ?, updated_at = ? WHERE id = ? AND column_name = ?`, string(to), ts, id, string(from))
	if err != nil {
		return model.Card{}, false, fmt.Errorf("move card: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Card{}, false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO card_moves (card_id, from_column, to_column, at) VALUES (?, ?, ?, ?)`, id, string(from), string(to), ts); err != nil {
		return model.Card{}, false, fmt.Errorf("record move: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return model.Card{}, false, fmt.Errorf("move card: %w", err)
	}
	c, err := s.Card(ctx, id)
	return c, err == nil, err
}

// MoveCard puts a card in another column and records the move. Moving a
// card to its current column changes nothing.
func (s *Store) MoveCard(ctx context.Context, id int64, to model.Column) (model.Card, error) {
	if !to.Valid() {
		return model.Card{}, fmt.Errorf("unknown column %q", to)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Card{}, fmt.Errorf("move card: %w", err)
	}
	var from string
	if err := tx.QueryRowContext(ctx, `SELECT column_name FROM cards WHERE id = ?`, id).Scan(&from); err != nil {
		tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return model.Card{}, ErrNotFound
		}
		return model.Card{}, fmt.Errorf("move card: %w", err)
	}
	if model.Column(from) != to {
		ts := now()
		if _, err := tx.ExecContext(ctx, `UPDATE cards SET column_name = ?, updated_at = ? WHERE id = ?`, string(to), ts, id); err != nil {
			tx.Rollback()
			return model.Card{}, fmt.Errorf("move card: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO card_moves (card_id, from_column, to_column, at) VALUES (?, ?, ?, ?)`, id, from, string(to), ts); err != nil {
			tx.Rollback()
			return model.Card{}, fmt.Errorf("record move: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return model.Card{}, fmt.Errorf("move card: %w", err)
	}
	return s.Card(ctx, id)
}

// Moves lists a card's recorded moves, oldest first.
func (s *Store) Moves(ctx context.Context, cardID int64) ([]Move, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT card_id, from_column, to_column, at FROM card_moves WHERE card_id = ? ORDER BY id`, cardID)
	if err != nil {
		return nil, fmt.Errorf("list moves: %w", err)
	}
	defer rows.Close()
	var out []Move
	for rows.Next() {
		var m Move
		var from, to, at string
		if err := rows.Scan(&m.CardID, &from, &to, &at); err != nil {
			return nil, fmt.Errorf("scan move: %w", err)
		}
		m.From, m.To, m.At = model.Column(from), model.Column(to), parseTime(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanCard(row scanner, extra ...any) (model.Card, error) {
	var c model.Card
	var kind, verdict, column, evidence, created, updated, probs, findings string
	var deadline, severity sql.NullString
	var runID, prNumber sql.NullInt64
	var runState, runStep, runErr, prURL, tests, runStarted, runFinished, prState, mergedSHA sql.NullString
	var testsPassed sql.NullBool
	dest := append([]any{&c.ID, &c.WorkspaceID, &c.Title, &c.Summary, &kind, &verdict, &c.Confidence, &deadline,
		&severity, &column, &evidence, &c.SourceURL, &created, &updated, &probs, &c.DecidedBy, &c.Dependency, &findings, &c.Target,
		&runID, &runState, &runStep, &runErr, &prURL, &prNumber, &tests, &runStarted, &runFinished, &prState, &testsPassed, &mergedSHA}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Card{}, ErrNotFound
		}
		return model.Card{}, fmt.Errorf("scan card: %w", err)
	}
	c.Kind, c.Verdict, c.Column = model.Kind(kind), model.Verdict(verdict), model.Column(column)
	c.Severity = model.Severity(severity.String)
	if deadline.Valid {
		if t, err := time.Parse(dateLayout, deadline.String); err == nil {
			c.Deadline = &t
		}
	}
	if err := json.Unmarshal([]byte(evidence), &c.Evidence); err != nil {
		return model.Card{}, fmt.Errorf("decode evidence of card %d: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(findings), &c.Findings); err != nil || len(c.Findings) == 0 {
		c.Findings = nil
	}
	if err := json.Unmarshal([]byte(probs), &c.Probabilities); err != nil || len(c.Probabilities) == 0 {
		c.Probabilities = nil
	}
	if runID.Valid {
		c.Work = &model.Work{ID: runID.Int64, State: runState.String, Step: runStep.String, Error: runErr.String,
			PRURL: prURL.String, PRNumber: int(prNumber.Int64), PRState: prState.String, Tests: tests.String,
			StartedAt: parseTime(runStarted.String), FinishedAt: parseNullTime(runFinished), MergedSHA: mergedSHA.String}
		if testsPassed.Valid {
			ok := testsPassed.Bool
			c.Work.TestsPassed = &ok
		}
	}
	c.CreatedAt, c.UpdatedAt = parseTime(created), parseTime(updated)
	return c, nil
}
