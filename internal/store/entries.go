package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/njts/omnidelta/internal/model"
)

// Fetch is the last read of one source.
type Fetch struct {
	URL         string
	FetchedAt   time.Time
	OK          bool
	Error       string
	SnapshotKey string // where the page's last text is kept, for pages
	Entries     int    // entries found in that read
}

// LastFetch returns the last read of a source, if it was ever read.
func (s *Store) LastFetch(ctx context.Context, url string) (Fetch, bool, error) {
	var f Fetch
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT url, fetched_at, ok, error, snapshot_key, entries FROM source_fetches WHERE url = ?`, url).
		Scan(&f.URL, &at, &f.OK, &f.Error, &f.SnapshotKey, &f.Entries)
	if errors.Is(err, sql.ErrNoRows) {
		return Fetch{}, false, nil
	}
	if err != nil {
		return Fetch{}, false, fmt.Errorf("last fetch: %w", err)
	}
	f.FetchedAt = parseTime(at)
	return f, true, nil
}

// SaveFetch records a read of a source. A failed read keeps the last good
// snapshot, so the next diff is against what was last seen.
func (s *Store) SaveFetch(ctx context.Context, f Fetch) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO source_fetches (url, fetched_at, ok, error, snapshot_key, entries) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (url) DO UPDATE SET fetched_at = excluded.fetched_at, ok = excluded.ok, error = excluded.error,
	snapshot_key = CASE WHEN excluded.snapshot_key = '' THEN source_fetches.snapshot_key ELSE excluded.snapshot_key END,
	entries = excluded.entries`,
		f.URL, now(), f.OK, f.Error, f.SnapshotKey, f.Entries)
	if err != nil {
		return fmt.Errorf("save fetch: %w", err)
	}
	return nil
}

// Doc is one document of an entry.
type Doc struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

// Entry is one announcement read from a source.
type Entry struct {
	ID        int64
	SourceURL string
	Key       string // the release tag, changelog version or page digest
	Title     string
	URL       string
	Version   string
	Published *time.Time
	Docs      []Doc
	Status    string // new, read, failed or skipped
	Note      string
	ReadBy    string
	Dropped   int
}

// AddEntries stores the entries not already known for their source and
// reports how many were new.
func (s *Store) AddEntries(ctx context.Context, entries []Entry) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add entries: %w", err)
	}
	defer tx.Rollback()
	added := 0
	ts := now()
	for _, e := range entries {
		docs, err := json.Marshal(e.Docs)
		if err != nil {
			return 0, err
		}
		var published any
		if e.Published != nil && !e.Published.IsZero() {
			published = e.Published.UTC().Format(timeLayout)
		}
		res, err := tx.ExecContext(ctx, `
INSERT INTO entries (source_url, entry_key, title, url, version, published_at, docs, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (source_url, entry_key) DO NOTHING`,
			e.SourceURL, e.Key, e.Title, e.URL, e.Version, published, string(docs), ts)
		if err != nil {
			return 0, fmt.Errorf("add entry %s: %w", e.Key, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	return added, tx.Commit()
}

const entryColumns = `id, source_url, entry_key, title, url, version, published_at, docs, status, note, read_by, dropped`

func scanEntry(row scanner) (Entry, error) {
	var e Entry
	var published sql.NullString
	var docs string
	if err := row.Scan(&e.ID, &e.SourceURL, &e.Key, &e.Title, &e.URL, &e.Version, &published, &docs, &e.Status, &e.Note, &e.ReadBy, &e.Dropped); err != nil {
		return Entry{}, fmt.Errorf("scan entry: %w", err)
	}
	e.Published = parseNullTime(published)
	if err := json.Unmarshal([]byte(docs), &e.Docs); err != nil {
		return Entry{}, fmt.Errorf("decode entry %d: %w", e.ID, err)
	}
	return e, nil
}

// NewEntries lists the entries of the given sources that have not been
// read, oldest first.
func (s *Store) NewEntries(ctx context.Context, urls []string) ([]Entry, error) {
	if len(urls) == 0 {
		return nil, nil
	}
	args := make([]any, len(urls))
	for i, u := range urls {
		args[i] = u
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(urls)), ",")
	rows, err := s.db.QueryContext(ctx, `SELECT `+entryColumns+` FROM entries WHERE status = 'new' AND source_url IN (`+in+`) ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("new entries: %w", err)
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// VersionRead reports whether an entry for version was already read from
// one of urls, so the same release is not read twice from two sources.
func (s *Store) VersionRead(ctx context.Context, urls []string, version string) (bool, error) {
	if version == "" || len(urls) == 0 {
		return false, nil
	}
	args := []any{version}
	for _, u := range urls {
		args = append(args, u)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(urls)), ",")
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE status = 'read' AND version = ? AND source_url IN (`+in+`)`, args...).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("version read: %w", err)
	}
	return n > 0, nil
}

