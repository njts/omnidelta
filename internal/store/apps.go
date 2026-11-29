package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// SetWatching turns looking after a workspace's app on or off. Turning it
// off turns auto-update off too.
func (s *Store) SetWatching(ctx context.Context, id int64, on bool) (model.Workspace, error) {
	q := `UPDATE workspaces SET watching = ? WHERE id = ?`
	if !on {
		q = `UPDATE workspaces SET watching = ?, auto_update = 0 WHERE id = ?`
	}
	return s.updateWorkspace(ctx, id, q, on, id)
}

// SetAutoUpdate turns applying updates on its own on or off. Turning it on
// turns watching on too.
func (s *Store) SetAutoUpdate(ctx context.Context, id int64, on bool) (model.Workspace, error) {
	q := `UPDATE workspaces SET auto_update = ? WHERE id = ?`
	if on {
		q = `UPDATE workspaces SET auto_update = ?, watching = 1 WHERE id = ?`
	}
	return s.updateWorkspace(ctx, id, q, on, id)
}

// SetFlyApp links a workspace to the Fly.io app it runs as. config is the
// repo's fly.toml, when it has one; source says how the link was made.
func (s *Store) SetFlyApp(ctx context.Context, id int64, app, config, source string) (model.Workspace, error) {
	return s.updateWorkspace(ctx, id, `UPDATE workspaces SET fly_app = ?, fly_config = ?, fly_source = ? WHERE id = ?`, app, config, source, id)
}

func (s *Store) updateWorkspace(ctx context.Context, id int64, q string, args ...any) (model.Workspace, error) {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return model.Workspace{}, fmt.Errorf("update workspace: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return model.Workspace{}, ErrNotFound
	}
	return s.Workspace(ctx, id)
}

// Setting reads a setting, or "" when it is not set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting stores a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

const deployColumns = `id, workspace_id, COALESCE(card_id, 0), kind, state, step, error, fly_app, sha, url, pr_url, started_at, finished_at`

func scanDeploy(row scanner) (model.Deploy, error) {
	var d model.Deploy
	var kind, state, started string
	var finished sql.NullString
	if err := row.Scan(&d.ID, &d.WorkspaceID, &d.CardID, &kind, &state, &d.Step, &d.Error, &d.FlyApp, &d.SHA, &d.URL, &d.PRURL, &started, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Deploy{}, ErrNotFound
		}
		return model.Deploy{}, fmt.Errorf("scan deploy: %w", err)
	}
	d.Kind, d.State = model.DeployKind(kind), model.DeployState(state)
	d.StartedAt, d.FinishedAt = parseTime(started), parseNullTime(finished)
	return d, nil
}

// StartDeploy records that a deploy began, unless one for the workspace is
// running.
func (s *Store) StartDeploy(ctx context.Context, workspaceID, cardID int64, kind model.DeployKind, app, step string) (model.Deploy, error) {
	var running int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM deploys WHERE workspace_id = ? AND state = 'running'`, workspaceID).Scan(&running); err != nil {
		return model.Deploy{}, fmt.Errorf("start deploy: %w", err)
	}
	if running > 0 {
		return model.Deploy{}, fmt.Errorf("a deploy of this app is already running")
	}
	var card any
	if cardID != 0 {
		card = cardID
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO deploys (workspace_id, card_id, kind, state, step, fly_app, started_at) VALUES (?, ?, ?, 'running', ?, ?, ?)`,
		workspaceID, card, string(kind), step, app, now())
	if err != nil {
		return model.Deploy{}, fmt.Errorf("start deploy: %w", err)
	}
	id, _ := res.LastInsertId()
	return s.Deploy(ctx, id)
}

// Deploy reads one deploy.
func (s *Store) Deploy(ctx context.Context, id int64) (model.Deploy, error) {
	return scanDeploy(s.db.QueryRowContext(ctx, `SELECT `+deployColumns+` FROM deploys WHERE id = ?`, id))
}

