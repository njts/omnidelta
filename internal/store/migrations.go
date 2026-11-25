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
}
