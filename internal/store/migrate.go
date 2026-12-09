package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations run in order; PRAGMA user_version marks the ones already applied.
// Never modify an existing entry, only append new ones.
var migrations = []string{
	// 1: base schema
	`
CREATE TABLE devices (
	id           INTEGER PRIMARY KEY,
	name         TEXT    NOT NULL,
	os           TEXT    NOT NULL DEFAULT '',
	arch         TEXT    NOT NULL DEFAULT '',
	token_hash   TEXT    NOT NULL UNIQUE,
	created_at   INTEGER NOT NULL,
	last_seen_at INTEGER,
	revoked_at   INTEGER
);
CREATE UNIQUE INDEX devices_active_name ON devices(name) WHERE revoked_at IS NULL;

CREATE TABLE projects (
	id           INTEGER PRIMARY KEY,
	key          TEXT    NOT NULL UNIQUE,
	display_name TEXT    NOT NULL,
	remote_url   TEXT    NOT NULL DEFAULT '',
	is_github    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE handoffs (
	seq                INTEGER PRIMARY KEY,
	id                 TEXT    NOT NULL UNIQUE,
	session_id         TEXT    NOT NULL,
	project_id         INTEGER NOT NULL REFERENCES projects(id),
	device_id          INTEGER NOT NULL REFERENCES devices(id),
	created_at         INTEGER NOT NULL,
	session_last_ts    INTEGER,
	cwd                TEXT    NOT NULL,
	os                 TEXT    NOT NULL DEFAULT '',
	git_branch         TEXT    NOT NULL DEFAULT '',
	git_commit         TEXT    NOT NULL DEFAULT '',
	git_dirty          INTEGER NOT NULL DEFAULT 0,
	git_ahead          INTEGER NOT NULL DEFAULT 0,
	git_behind         INTEGER NOT NULL DEFAULT 0,
	git_json           TEXT    NOT NULL DEFAULT '{}',
	has_patch          INTEGER NOT NULL DEFAULT 0,
	has_history        INTEGER NOT NULL DEFAULT 0,
	title              TEXT    NOT NULL DEFAULT '',
	first_prompt       TEXT    NOT NULL DEFAULT '',
	last_user_msg      TEXT    NOT NULL DEFAULT '',
	last_assistant_msg TEXT    NOT NULL DEFAULT '',
	msg_count          INTEGER NOT NULL DEFAULT 0,
	claude_version     TEXT    NOT NULL DEFAULT '',
	note               TEXT    NOT NULL DEFAULT '',
	blob_sha256        TEXT    NOT NULL,
	blob_size          INTEGER NOT NULL,
	blob_deleted_at    INTEGER,
	status             TEXT    NOT NULL CHECK (status IN ('waiting','picked','superseded','archived'))
);
CREATE INDEX handoffs_created ON handoffs(created_at DESC, seq DESC);
CREATE INDEX handoffs_session ON handoffs(session_id);
CREATE INDEX handoffs_project ON handoffs(project_id, created_at DESC);
CREATE INDEX handoffs_device  ON handoffs(device_id, created_at DESC);
CREATE INDEX handoffs_status  ON handoffs(status, created_at DESC);
CREATE INDEX handoffs_blob    ON handoffs(blob_sha256);

CREATE TABLE warnings (
	handoff_seq INTEGER NOT NULL REFERENCES handoffs(seq) ON DELETE CASCADE,
	code        TEXT    NOT NULL,
	message     TEXT    NOT NULL,
	hint        TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (handoff_seq, code)
);
CREATE INDEX warnings_code ON warnings(code, handoff_seq);

CREATE TABLE pickups (
	id          INTEGER PRIMARY KEY,
	handoff_seq INTEGER NOT NULL REFERENCES handoffs(seq) ON DELETE CASCADE,
	device_id   INTEGER NOT NULL REFERENCES devices(id),
	picked_at   INTEGER NOT NULL,
	target_cwd  TEXT    NOT NULL
);
CREATE INDEX pickups_handoff ON pickups(handoff_seq, picked_at);

-- rowid = handoffs.seq; remove_diacritics: "fuggveny" also finds "függvény".
CREATE VIRTUAL TABLE handoffs_fts USING fts5(
	title, first_prompt, last_user_msg, last_assistant_msg, note, project, branch, device,
	tokenize = 'unicode61 remove_diacritics 2'
);
`,
	// 2: preview of the last messages; computed at upload, because unpacking a large bundle
	// takes seconds on the Pi.
	`ALTER TABLE handoffs ADD COLUMN preview_json TEXT;`,
	// 3: model context size at the last reply (0 = unknown, e.g. handoffs from before this column).
	`ALTER TABLE handoffs ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;`,
	// 4: the self-enrollment window: a single row, shared between the server process and `claudeoffd enroll`.
	`CREATE TABLE enroll_window (
	id         INTEGER PRIMARY KEY CHECK (id = 1),
	expires_at INTEGER NOT NULL,
	remaining  INTEGER NOT NULL
);`,
	// 5: key/value settings (TOTP secret, dashboard password hash) and dashboard login sessions.
	`CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE web_sessions (
	token_hash TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);`,
	// 6: the CLI version each machine last reported (shown on the Machines page).
	`ALTER TABLE devices ADD COLUMN client_version TEXT NOT NULL DEFAULT '';`,
	// 7: the pairing code an admin creates on the dashboard to add one machine (single row).
	`CREATE TABLE pairing (
	id         INTEGER PRIMARY KEY CHECK (id = 1),
	code       TEXT    NOT NULL,
	expires_at INTEGER NOT NULL,
	remaining  INTEGER NOT NULL
);`,
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("the database is newer (%d) than this program supports (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}