// DeployStep records what a deploy is doing, and the app it deploys once
// that is known.
func (s *Store) DeployStep(ctx context.Context, id int64, step, app string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deploys SET step = ?, fly_app = CASE WHEN ? = '' THEN fly_app ELSE ? END WHERE id = ? AND state = 'running'`,
		step, app, app, id)
	return err
}

// DeployEnd is how a deploy ended.
type DeployEnd struct {
	Failed bool
	Step   string
	Error  string
	SHA    string
	URL    string
	PRURL  string
}

// FinishDeploy records how a deploy ended.
func (s *Store) FinishDeploy(ctx context.Context, id int64, e DeployEnd) (model.Deploy, error) {
	state := model.DeployStateDone
	if e.Failed {
		state = model.DeployStateFailed
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE deploys SET state = ?, step = ?, error = ?, sha = ?, url = ?, pr_url = ?, finished_at = ? WHERE id = ?`,
		string(state), e.Step, e.Error, e.SHA, e.URL, e.PRURL, now(), id); err != nil {
		return model.Deploy{}, fmt.Errorf("finish deploy: %w", err)
	}
	return s.Deploy(ctx, id)
}

// LatestDeploys returns each workspace's latest deploy.
func (s *Store) LatestDeploys(ctx context.Context) (map[int64]model.Deploy, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deployColumns+` FROM deploys WHERE id IN (SELECT MAX(id) FROM deploys GROUP BY workspace_id)`)
	if err != nil {
		return nil, fmt.Errorf("latest deploys: %w", err)
	}
	defer rows.Close()
	out := map[int64]model.Deploy{}
	for rows.Next() {
		d, err := scanDeploy(rows)
		if err != nil {
			return nil, err
		}
		out[d.WorkspaceID] = d
	}
	return out, rows.Err()
}

// InterruptedDeploys marks deploys a restart cut short as failed.
func (s *Store) InterruptedDeploys(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE deploys SET state = 'failed', error = 'The service restarted during the deploy.', finished_at = ? WHERE state = 'running'`, now())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// AutoUpdateWorkspaces lists the apps that apply updates on their own:
// watched, auto-update on, and the user's own.
func (s *Store) AutoUpdateWorkspaces(ctx context.Context) ([]model.Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workspaceColumns+` FROM workspaces w WHERE w.watching = 1 AND w.auto_update = 1 AND w.report_only = 0 ORDER BY w.id`)
	if err != nil {
		return nil, fmt.Errorf("auto-update workspaces: %w", err)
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

// WorkspaceBusy reports whether an update or a deploy of the workspace's
// app is running.
func (s *Store) WorkspaceBusy(ctx context.Context, workspaceID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
SELECT (SELECT COUNT(*) FROM runs r JOIN cards c ON c.id = r.card_id WHERE c.workspace_id = ? AND r.state = 'running')
     + (SELECT COUNT(*) FROM deploys WHERE workspace_id = ? AND state = 'running')`, workspaceID, workspaceID).Scan(&n)
	return n > 0, err
}

// FailedSince reports whether an update of the workspace's app failed
// after t, so auto-update can wait before trying the next one.
func (s *Store) FailedSince(ctx context.Context, workspaceID int64, t time.Time) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM runs r JOIN cards c ON c.id = r.card_id
WHERE c.workspace_id = ? AND r.state = 'failed' AND r.finished_at > ?`, workspaceID, t.UTC().Format(timeLayout)).Scan(&n)
	return n > 0, err
}

// NextAutoUpdate is the card auto-update takes next for a workspace: a
// confident verdict that asks for action, never tried before, the most
// urgent first. It returns ErrNotFound when there is none.
func (s *Store) NextAutoUpdate(ctx context.Context, workspaceID int64, kinds []model.Kind) (model.Card, error) {
	if len(kinds) == 0 {
		return model.Card{}, ErrNotFound
	}
	args := []any{workspaceID}
	for _, k := range kinds {
		args = append(args, string(k))
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
SELECT c.id FROM cards c
WHERE c.workspace_id = ? AND c.column_name = 'new' AND c.verdict IN ('breaking', 'act_by_date', 'worth_implementing')
  AND c.kind IN (`+strings.TrimSuffix(strings.Repeat("?, ", len(kinds)), ", ")+`)
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.card_id = c.id)
ORDER BY `+boardOrder+` LIMIT 1`, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Card{}, ErrNotFound
	}
	if err != nil {
		return model.Card{}, fmt.Errorf("next auto-update: %w", err)
	}
	return s.Card(ctx, id)
}

