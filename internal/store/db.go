package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const currentSchemaVersion = 4

// Store owns the local SQLite message cache database.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the local cache SQLite database in WAL mode and runs migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create cache dir: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply cache pragma %q: %w", p, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version >= currentSchemaVersion {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if version < 1 {
		if _, err := tx.ExecContext(ctx, schemaV1); err != nil {
			return fmt.Errorf("apply schema v1: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, schemaV2); err != nil {
			return fmt.Errorf("apply schema v2: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.ExecContext(ctx, schemaV3); err != nil {
			return fmt.Errorf("apply schema v3: %w", err)
		}
	}
	if version < 4 {
		if _, err := tx.ExecContext(ctx, schemaV4); err != nil {
			return fmt.Errorf("apply schema v4: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d;", currentSchemaVersion)); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// Clear removes all cached chats, messages, contacts, and media records (e.g. on logout).
func (s *Store) Clear(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin clear tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, tbl := range []string{"reactions", "media", "messages", "chats", "contacts", "local_overrides"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
			return fmt.Errorf("clear %s: %w", tbl, err)
		}
	}
	return tx.Commit()
}

// Close flushes WAL writes and closes the database cleanly.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
	return s.db.Close()
}

const schemaV1 = `
CREATE TABLE IF NOT EXISTS chats (
	id                   TEXT PRIMARY KEY,
	name                 TEXT NOT NULL DEFAULT '',
	is_group             INTEGER NOT NULL DEFAULT 0,
	unread_count         INTEGER NOT NULL DEFAULT 0,
	last_message_id      TEXT NOT NULL DEFAULT '',
	last_message_preview TEXT NOT NULL DEFAULT '',
	last_message_ts      INTEGER NOT NULL DEFAULT 0,
	archived             INTEGER NOT NULL DEFAULT 0,
	pinned               INTEGER NOT NULL DEFAULT 0,
	mute_until           INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_chats_order
	ON chats (pinned DESC, last_message_ts DESC, id DESC);

CREATE TABLE IF NOT EXISTS messages (
	id               TEXT NOT NULL,
	chat_id          TEXT NOT NULL,
	sender_jid       TEXT NOT NULL DEFAULT '',
	from_me          INTEGER NOT NULL DEFAULT 0,
	timestamp        INTEGER NOT NULL,
	msg_type         TEXT NOT NULL DEFAULT 'text',
	body             TEXT NOT NULL DEFAULT '',
	reply_to_id      TEXT NOT NULL DEFAULT '',
	reply_to_sender  TEXT NOT NULL DEFAULT '',
	reply_to_preview TEXT NOT NULL DEFAULT '',
	status           TEXT NOT NULL DEFAULT '',
	edited           INTEGER NOT NULL DEFAULT 0,
	deleted          INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat_id, id)
);

CREATE INDEX IF NOT EXISTS idx_messages_chat_ts
	ON messages (chat_id, timestamp DESC, id DESC);

CREATE TABLE IF NOT EXISTS contacts (
	jid        TEXT PRIMARY KEY,
	push_name  TEXT NOT NULL DEFAULT '',
	full_name  TEXT NOT NULL DEFAULT '',
	online     INTEGER NOT NULL DEFAULT 0,
	last_seen  INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS media (
	message_id TEXT NOT NULL,
	chat_id    TEXT NOT NULL,
	path       TEXT NOT NULL DEFAULT '',
	mime       TEXT NOT NULL DEFAULT '',
	size       INTEGER NOT NULL DEFAULT 0,
	status     TEXT NOT NULL DEFAULT 'pending',
	PRIMARY KEY (chat_id, message_id)
);
`

const schemaV2 = `
ALTER TABLE media ADD COLUMN direct_path     TEXT NOT NULL DEFAULT '';
ALTER TABLE media ADD COLUMN media_url       TEXT NOT NULL DEFAULT '';
ALTER TABLE media ADD COLUMN media_key       BLOB;
ALTER TABLE media ADD COLUMN file_enc_sha256 BLOB;
ALTER TABLE media ADD COLUMN file_sha256     BLOB;
ALTER TABLE media ADD COLUMN file_name       TEXT NOT NULL DEFAULT '';
ALTER TABLE media ADD COLUMN duration        INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN width           INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN height          INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN is_ptt          INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN is_animated     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN thumb_path      TEXT NOT NULL DEFAULT '';
ALTER TABLE media ADD COLUMN last_accessed   INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_media_lru
	ON media (status, last_accessed ASC);
`

const schemaV3 = `
CREATE TABLE IF NOT EXISTS reactions (
	chat_id    TEXT NOT NULL,
	message_id TEXT NOT NULL,
	sender_jid TEXT NOT NULL,
	emoji      TEXT NOT NULL,
	timestamp  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat_id, message_id, sender_jid)
);

CREATE INDEX IF NOT EXISTS idx_reactions_msg
	ON reactions (chat_id, message_id);

CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
	body,
	content='messages',
	content_rowid='rowid',
	tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
	INSERT INTO messages_fts(rowid, body) VALUES (new.rowid, new.body);
END;

CREATE TRIGGER IF NOT EXISTS messages_ad AFTER DELETE ON messages BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, body) VALUES('delete', old.rowid, old.body);
END;

CREATE TRIGGER IF NOT EXISTS messages_au AFTER UPDATE OF body ON messages BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, body) VALUES('delete', old.rowid, old.body);
	INSERT INTO messages_fts(rowid, body) VALUES (new.rowid, new.body);
END;

INSERT INTO messages_fts(messages_fts) VALUES('rebuild');
`

const schemaV4 = `
ALTER TABLE chats ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS local_overrides (
	jid         TEXT PRIMARY KEY,
	custom_name TEXT NOT NULL DEFAULT '',
	avatar_path TEXT NOT NULL DEFAULT '',
	updated_at  INTEGER NOT NULL DEFAULT 0
);
`
