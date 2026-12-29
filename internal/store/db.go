package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const currentSchemaVersion = 10

// Store owns the local SQLite message cache database.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the local cache SQLite database in WAL mode and runs migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create cache dir: %w", err)
	}

	dsn := dbPath + "?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL;"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply cache pragma journal_mode=WAL: %w", err)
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

	if version < 5 {
		if _, err := tx.ExecContext(ctx, "CREATE TABLE favorite_stickers (id TEXT PRIMARY KEY, payload BLOB NOT NULL)"); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err := tx.ExecContext(ctx, schemaV6); err != nil {
			return fmt.Errorf("apply schema v6: %w", err)
		}
	}
	if version < 7 {
		if _, err := tx.ExecContext(ctx, schemaV7); err != nil {
			return fmt.Errorf("apply schema v7: %w", err)
		}
	}
	if version < 8 {
		if _, err := tx.ExecContext(ctx, "CREATE TABLE own_stickers (id TEXT PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
			return fmt.Errorf("apply schema v8: %w", err)
		}
	}
	if version < 9 {
		if _, err := tx.ExecContext(ctx, schemaV9); err != nil {
			return fmt.Errorf("apply schema v9: %w", err)
		}
	}
	if version < 10 {
		if _, err := tx.ExecContext(ctx, schemaV10); err != nil {
			return fmt.Errorf("apply schema v10: %w", err)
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

// Clear removes all cached chats, messages, contacts, and media records (e.g. on logout) and
// rebuilds the database file so the deleted text can't be recovered from its free pages.
func (s *Store) Clear(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, "PRAGMA secure_delete=ON;"); err != nil {
		return fmt.Errorf("enable secure delete: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin clear tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, tbl := range []string{"chat_timers", "removed_messages", "recent_stickers", "own_stickers", "favorite_stickers", "reactions", "message_receipts", "link_previews", "media", "messages", "chats", "contacts", "local_overrides"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+tbl); err != nil {
			return fmt.Errorf("clear %s: %w", tbl, err)
		}
	}
	// The search index keeps words of deleted rows until it is rebuilt.
	if _, err := tx.ExecContext(ctx, "INSERT INTO messages_fts(messages_fts) VALUES('rebuild');"); err != nil {
		return fmt.Errorf("clear search index: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit clear: %w", err)
	}
	// VACUUM may renumber message rowids, which the search index refers to. Both are empty here.
	if _, err := s.db.ExecContext(ctx, "VACUUM;"); err != nil {
		return fmt.Errorf("compact cleared cache: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);"); err != nil {
		return fmt.Errorf("truncate cleared cache log: %w", err)
	}
	return nil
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

const schemaV6 = `
CREATE INDEX IF NOT EXISTS idx_media_sha256
	ON media (file_sha256) WHERE status = 'ready' AND path <> '';
`

const schemaV7 = `
CREATE TABLE IF NOT EXISTS link_previews (
	url         TEXT PRIMARY KEY,
	domain      TEXT NOT NULL DEFAULT '',
	title       TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	site_name   TEXT NOT NULL DEFAULT '',
	image_url   TEXT NOT NULL DEFAULT '',
	image_path  TEXT NOT NULL DEFAULT '',
	fetched_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS message_receipts (
	chat_id      TEXT NOT NULL,
	message_id   TEXT NOT NULL,
	user_jid     TEXT NOT NULL,
	delivered_at INTEGER NOT NULL DEFAULT 0,
	read_at      INTEGER NOT NULL DEFAULT 0,
	played_at    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (chat_id, message_id, user_jid)
);

CREATE INDEX IF NOT EXISTS idx_message_receipts_msg
	ON message_receipts (chat_id, message_id);
`

func (s *Store) SetFavoriteSticker(ctx context.Context, id string, data []byte) error {
	if data == nil {
		_, err := s.db.ExecContext(ctx, "DELETE FROM favorite_stickers WHERE id=?", id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO favorite_stickers VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload", id, data)
	return err
}
func (s *Store) FavoriteSticker(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT payload FROM favorite_stickers WHERE id=?", id).Scan(&data)
	return data, err
}
func (s *Store) FavoriteStickerIDs(ctx context.Context) ([]string, error) {
	return s.stickerIDs(ctx, "SELECT id FROM favorite_stickers ORDER BY rowid DESC")
}

// SetRecentSticker inserts, updates, or (when data == nil) removes a synced recent sticker.
func (s *Store) SetRecentSticker(ctx context.Context, id string, data []byte, lastSentTS int64) error {
	if data == nil {
		_, err := s.db.ExecContext(ctx, "DELETE FROM recent_stickers WHERE id=?", id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO recent_stickers (id, payload, last_sent_ts) VALUES (?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	payload = excluded.payload,
	last_sent_ts = MAX(recent_stickers.last_sent_ts, excluded.last_sent_ts);
`, id, data, lastSentTS)
	return err
}

func (s *Store) RecentSticker(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT payload FROM recent_stickers WHERE id=?", id).Scan(&data)
	return data, err
}

func (s *Store) UpdateRecentPayload(ctx context.Context, id string, payload []byte) error {
	_, err := s.db.ExecContext(ctx, "UPDATE recent_stickers SET payload=? WHERE id=?", payload, id)
	return err
}

// RecentStickerIDs returns synced recent sticker IDs ordered most recently sent first.
func (s *Store) RecentStickerIDs(ctx context.Context) ([]string, error) {
	return s.stickerIDs(ctx, "SELECT id FROM recent_stickers ORDER BY last_sent_ts DESC, rowid DESC")
}

// RecentChatStickerRef identifies a sticker message from local chat history.
type RecentChatStickerRef struct {
	ChatID     string
	MessageID  string
	FileSHA256 []byte
}

// RecentChatStickers returns the most recent distinct stickers seen in local chat messages.
func (s *Store) RecentChatStickers(ctx context.Context, limit int) ([]RecentChatStickerRef, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT m.chat_id, m.id, md.file_sha256
FROM messages m
JOIN media md ON md.chat_id = m.chat_id AND md.message_id = m.id
WHERE m.msg_type = 'sticker' AND m.deleted = 0
  AND (m.expires_at = 0 OR m.expires_at > CAST(strftime('%s', 'now') AS INTEGER))
ORDER BY m.timestamp DESC, m.rowid DESC
LIMIT ?;
`, limit*3)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool, limit)
	out := make([]RecentChatStickerRef, 0, limit)
	for rows.Next() {
		var r RecentChatStickerRef
		if err := rows.Scan(&r.ChatID, &r.MessageID, &r.FileSHA256); err != nil {
			return nil, err
		}
		key := hex.EncodeToString(r.FileSHA256)
		if key == "" {
			key = r.ChatID + ":" + r.MessageID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// SaveOwnSticker keeps a sticker made in the app and returns its ID. Saving the same image twice keeps one copy.
func (s *Store) SaveOwnSticker(ctx context.Context, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	_, err := s.db.ExecContext(ctx, "INSERT INTO own_stickers VALUES (?,?) ON CONFLICT(id) DO NOTHING", id, data)
	return id, err
}

// OwnSticker returns the WebP data of a sticker made in the app.
func (s *Store) OwnSticker(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT data FROM own_stickers WHERE id=?", id).Scan(&data)
	return data, err
}

// OwnStickerIDs lists the stickers made in the app, newest first.
func (s *Store) OwnStickerIDs(ctx context.Context) ([]string, error) {
	return s.stickerIDs(ctx, "SELECT id FROM own_stickers ORDER BY rowid DESC")
}

// DeleteOwnSticker removes a sticker made in the app. Messages already sent with it are unaffected.
func (s *Store) DeleteOwnSticker(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM own_stickers WHERE id=?", id)
	return err
}

func (s *Store) stickerIDs(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

const schemaV9 = `
ALTER TABLE chats ADD COLUMN read_through INTEGER NOT NULL DEFAULT 0;
UPDATE chats SET read_through=last_message_ts WHERE unread_count=0;
ALTER TABLE messages ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0;
CREATE INDEX messages_expiry ON messages(expires_at) WHERE expires_at > 0;
CREATE INDEX messages_quotes ON messages(chat_id,reply_to_id) WHERE reply_to_id != '';
CREATE TABLE chat_timers(chat_id TEXT PRIMARY KEY, seconds INTEGER NOT NULL, changed INTEGER NOT NULL);
CREATE TABLE removed_messages(chat_id TEXT NOT NULL, id TEXT NOT NULL, PRIMARY KEY(chat_id,id));
CREATE TABLE account_state(singleton INTEGER PRIMARY KEY CHECK(singleton=1), owner TEXT NOT NULL, clearing INTEGER NOT NULL);
INSERT INTO account_state VALUES(1,'',0);
UPDATE messages SET reply_to_id='',reply_to_sender='',reply_to_preview='' WHERE deleted=1;
UPDATE chats SET last_message_preview='This message was deleted' WHERE EXISTS
 (SELECT 1 FROM messages WHERE chat_id=chats.id AND id=chats.last_message_id AND deleted=1);
CREATE TRIGGER prevent_reimport BEFORE INSERT ON messages WHEN EXISTS
 (SELECT 1 FROM removed_messages WHERE chat_id=new.chat_id AND id=new.id)
 BEGIN SELECT RAISE(IGNORE); END;
CREATE TRIGGER prevent_removed_reactions BEFORE INSERT ON reactions WHEN EXISTS
 (SELECT 1 FROM removed_messages WHERE chat_id=new.chat_id AND id=new.message_id)
 BEGIN SELECT RAISE(IGNORE); END;
CREATE TRIGGER prevent_deleted_media BEFORE INSERT ON media WHEN EXISTS
 (SELECT 1 FROM removed_messages WHERE chat_id=new.chat_id AND id=new.message_id)
 OR EXISTS (SELECT 1 FROM messages WHERE chat_id=new.chat_id AND id=new.message_id AND deleted=1)
 BEGIN SELECT RAISE(IGNORE); END;
CREATE TRIGGER redact_quotes AFTER INSERT ON removed_messages BEGIN
 UPDATE messages SET reply_to_id='',reply_to_sender='',reply_to_preview='' WHERE chat_id=new.chat_id AND reply_to_id=new.id;
END;
CREATE TRIGGER redact_revoked AFTER UPDATE OF deleted ON messages WHEN new.deleted=1 BEGIN
 UPDATE messages SET reply_to_id='',reply_to_sender='',reply_to_preview='' WHERE chat_id=new.chat_id AND (id=new.id OR reply_to_id=new.id);
 DELETE FROM media WHERE chat_id=new.chat_id AND message_id=new.id;
 DELETE FROM reactions WHERE chat_id=new.chat_id AND message_id=new.id;
 DELETE FROM message_receipts WHERE chat_id=new.chat_id AND message_id=new.id;
END;
CREATE TRIGGER prevent_quote_update AFTER UPDATE OF reply_to_id ON messages WHEN new.reply_to_id!='' AND
 (new.deleted=1 OR EXISTS(SELECT 1 FROM removed_messages WHERE chat_id=new.chat_id AND id=new.reply_to_id)
 OR EXISTS(SELECT 1 FROM messages WHERE chat_id=new.chat_id AND id=new.reply_to_id AND deleted=1))
 BEGIN UPDATE messages SET reply_to_id='',reply_to_sender='',reply_to_preview='' WHERE rowid=new.rowid; END;
CREATE TRIGGER prevent_quote_replay AFTER INSERT ON messages WHEN new.reply_to_id!='' AND
 (new.deleted=1 OR EXISTS(SELECT 1 FROM removed_messages WHERE chat_id=new.chat_id AND id=new.reply_to_id)
 OR EXISTS(SELECT 1 FROM messages WHERE chat_id=new.chat_id AND id=new.reply_to_id AND deleted=1))
 BEGIN UPDATE messages SET reply_to_id='',reply_to_sender='',reply_to_preview='' WHERE rowid=new.rowid; END;
`

const schemaV10 = `
CREATE TABLE IF NOT EXISTS recent_stickers (
	id           TEXT PRIMARY KEY,
	payload      BLOB NOT NULL,
	last_sent_ts INTEGER NOT NULL DEFAULT 0
);
`