// Change is one change an entry announces.
type Change struct {
	ID       int64
	EntryID  int64
	Kind     model.Kind
	Title    string
	Summary  string
	Quote    string
	QuoteURL string
	Deadline *time.Time
	Versions string
	Symbols  []string
	Advisory *model.Advisory // when the change is a vulnerability a database lists

	// From the entry, when listed.
	SourceURL    string
	EntryTitle   string
	EntryURL     string
	EntryVersion string
}

// SaveRead records the changes read from an entry and marks it read.
func (s *Store) SaveRead(ctx context.Context, entryID int64, changes []Change, readBy string, dropped int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save read: %w", err)
	}
	defer tx.Rollback()
	ts := now()
	if err := insertChanges(ctx, tx, entryID, changes, ts); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE entries SET status = 'read', read_by = ?, dropped = ?, read_at = ? WHERE id = ?`, readBy, dropped, ts, entryID)
	if err != nil {
		return fmt.Errorf("save read: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func insertChanges(ctx context.Context, tx *sql.Tx, entryID int64, changes []Change, ts string) error {
	for _, c := range changes {
		if !c.Kind.Valid() {
			return fmt.Errorf("save read: unknown kind %q", c.Kind)
		}
		if c.Symbols == nil {
			c.Symbols = []string{}
		}
		symbols, err := json.Marshal(c.Symbols)
		if err != nil {
			return err
		}
		var deadline, advisory any
		if c.Deadline != nil {
			deadline = c.Deadline.UTC().Format(dateLayout)
		}
		if c.Advisory != nil {
			b, err := json.Marshal(c.Advisory)
			if err != nil {
				return err
			}
			advisory = string(b)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO changes (entry_id, kind, title, summary, quote, quote_url, deadline, versions, symbols, advisory, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			entryID, string(c.Kind), c.Title, c.Summary, c.Quote, c.QuoteURL, deadline, c.Versions, string(symbols), advisory, ts); err != nil {
			return fmt.Errorf("save change: %w", err)
		}
	}
	return nil
}

// AddReadEntry stores an entry whose changes are known without reading it,
// such as an advisory from a vulnerability database, with those changes.
// It reports false, and stores nothing, when the entry is already known.
func (s *Store) AddReadEntry(ctx context.Context, e Entry, changes []Change, readBy string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("add read entry: %w", err)
	}
	defer tx.Rollback()
	docs, err := json.Marshal(e.Docs)
	if err != nil {
		return false, err
	}
	var published any
	if e.Published != nil && !e.Published.IsZero() {
		published = e.Published.UTC().Format(timeLayout)
	}
	ts := now()
	res, err := tx.ExecContext(ctx, `
INSERT INTO entries (source_url, entry_key, title, url, version, published_at, docs, status, read_by, fetched_at, read_at)
VALUES (?, ?, ?, ?, ?, ?, ?, 'read', ?, ?, ?) ON CONFLICT (source_url, entry_key) DO NOTHING`,
		e.SourceURL, e.Key, e.Title, e.URL, e.Version, published, string(docs), readBy, ts, ts)
	if err != nil {
		return false, fmt.Errorf("add read entry %s: %w", e.Key, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return false, err
	}
	if err := insertChanges(ctx, tx, id, changes, ts); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// MarkEntry sets an entry's status without changes: failed, with why, or
// skipped, for example as a copy of a version already read elsewhere.
func (s *Store) MarkEntry(ctx context.Context, entryID int64, status, note string) error {
	if status != "failed" && status != "skipped" && status != "new" {
		return fmt.Errorf("mark entry: unknown status %q", status)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE entries SET status = ?, note = ?, read_at = ? WHERE id = ?`, status, note, now(), entryID)
	return err
}