// subject is what a card is about, in a few words: the dependency's name
// and the version it goes to.
func subject(depKey, target, title string) string {
	name := depKey
	if _, after, ok := strings.Cut(depKey, ":"); ok {
		name = after
	}
	if name == "" {
		if r := []rune(title); len(r) > 60 {
			return string(r[:60]) + "…"
		}
		return title
	}
	if target != "" {
		return name + " " + target
	}
	return name
}

// Activity lists what Omnidelta did, newest first: updates found (one
// entry per app and day), pull requests opened, merges, deploys and what
// failed.
func (s *Store) Activity(ctx context.Context, limit int) ([]model.Activity, error) {
	var out []model.Activity
	add := func(q string, scan func(scanner) (model.Activity, error), args ...any) error {
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("activity: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	}
	err := add(`
SELECT w.id, w.owner || '/' || w.repo, COUNT(*), MAX(c.created_at)
FROM cards c JOIN workspaces w ON w.id = c.workspace_id
WHERE c.verdict <> 'ignore'
GROUP BY w.id, substr(c.created_at, 1, 10)`, func(r scanner) (model.Activity, error) {
		var a model.Activity
		var n int
		var at string
		if err := r.Scan(&a.WorkspaceID, &a.App, &n, &at); err != nil {
			return a, err
		}
		a.Kind, a.At = model.ActivityKindFound, parseTime(at)
		a.Subject = fmt.Sprintf("%d updates", n)
		if n == 1 {
			a.Subject = "1 update"
		}
		return a, nil
	})
	if err == nil {
		err = add(`
SELECT w.id, w.owner || '/' || w.repo, c.id, c.dep_key, c.target, c.title, r.state, r.pr_number, r.pr_url, r.error, r.tests, r.finished_at
FROM runs r JOIN cards c ON c.id = r.card_id JOIN workspaces w ON w.id = c.workspace_id
WHERE r.finished_at IS NOT NULL`, func(r scanner) (model.Activity, error) {
			var a model.Activity
			var dep, target, title, state, prURL, errText, tests, at string
			var pr int
			if err := r.Scan(&a.WorkspaceID, &a.App, &a.CardID, &dep, &target, &title, &state, &pr, &prURL, &errText, &tests, &at); err != nil {
				return a, err
			}
			a.At, a.Subject = parseTime(at), subject(dep, target, title)
			switch {
			case state == "failed":
				a.Kind, a.Detail = model.ActivityKindFailed, errText
			default:
				a.Kind, a.URL = model.ActivityKindDrafted, prURL
				a.Detail = fmt.Sprintf("Pull request #%d. %s", pr, tests)
			}
			return a, nil
		})
	}
	if err == nil {
		err = add(`
SELECT w.id, w.owner || '/' || w.repo, c.id, c.dep_key, c.target, c.title, r.pr_number, r.pr_url, r.merged_at
FROM runs r JOIN cards c ON c.id = r.card_id JOIN workspaces w ON w.id = c.workspace_id
WHERE r.merged_at IS NOT NULL`, func(r scanner) (model.Activity, error) {
			var a model.Activity
			var dep, target, title, at string
			var pr int
			if err := r.Scan(&a.WorkspaceID, &a.App, &a.CardID, &dep, &target, &title, &pr, &a.URL, &at); err != nil {
				return a, err
			}
			a.Kind, a.At, a.Subject = model.ActivityKindMerged, parseTime(at), subject(dep, target, title)
			a.Detail = fmt.Sprintf("Pull request #%d.", pr)
			return a, nil
		})
	}
	if err == nil {
		err = add(`
SELECT d.workspace_id, w.owner || '/' || w.repo, COALESCE(d.card_id, 0), d.kind, d.state, d.fly_app, d.url, d.error, d.finished_at
FROM deploys d JOIN workspaces w ON w.id = d.workspace_id
WHERE d.finished_at IS NOT NULL`, func(r scanner) (model.Activity, error) {
			var a model.Activity
			var kind, state, app, errText, at string
			if err := r.Scan(&a.WorkspaceID, &a.App, &a.CardID, &kind, &state, &app, &a.URL, &errText, &at); err != nil {
				return a, err
			}
			a.At, a.Subject = parseTime(at), app+" on Fly.io"
			if state == string(model.DeployStateFailed) {
				a.Kind, a.Detail = model.ActivityKindFailed, "Deploy failed: "+errText
			} else {
				a.Kind = model.ActivityKindDeployed
				if kind == string(model.DeployKindLaunch) {
					a.Detail = "First deploy."
				}
			}
			return a, nil
		})
	}
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// WorkspaceByRepo finds the workspace for owner/repo, ignoring case as
// GitHub does.
func (s *Store) WorkspaceByRepo(ctx context.Context, owner, repo string) (model.Workspace, error) {
	return scanWorkspace(s.db.QueryRowContext(ctx,
		`SELECT `+workspaceColumns+` FROM workspaces w WHERE lower(w.owner) = lower(?) AND lower(w.repo) = lower(?)`, owner, repo))
}

// AppCount is how many of an app's updates are open.
type AppCount struct {
	Updates  int // to apply, to decide on, or in progress
	NeedsYou int
}

// openUpdate is a card that counts as an open update: not done or
// dismissed, and asking for action, or unsure.
const openUpdate = `c.column_name IN ('new', 'needs_you', 'do_it', 'in_review') AND (c.verdict <> 'ignore' OR c.column_name = 'needs_you')`

// AppCounts counts each workspace's open updates as the Updates page shows
// them: one per upgrade, which holds every change a dependency's version
// brings, and of those, the ones whose row waits for the user to decide.
func (s *Store) AppCounts(ctx context.Context) (map[int64]AppCount, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+cardColumns+` FROM cards c`+cardJudgment+` WHERE `+openUpdate+` ORDER BY c.workspace_id, `+boardOrder)
	if err != nil {
		return nil, fmt.Errorf("app counts: %w", err)
	}
	defer rows.Close()
	var cards []model.Card
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		cards = append(cards, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[int64]AppCount{}
	for _, c := range shownUpdates(cards) {
		n := out[c.WorkspaceID]
		n.Updates++
		if c.Column == model.ColumnNeedsYou {
			n.NeedsYou++
		}
		out[c.WorkspaceID] = n
	}
	return out, nil
}

// busy reports whether a run is working on the card or has a pull request for it.
func busy(c model.Card) bool {
	return c.Work != nil && (c.Work.State == "running" || c.Work.PRURL != "")
}

// rowKeys names the row each card is shown in, as the Updates page groups
// them (groupUpdates in web/src/lib/updates.ts): the changes of an upgrade
// to a version share a row. Where no version is known, a change with a
// run of its own has its own row, and the others of its upgrade join the
// first such run that is under way or has a pull request; without one,
// they share a row of their own.
func rowKeys(cards []model.Card) []string {
	runs := map[string]string{}
	for _, c := range cards {
		up := fmt.Sprintf("%d|%s", c.WorkspaceID, c.Upgrade())
		if c.Dependency != "" && c.Target == "" && busy(c) && runs[up] == "" {
			runs[up] = fmt.Sprintf("%d|card|%d", c.WorkspaceID, c.ID)
		}
	}
	keys := make([]string, len(cards))
	for i, c := range cards {
		up := fmt.Sprintf("%d|%s", c.WorkspaceID, c.Upgrade())
		switch {
		case c.Dependency == "" || (c.Target == "" && c.Work != nil):
			keys[i] = fmt.Sprintf("%d|card|%d", c.WorkspaceID, c.ID)
		case c.Target == "" && runs[up] != "":
			keys[i] = runs[up]
		default:
			keys[i] = up
		}
	}
	return keys
}

// shownUpdates groups cards, the most urgent first, into upgrades (see
// rowKeys), and returns the card each upgrade's row shows: the one being
// worked on, or else the most urgent.
func shownUpdates(cards []model.Card) []model.Card {
	type upgrade struct{ lead, busy int }
	byKey := map[string]*upgrade{}
	var order []*upgrade
	keys := rowKeys(cards)
	for i, c := range cards {
		key := keys[i]
		u := byKey[key]
		if u == nil {
			u = &upgrade{lead: i, busy: -1}
			byKey[key] = u
			order = append(order, u)
		}
		if u.busy < 0 && busy(c) {
			u.busy = i
		}
	}
	out := make([]model.Card, 0, len(order))
	for _, u := range order {
		if u.busy >= 0 {
			out = append(out, cards[u.busy])
		} else {
			out = append(out, cards[u.lead])
		}
	}
	return out
}

// OpenUpdates lists a workspace's open updates, the most urgent first.
func (s *Store) OpenUpdates(ctx context.Context, workspaceID int64) ([]model.Card, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+cardColumns+` FROM cards c`+cardJudgment+` WHERE c.workspace_id = ? AND `+openUpdate+` ORDER BY `+boardOrder, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("open updates: %w", err)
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

// closedUpdate is a card that left the updates: done, or skipped by a
// person. Changes the decider judged not to matter go straight to
// Dismissed with no recorded move, and stay out.
const closedUpdate = `(c.column_name = 'done' OR c.column_name = 'dismissed' AND (c.verdict <> 'ignore'
  OR EXISTS (SELECT 1 FROM card_moves m WHERE m.card_id = c.id AND m.to_column = 'dismissed')))`

// ClosedUpdates lists a workspace's most recently closed updates, newest
// first, at most limit of them.
func (s *Store) ClosedUpdates(ctx context.Context, workspaceID int64, limit int) ([]model.Card, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+cardColumns+` FROM cards c`+cardJudgment+` WHERE c.workspace_id = ? AND `+closedUpdate+` ORDER BY c.updated_at DESC, c.id DESC LIMIT ?`,
		workspaceID, limit)
	if err != nil {
		return nil, fmt.Errorf("closed updates: %w", err)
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

// openColumns are the columns of updates still to be done.
var openColumns = []model.Column{model.ColumnNew, model.ColumnNeedsYou, model.ColumnDoIt, model.ColumnInReview}

// sameUpgrade limits a query on cards to the other changes of an upgrade
// (see model.Card.Upgrade); its arguments are the card's dependency, target
// and verdict.
const sameUpgrade = `dep_key = ? AND target = ? AND (target <> '' OR verdict = ?)`

// MoveUpgrade moves a card and, with it, the other changes of its upgrade:
// the cards of the same upgrade that have no run of their own and are open
// while the card is open, or sit in the card's closed column while it is
// closed. A person sees one upgrade, so skipping it or bringing it back
// moves all of it. It returns the card and the ids of the others that
// moved.
func (s *Store) MoveUpgrade(ctx context.Context, id int64, to model.Column) (model.Card, []int64, error) {
	card, err := s.Card(ctx, id)
	if err != nil {
		return model.Card{}, nil, err
	}
	from := card.Column
	moved, err := s.MoveCard(ctx, id, to)
	if err != nil || from == to || card.Upgrade() == "" {
		return moved, nil, err
	}
	kind := []model.Column{from}
	if slices.Contains(openColumns, from) {
		kind = openColumns
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(kind)), ", ")
	args := []any{card.WorkspaceID, id, card.Dependency, card.Target, string(card.Verdict), string(to)}
	for _, k := range kind {
		args = append(args, string(k))
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id FROM cards
WHERE workspace_id = ? AND id <> ? AND `+sameUpgrade+` AND column_name <> ?
  AND column_name IN (`+marks+`)
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.card_id = cards.id)`, args...)
	if err != nil {
		return moved, nil, fmt.Errorf("move upgrade: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var sib int64
		if err := rows.Scan(&sib); err != nil {
			rows.Close()
			return moved, nil, fmt.Errorf("move upgrade: %w", err)
		}
		ids = append(ids, sib)
	}
	rows.Close()
	var others []int64
	for _, sib := range ids {
		if _, err := s.MoveCard(ctx, sib, to); err != nil {
			return moved, others, err
		}
		others = append(others, sib)
	}
	return moved, others, nil
}

// MoveSiblingsDone moves to Done the other cards of the same upgrade that
// went into review with card, once its pull request merged.
func (s *Store) MoveSiblingsDone(ctx context.Context, card model.Card) {
	if card.Upgrade() == "" {
		return
	}
	s.db.ExecContext(ctx, `
UPDATE cards SET column_name = 'done', updated_at = ?
WHERE workspace_id = ? AND id <> ? AND `+sameUpgrade+` AND column_name = 'in_review'
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.card_id = cards.id)`,
		now(), card.WorkspaceID, card.ID, card.Dependency, card.Target, string(card.Verdict))
}
