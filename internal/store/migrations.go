package store

// migrations run in order; each is applied once and recorded in
// schema_migrations. Never edit an applied migration: add a new one.
var migrations = []string{
	// 1: workspaces, cards, and the log of card moves (the learn step reads it).
	`
CREATE TABLE workspaces (
	id         INTEGER PRIMARY KEY,
	owner      TEXT NOT NULL COLLATE NOCASE,
	repo       TEXT NOT NULL COLLATE NOCASE,
	created_at TEXT NOT NULL,
	UNIQUE (owner, repo)
);

CREATE TABLE cards (
	id           INTEGER PRIMARY KEY,
	workspace_id INTEGER NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
	title        TEXT NOT NULL,
	summary      TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL CHECK (kind IN ('api_change', 'deprecation', 'end_of_life', 'security', 'pricing', 'feature')),
	verdict      TEXT NOT NULL CHECK (verdict IN ('breaking', 'act_by_date', 'worth_implementing', 'ignore')),
	confidence   REAL NOT NULL CHECK (confidence BETWEEN 0 AND 1),
	deadline     TEXT,
	severity     TEXT CHECK (severity IN ('low', 'medium', 'high', 'critical')),
	column_name  TEXT NOT NULL DEFAULT 'new' CHECK (column_name IN ('new', 'needs_you', 'do_it', 'in_review', 'done', 'dismissed')),
	evidence     TEXT NOT NULL DEFAULT '[]',
	source_url   TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);

CREATE INDEX cards_by_workspace ON cards (workspace_id, column_name);

CREATE TABLE card_moves (
	id          INTEGER PRIMARY KEY,
	card_id     INTEGER NOT NULL REFERENCES cards (id) ON DELETE CASCADE,
	from_column TEXT NOT NULL,
	to_column   TEXT NOT NULL,
	at          TEXT NOT NULL
);
`,

	// 2: what each repo depends on, and how far mapping it has got.
	`
ALTER TABLE workspaces ADD COLUMN map_state TEXT NOT NULL DEFAULT 'none'
	CHECK (map_state IN ('none', 'mapping', 'mapped', 'failed'));
ALTER TABLE workspaces ADD COLUMN map_error TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN commit_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN mapped_at TEXT;
ALTER TABLE workspaces ADD COLUMN confirmed_at TEXT;

CREATE TABLE stack_items (
	id              INTEGER PRIMARY KEY,
	workspace_id    INTEGER NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
	kind            TEXT NOT NULL CHECK (kind IN ('runtime', 'service', 'platform', 'library', 'image', 'action')),
	ecosystem       TEXT NOT NULL,
	name            TEXT NOT NULL,
	label           TEXT NOT NULL,
	version         TEXT NOT NULL DEFAULT '',
	constraint_text TEXT NOT NULL DEFAULT '',
	direct          INTEGER NOT NULL DEFAULT 1,
	dev             INTEGER NOT NULL DEFAULT 0,
	state           TEXT NOT NULL DEFAULT 'proposed' CHECK (state IN ('proposed', 'confirmed', 'removed')),
	added           INTEGER NOT NULL DEFAULT 0,
	evidence        TEXT NOT NULL DEFAULT '[]',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	UNIQUE (workspace_id, kind, ecosystem, name, version)
);
`,

	// 3: official sources per dependency, shared by every workspace, and
	// when each dependency's sources were last looked for.
	`
CREATE TABLE sources (
	id            INTEGER PRIMARY KEY,
	dep_key       TEXT NOT NULL,
	url           TEXT NOT NULL,
	kind          TEXT NOT NULL,
	title         TEXT NOT NULL DEFAULT '',
	found_by      TEXT NOT NULL DEFAULT '',
	status        TEXT NOT NULL CHECK (status IN ('official', 'unsure', 'rejected')),
	probability   REAL NOT NULL CHECK (probability BETWEEN 0 AND 1),
	decided_by    TEXT NOT NULL DEFAULT '',
	last_entry_at TEXT,
	created_at    TEXT NOT NULL,
	updated_at    TEXT NOT NULL,
	UNIQUE (dep_key, url)
);

CREATE TABLE discoveries (
	dep_key    TEXT PRIMARY KEY,
	coverage   TEXT NOT NULL CHECK (coverage IN ('watched', 'unsure', 'not_found')),
	note       TEXT NOT NULL DEFAULT '',
	checked_at TEXT NOT NULL
);
`,

	// 4: what was fetched from each source, the entries read from it, and
	// the changes those entries announce.
	`
CREATE TABLE source_fetches (
	url           TEXT PRIMARY KEY,
	fetched_at    TEXT NOT NULL,
	ok            INTEGER NOT NULL,
	error         TEXT NOT NULL DEFAULT '',
	snapshot_key  TEXT NOT NULL DEFAULT '',
	entries       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE entries (
	id           INTEGER PRIMARY KEY,
	source_url   TEXT NOT NULL,
	entry_key    TEXT NOT NULL,
	title        TEXT NOT NULL,
	url          TEXT NOT NULL,
	version      TEXT NOT NULL DEFAULT '',
	published_at TEXT,
	docs         TEXT NOT NULL DEFAULT '[]',
	status       TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'read', 'failed', 'skipped')),
	note         TEXT NOT NULL DEFAULT '',
	read_by      TEXT NOT NULL DEFAULT '',
	dropped      INTEGER NOT NULL DEFAULT 0,
	fetched_at   TEXT NOT NULL,
	read_at      TEXT,
	UNIQUE (source_url, entry_key)
);

CREATE TABLE changes (
	id         INTEGER PRIMARY KEY,
	entry_id   INTEGER NOT NULL REFERENCES entries (id) ON DELETE CASCADE,
	kind       TEXT NOT NULL CHECK (kind IN ('api_change', 'deprecation', 'end_of_life', 'security', 'pricing', 'feature')),
	title      TEXT NOT NULL,
	summary    TEXT NOT NULL DEFAULT '',
	quote      TEXT NOT NULL,
	quote_url  TEXT NOT NULL,
	deadline   TEXT,
	versions   TEXT NOT NULL DEFAULT '',
	symbols    TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL
);

CREATE INDEX changes_by_entry ON changes (entry_id);
`,

	// 5: what each change means for each workspace. Every change is judged
	// once per workspace; those that touch the code become cards.
	`
UPDATE changes SET symbols = '[]' WHERE symbols = 'null';

ALTER TABLE cards ADD COLUMN change_id INTEGER REFERENCES changes (id) ON DELETE SET NULL;
CREATE UNIQUE INDEX cards_by_change ON cards (workspace_id, change_id) WHERE change_id IS NOT NULL;

CREATE TABLE judgments (
	workspace_id  INTEGER NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
	change_id     INTEGER NOT NULL REFERENCES changes (id) ON DELETE CASCADE,
	matched       INTEGER NOT NULL,
	verdict       TEXT NOT NULL DEFAULT '',
	confidence    REAL,
	probabilities TEXT NOT NULL DEFAULT '{}',
	decided_by    TEXT NOT NULL DEFAULT '',
	judged_at     TEXT NOT NULL,
	PRIMARY KEY (workspace_id, change_id)
);
`,

	// 6: each card's dependency, and the runs that draft and test a fix
	// for a card and open its pull request.
	`
ALTER TABLE cards ADD COLUMN dep_key TEXT NOT NULL DEFAULT '';

CREATE TABLE runs (
	id          INTEGER PRIMARY KEY,
	card_id     INTEGER NOT NULL REFERENCES cards (id) ON DELETE CASCADE,
	state       TEXT NOT NULL CHECK (state IN ('running', 'done', 'failed')),
	step        TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	pr_url      TEXT NOT NULL DEFAULT '',
	pr_number   INTEGER NOT NULL DEFAULT 0,
	tests       TEXT NOT NULL DEFAULT '',
	log_key     TEXT NOT NULL DEFAULT '',
	started_at  TEXT NOT NULL,
	finished_at TEXT
);

CREATE INDEX runs_by_card ON runs (card_id, id);
`,

	// 7: vulnerabilities from a database rather than from reading text:
	// each change may carry its advisory, and each security card its
	// advisories with whether the code reaches them.
	`
ALTER TABLE changes ADD COLUMN advisory TEXT;
ALTER TABLE cards ADD COLUMN findings TEXT NOT NULL DEFAULT '[]';
`,

	// 8: repos the user does not own are watched in report-only mode:
	// mapped, read and judged, and never written to. Every repo starts in
	// it until a check through GitHub says the user owns it.
	`
ALTER TABLE workspaces ADD COLUMN report_only INTEGER NOT NULL DEFAULT 1;

UPDATE entries SET url = source_url
WHERE source_url LIKE 'https://endoflife.date/%' AND url LIKE 'https://endoflife.date/api/%';

-- An end-of-life card links to the product's page, not to the API record.
UPDATE cards SET source_url = 'https://endoflife.date/' || substr(source_url, 40, instr(substr(source_url, 40), '/') - 1)
WHERE source_url LIKE 'https://endoflife.date/api/v1/products/%/releases/%';
`,

	// 9: what became of each draft pull request: open, merged, or closed
	// without merging.
	`
ALTER TABLE runs ADD COLUMN pr_state TEXT NOT NULL DEFAULT '';
`,

	// 10: apps. Each repo is watched or not, updated on its own or not, and
	// may be linked to the Fly.io app it runs as. Runs keep what auto-update
	// needs to merge what was tested; deploys are kept on their own.
	`
ALTER TABLE workspaces ADD COLUMN watching INTEGER NOT NULL DEFAULT 1;
ALTER TABLE workspaces ADD COLUMN auto_update INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workspaces ADD COLUMN fly_app TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN fly_config TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN fly_source TEXT NOT NULL DEFAULT '';

ALTER TABLE cards ADD COLUMN target TEXT NOT NULL DEFAULT '';
UPDATE cards SET target = COALESCE((SELECT e.version FROM changes c JOIN entries e ON e.id = c.entry_id WHERE c.id = cards.change_id), '')
WHERE kind <> 'security';
UPDATE cards SET target = trim(substr(title, instr(title, ' to ') + 4, instr(title, ':') - instr(title, ' to ') - 4))
WHERE kind = 'security' AND title LIKE 'Upgrade % to %:%';

ALTER TABLE runs ADD COLUMN tests_passed INTEGER;
ALTER TABLE runs ADD COLUMN head_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN pr_node_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN merged_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN merged_at TEXT;

CREATE TABLE deploys (
	id           INTEGER PRIMARY KEY,
	workspace_id INTEGER NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
	card_id      INTEGER REFERENCES cards (id) ON DELETE SET NULL,
	kind         TEXT NOT NULL CHECK (kind IN ('update', 'launch', 'manual')),
	state        TEXT NOT NULL CHECK (state IN ('running', 'done', 'failed')),
	step         TEXT NOT NULL DEFAULT '',
	error        TEXT NOT NULL DEFAULT '',
	fly_app      TEXT NOT NULL DEFAULT '',
	sha          TEXT NOT NULL DEFAULT '',
	url          TEXT NOT NULL DEFAULT '',
	pr_url       TEXT NOT NULL DEFAULT '',
	started_at   TEXT NOT NULL,
	finished_at  TEXT
);
CREATE INDEX deploys_by_workspace ON deploys (workspace_id, id);

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`,

	// 11: code searched by meaning. Each app's code is kept in pieces in a
	// Pinecone index: code_index says which commit the index holds, and
	// code_pieces which pieces, so a new commit sends only what changed. A
	// judgment says how its change was found in the code, and when a
	// search by meaning ran for it, with Jev's probability that what it
	// found uses what changed.
	`
ALTER TABLE judgments ADD COLUMN found_by TEXT NOT NULL DEFAULT '';
ALTER TABLE judgments ADD COLUMN meaning_p REAL;
ALTER TABLE judgments ADD COLUMN meaning_at TEXT;

CREATE TABLE code_index (
	workspace_id INTEGER PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
	namespace    TEXT NOT NULL,
	sha          TEXT NOT NULL DEFAULT '',
	pieces       INTEGER NOT NULL DEFAULT 0,
	left_out     INTEGER NOT NULL DEFAULT 0,
	error        TEXT NOT NULL DEFAULT '',
	indexed_at   TEXT
);

CREATE TABLE code_pieces (
	workspace_id INTEGER NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
	id           TEXT NOT NULL,
	PRIMARY KEY (workspace_id, id)
) WITHOUT ROWID;
`,
}