// Changes lists the changes read from the given sources, newest entry first.
func (s *Store) Changes(ctx context.Context, urls []string) ([]Change, error) {
	if len(urls) == 0 {
		return nil, nil
	}
	args := make([]any, len(urls))
	for i, u := range urls {
		args[i] = u
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(urls)), ",")
	rows, err := s.db.QueryContext(ctx, `
SELECT `+changeColumns+`
FROM changes c JOIN entries e ON e.id = c.entry_id
WHERE e.source_url IN (`+in+`)
ORDER BY e.published_at DESC, c.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	return scanChanges(rows)
}

// changeColumns are what scanChanges reads, from changes c and entries e.
const changeColumns = `c.id, c.entry_id, c.kind, c.title, c.summary, c.quote, c.quote_url, c.deadline, c.versions, c.symbols,
       c.advisory, e.source_url, e.title, e.url, e.version`

func scanChanges(rows *sql.Rows) ([]Change, error) {
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var kind, symbols string
		var deadline, advisory sql.NullString
		if err := rows.Scan(&c.ID, &c.EntryID, &kind, &c.Title, &c.Summary, &c.Quote, &c.QuoteURL, &deadline, &c.Versions, &symbols,
			&advisory, &c.SourceURL, &c.EntryTitle, &c.EntryURL, &c.EntryVersion); err != nil {
			return nil, fmt.Errorf("scan change: %w", err)
		}
		c.Kind = model.Kind(kind)
		if deadline.Valid {
			if t, err := time.Parse(dateLayout, deadline.String); err == nil {
				c.Deadline = &t
			}
		}
		if err := json.Unmarshal([]byte(symbols), &c.Symbols); err != nil {
			return nil, fmt.Errorf("decode change %d: %w", c.ID, err)
		}
		if advisory.Valid && advisory.String != "" {
			c.Advisory = &model.Advisory{}
			if err := json.Unmarshal([]byte(advisory.String), c.Advisory); err != nil {
				return nil, fmt.Errorf("decode advisory of change %d: %w", c.ID, err)
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Judgment is what a change means for one workspace.
type Judgment struct {
	WorkspaceID   int64
	ChangeID      int64
	Matched       bool // the change touches the code
	Verdict       model.Verdict
	Confidence    float64
	Probabilities map[string]float64
	DecidedBy     string

	FoundBy  string  // how the change was found in the code: FoundByName, FoundByVersion, FoundByPin or FoundByMeaning
	Searched bool    // a search by meaning ran for the change
	MeaningP float64 // after one: the probability that the code it found uses what changed
}

// How a change was found in the code.
const (
	FoundByName    = "name"    // a line uses a name the change gives
	FoundByVersion = "version" // the change names a runtime, image or service version in use
	FoundByPin     = "pin"     // a security fix in a library the code pins
	FoundByMeaning = "meaning" // code close in meaning, which Jev judged to use what changed
	FoundByRepeat  = "repeat"  // not on its own: it repeats a change that has a card
)

// Unjudged lists the changes from the given sources that the workspace has
// no judgment for yet.
func (s *Store) Unjudged(ctx context.Context, workspaceID int64, urls []string) ([]Change, error) {
	all, err := s.Changes(ctx, urls)
	if err != nil {
		return nil, err
	}
	judged := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT change_id FROM judgments WHERE workspace_id = ?`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list judgments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		judged[id] = true
	}
	var out []Change
	for _, c := range all {
		if !judged[c.ID] {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// SaveJudgment records what a change means for a workspace and, when card
// is not nil, adds the card for it, both at once.
func (s *Store) SaveJudgment(ctx context.Context, j Judgment, card *model.Card) (model.Card, error) {
	if card != nil {
		if err := validateCard(*card); err != nil {
			return model.Card{}, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Card{}, fmt.Errorf("save judgment: %w", err)
	}
	defer tx.Rollback()
	probs, err := json.Marshal(j.Probabilities)
	if err != nil {
		return model.Card{}, err
	}
	var confidence any
	if j.Verdict != "" {
		confidence = j.Confidence
	}
	var meaningP, meaningAt any
	if j.Searched {
		meaningP, meaningAt = j.MeaningP, now()
	}
	// A change judged not to touch the code may be found by meaning later;
	// one that touches it is never judged again.
	if _, err := tx.ExecContext(ctx, `
INSERT INTO judgments (workspace_id, change_id, matched, verdict, confidence, probabilities, decided_by, judged_at,
                       found_by, meaning_p, meaning_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (workspace_id, change_id) DO UPDATE SET
	matched = excluded.matched, verdict = excluded.verdict, confidence = excluded.confidence,
	probabilities = excluded.probabilities, decided_by = excluded.decided_by, found_by = excluded.found_by,
	judged_at = CASE WHEN excluded.matched THEN excluded.judged_at ELSE judgments.judged_at END,
	meaning_p = COALESCE(excluded.meaning_p, judgments.meaning_p),
	meaning_at = COALESCE(excluded.meaning_at, judgments.meaning_at)
WHERE judgments.matched = 0`,
		j.WorkspaceID, j.ChangeID, j.Matched, string(j.Verdict), confidence, string(probs), j.DecidedBy, now(),
		j.FoundBy, meaningP, meaningAt); err != nil {
		return model.Card{}, fmt.Errorf("save judgment: %w", err)
	}
	var id int64
	if card != nil {
		again, err := repeats(ctx, tx, *card)
		if err != nil {
			return model.Card{}, err
		}
		if again {
			card = nil
		}
	}
	if card != nil {
		c := *card
		if c.Column == "" {
			c.Column = model.ColumnNew
		}
		ev, err := encodeEvidence(c.Evidence)
		if err != nil {
			return model.Card{}, err
		}
		findings := c.Findings
		if findings == nil {
			findings = []model.Finding{}
		}
		fs, err := json.Marshal(findings)
		if err != nil {
			return model.Card{}, err
		}
		var deadline, severity any
		if c.Deadline != nil {
			deadline = c.Deadline.UTC().Format(dateLayout)
		}
		if c.Severity != "" {
			severity = string(c.Severity)
		}
		ts := now()
		res, err := tx.ExecContext(ctx, `
INSERT INTO cards (workspace_id, title, summary, kind, verdict, confidence, deadline, severity, column_name, evidence,
                   source_url, change_id, dep_key, findings, target, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (workspace_id, change_id) WHERE change_id IS NOT NULL DO NOTHING`,
			c.WorkspaceID, c.Title, c.Summary, string(c.Kind), string(c.Verdict), c.Confidence, deadline, severity,
			string(c.Column), ev, c.SourceURL, j.ChangeID, c.Dependency, string(fs), c.Target, ts, ts)
		if err != nil {
			return model.Card{}, fmt.Errorf("add card: %w", err)
		}
		id, _ = res.LastInsertId()
	}
	if err := tx.Commit(); err != nil {
		return model.Card{}, fmt.Errorf("save judgment: %w", err)
	}
	if id == 0 {
		return model.Card{}, nil
	}
	return s.Card(ctx, id)
}

// repeats reports whether a card of the same dependency in the workspace,
// in any column, already quotes the words card quotes. Several releases can
// carry one notice, as each image of a set repeats an announcement; it is
// one change, and one that was skipped or done stays so.
func repeats(ctx context.Context, tx *sql.Tx, card model.Card) (bool, error) {
	quote := sameWords(firstQuote(card.Evidence))
	if card.Dependency == "" || quote == "" {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT evidence FROM cards WHERE workspace_id = ? AND dep_key = ?`, card.WorkspaceID, card.Dependency)
	if err != nil {
		return false, fmt.Errorf("compare quotes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, fmt.Errorf("compare quotes: %w", err)
		}
		var ev []model.Evidence
		if json.Unmarshal([]byte(raw), &ev) == nil && sameWords(firstQuote(ev)) == quote {
			return true, nil
		}
	}
	return false, rows.Err()
}

// firstQuote is the first source quote among the evidence, or "".
func firstQuote(ev []model.Evidence) string {
	for _, e := range ev {
		if e.Quote != "" {
			return e.Quote
		}
	}
	return ""
}

var linkTarget = regexp.MustCompile(`\]\([^)]*\)`)

// sameWords is a quote without its markup, link targets, case and spacing,
// so copies of one notice set in a table, a link or plain text compare equal.
func sameWords(q string) string {
	q = linkTarget.ReplaceAllString(q, "]")
	q = strings.Map(func(r rune) rune {
		if strings.ContainsRune("[]|*`#>", r) {
			return ' '
		}
		return r
	}, q)
	return strings.ToLower(strings.Join(strings.Fields(q), " "))
}

