package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// AdjacentMedia seeks from the current item, including when it predates the loaded chat page.
func (s *Store) AdjacentMedia(ctx context.Context, chatID, messageID string, newer bool) (*Message, error) {
	op, order := "<", "DESC"
	if newer {
		op, order = ">", "ASC"
	}
	var id string
	err := s.db.QueryRowContext(ctx, `
SELECT m.id FROM messages m
JOIN media md ON md.chat_id=m.chat_id AND md.message_id=m.id
WHERE m.chat_id=? AND m.deleted=0 AND m.msg_type IN ('image','video')
 AND (m.expires_at=0 OR m.expires_at>?)
 AND (m.timestamp,m.rowid) `+op+` (SELECT timestamp,rowid FROM messages WHERE chat_id=? AND id=?)
ORDER BY m.timestamp `+order+`,m.rowid `+order+` LIMIT 1`,
		chatID, time.Now().Unix(), chatID, messageID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetMessage(ctx, chatID, id)
}

// MediaWithType bundles a MediaRecord with its parent message type (image, video, audio, document, sticker).
type MediaWithType struct {
	Record  MediaRecord
	MsgType string
}

// GetMedia loads a media record and its parent message type, or nil if not found.
func (s *Store) GetMedia(ctx context.Context, chatID, messageID string) (*MediaWithType, error) {
	var (
		out     MediaWithType
		isPTT   int
		isAnim  int
		msgType sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
SELECT
	md.message_id, md.chat_id, md.path, md.thumb_path, md.mime, md.size, md.status,
	md.direct_path, md.media_url, md.media_key, md.file_enc_sha256, md.file_sha256,
	md.file_name, md.duration, md.width, md.height, md.is_ptt, md.is_animated, md.last_accessed,
	m.msg_type
FROM media md
LEFT JOIN messages m ON m.chat_id = md.chat_id AND m.id = md.message_id
WHERE md.chat_id = ? AND md.message_id = ?;
`, chatID, messageID).Scan(
		&out.Record.MessageID, &out.Record.ChatID, &out.Record.Path, &out.Record.ThumbPath,
		&out.Record.Mime, &out.Record.Size, &out.Record.Status,
		&out.Record.DirectPath, &out.Record.MediaURL, &out.Record.MediaKey,
		&out.Record.FileEncSHA256, &out.Record.FileSHA256,
		&out.Record.FileName, &out.Record.Duration, &out.Record.Width, &out.Record.Height,
		&isPTT, &isAnim, &out.Record.LastAccessed, &msgType,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get media: %w", err)
	}
	out.Record.IsPTT = isPTT != 0
	out.Record.IsAnimated = isAnim != 0
	out.MsgType = msgType.String
	return &out, nil
}

// UpdateMediaState updates the local file path, size, status, and last_accessed timestamp.
func (s *Store) UpdateMediaState(ctx context.Context, chatID, messageID, path string, size int64, status string) error {
	now := time.Now().Unix()
	result, err := s.db.ExecContext(ctx, `
UPDATE media
SET path = CASE WHEN ? != '' THEN ? ELSE path END,
    size = CASE WHEN ? > 0 THEN ? ELSE size END,
    status = ?,
    last_accessed = ?
WHERE chat_id = ? AND message_id = ?;
`, path, path, size, size, status, now, chatID, messageID)
	if err != nil {
		return fmt.Errorf("update media state: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// TouchMedia bumps last_accessed for LRU cache accounting.
func (s *Store) TouchMedia(ctx context.Context, chatID, messageID string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE media SET last_accessed = ? WHERE chat_id = ? AND message_id = ?;
`, time.Now().Unix(), chatID, messageID)
	if err != nil {
		return fmt.Errorf("touch media: %w", err)
	}
	return nil
}

// ListReadyMediaLRU returns ready media records ordered oldest-accessed first for LRU eviction.
func (s *Store) ListReadyMediaLRU(ctx context.Context) ([]MediaRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT message_id, chat_id, path, size, last_accessed
FROM media
WHERE status = 'ready' AND path != ''
ORDER BY last_accessed ASC;
`)
	if err != nil {
		return nil, fmt.Errorf("list ready media lru: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []MediaRecord
	for rows.Next() {
		var r MediaRecord
		if err := rows.Scan(&r.MessageID, &r.ChatID, &r.Path, &r.Size, &r.LastAccessed); err != nil {
			return nil, fmt.Errorf("scan ready media: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkMediaEvicted clears the local file path and resets status to pending so it can be re-downloaded later.
func (s *Store) MarkMediaEvicted(ctx context.Context, chatID, messageID string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE media SET path = '', status = 'pending', last_accessed = 0
WHERE chat_id = ? AND message_id = ?;
`, chatID, messageID)
	if err != nil {
		return fmt.Errorf("mark media evicted: %w", err)
	}
	return nil
}

// ResetInterruptedDownloads makes downloads that were cut off by an app exit available again.
func (s *Store) ResetInterruptedDownloads(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE media SET status = 'pending' WHERE status = 'downloading';"); err != nil {
		return fmt.Errorf("reset interrupted downloads: %w", err)
	}
	return nil
}

// ClearThumbPaths forgets thumbnails that were removed from disk.
func (s *Store) ClearThumbPaths(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	list, err := json.Marshal(paths)
	if err != nil {
		return fmt.Errorf("encode thumb paths: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE media SET thumb_path = '' WHERE thumb_path IN (SELECT value FROM json_each(?));", string(list)); err != nil {
		return fmt.Errorf("clear thumb paths: %w", err)
	}
	return nil
}

// CachedMediaPaths returns local copies of the same decrypted attachment.
func (s *Store) CachedMediaPaths(ctx context.Context, hash []byte) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT path FROM media WHERE file_sha256=? AND status='ready' AND path<>''", hash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

func (s *Store) UpdateFavoritePayload(ctx context.Context, id string, payload []byte) error {
	_, err := s.db.ExecContext(ctx, "UPDATE favorite_stickers SET payload=? WHERE id=?", payload, id)
	return err
}