// CardDependencies lists the dependencies that have a card of the given
// kind in the workspace, in any column.
func (s *Store) CardDependencies(ctx context.Context, workspaceID int64, kind model.Kind) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT dep_key FROM cards WHERE workspace_id = ? AND kind = ? AND dep_key != ''`, workspaceID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("card dependencies: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// EntryKeys lists the keys of a source's entries.
func (s *Store) EntryKeys(ctx context.Context, sourceURL string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT entry_key FROM entries WHERE source_url = ?`, sourceURL)
	if err != nil {
		return nil, fmt.Errorf("entry keys: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// ForgetJudgments drops a workspace's judgments and the cards made from
// them that nobody has moved, so its changes are judged again, for example
// after the thresholds change. Cards a person moved stay as they are.
func (s *Store) ForgetJudgments(ctx context.Context, workspaceID int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("forget judgments: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
DELETE FROM cards WHERE workspace_id = ? AND change_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM card_moves m WHERE m.card_id = cards.id)`, workspaceID)
	if err != nil {
		return 0, fmt.Errorf("forget cards: %w", err)
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `
DELETE FROM judgments WHERE workspace_id = ?
  AND change_id NOT IN (SELECT change_id FROM cards WHERE workspace_id = ? AND change_id IS NOT NULL)`, workspaceID, workspaceID); err != nil {
		return 0, fmt.Errorf("forget judgments: %w", err)
	}
	return int(n), tx.Commit()
}

// StartRun records that work on a card began, unless work on it is running.
func (s *Store) StartRun(ctx context.Context, cardID int64, step string) (int64, error) {
	var running int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE card_id = ? AND state = 'running'`, cardID).Scan(&running); err != nil {
		return 0, fmt.Errorf("start run: %w", err)
	}
	if running > 0 {
		return 0, fmt.Errorf("work on card %d is already running", cardID)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO runs (card_id, state, step, started_at) VALUES (?, 'running', ?, ?)`, cardID, step, now())
	if err != nil {
		return 0, fmt.Errorf("start run: %w", err)
	}
	return res.LastInsertId()
}

// RunStep records what a run is doing.
func (s *Store) RunStep(ctx context.Context, runID int64, step string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET step = ? WHERE id = ? AND state = 'running'`, step, runID)
	return err
}

// RunEnd is how a run ended.
type RunEnd struct {
	Failed      bool
	Step        string
	Error       string
	PRURL       string
	PRNumber    int
	PRNodeID    string // GitHub's id for the pull request, to take it out of draft
	HeadSHA     string // the commit that was tested, the only one auto-update merges
	Tests       string
	TestsPassed *bool // nil when no tests ran
	LogKey      string
}

// FinishRun records how a run ended.
func (s *Store) FinishRun(ctx context.Context, runID int64, e RunEnd) error {
	state := "done"
	if e.Failed {
		state = "failed"
	}
	var passed any
	if e.TestsPassed != nil {
		passed = *e.TestsPassed
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE runs SET state = ?, step = ?, error = ?, pr_url = ?, pr_number = ?, pr_node_id = ?, head_sha = ?, tests = ?, tests_passed = ?,
       log_key = ?, finished_at = ? WHERE id = ?`,
		state, e.Step, e.Error, e.PRURL, e.PRNumber, e.PRNodeID, e.HeadSHA, e.Tests, passed, e.LogKey, now(), runID)
	return err
}

// NoteRun replaces a finished run's last step, to say what happened after
// it, such as why its pull request was not merged.
func (s *Store) NoteRun(ctx context.Context, runID int64, step string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET step = ? WHERE id = ?`, step, runID)
	return err
}

// SetMerged records that a run's pull request was merged, as sha.
func (s *Store) SetMerged(ctx context.Context, runID int64, sha, step string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET pr_state = 'merged', merged_sha = ?, merged_at = ?, step = ? WHERE id = ?`, sha, now(), step, runID)
	return err
}

// OpenPR is a draft pull request Omnidelta opened that was last seen open.
type OpenPR struct {
	RunID    int64
	CardID   int64
	Column   model.Column
	Owner    string
	Repo     string
	PRNumber int
}

// OpenPRs lists the pull requests of each card's latest run that were not
// yet seen merged or closed, on repos the user owns.
func (s *Store) OpenPRs(ctx context.Context) ([]OpenPR, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT r.id, c.id, c.column_name, w.owner, w.repo, r.pr_number
FROM runs r
JOIN cards c ON c.id = r.card_id
JOIN workspaces w ON w.id = c.workspace_id
WHERE r.id = (SELECT MAX(id) FROM runs WHERE card_id = c.id)
  AND r.state = 'done' AND r.pr_number > 0 AND r.pr_state IN ('', 'open') AND w.report_only = 0
ORDER BY r.id`)
	if err != nil {
		return nil, fmt.Errorf("open pull requests: %w", err)
	}
	defer rows.Close()
	var out []OpenPR
	for rows.Next() {
		var p OpenPR
		var col string
		if err := rows.Scan(&p.RunID, &p.CardID, &col, &p.Owner, &p.Repo, &p.PRNumber); err != nil {
			return nil, err
		}
		p.Column = model.Column(col)
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPRState records what became of a run's pull request: open, merged or
// closed.
func (s *Store) SetPRState(ctx context.Context, runID int64, state string) error {
	switch state {
	case "open", "merged", "closed":
	default:
		return fmt.Errorf("set pull request state: unknown state %q", state)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET pr_state = ? WHERE id = ?`, state, runID)
	return err
}

// InterruptedRuns marks runs a restart cut short as failed, and returns
// how many there were.
func (s *Store) InterruptedRuns(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET state = 'failed', error = 'The service restarted during the run.', finished_at = ? WHERE state = 'running'`, now())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
