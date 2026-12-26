package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// UpsertMessage inserts or updates a single live message, optional media row, and parent chat metadata.
func (s *Store) UpsertMessage(ctx context.Context, msg Message, media *MediaRecord, isGroup bool, preview string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if suppressed, err := isRemoved(ctx, tx, msg.ChatID, msg.ID); err != nil || suppressed {
		return err
	}
	inserted, err := upsertMessageTx(ctx, tx, msg)
	if err != nil {
		return err
	}
	if media != nil {
		if err := upsertMediaTx(ctx, tx, *media); err != nil {
			return err
		}
	}

	unreadInc := 0
	if inserted && !msg.FromMe {
		unreadInc = 1
	}

	isEdit := msg.Edited || !inserted
	const chatSQL = `
INSERT INTO chats (id, is_group, unread_count, last_message_id, last_message_preview, last_message_ts, hidden)
VALUES (?, ?, ?, ?, ?, ?, 0)
ON CONFLICT(id) DO UPDATE SET
	is_group = CASE WHEN excluded.is_group = 1 THEN 1 ELSE chats.is_group END,
	unread_count = chats.unread_count + ?,
	last_message_id = CASE WHEN ? = 0 AND excluded.last_message_ts >= chats.last_message_ts THEN excluded.last_message_id ELSE chats.last_message_id END,
	last_message_preview = CASE WHEN (? = 0 AND excluded.last_message_ts >= chats.last_message_ts) OR chats.last_message_id = excluded.last_message_id THEN excluded.last_message_preview ELSE chats.last_message_preview END,
	last_message_ts = CASE WHEN ? = 0 THEN MAX(chats.last_message_ts, excluded.last_message_ts) ELSE chats.last_message_ts END,
	hidden = CASE WHEN ? = 1 THEN 0 ELSE chats.hidden END;
`
	if _, err := tx.ExecContext(
		ctx, chatSQL,
		msg.ChatID, boolToInt(isGroup), unreadInc, msg.ID, preview, msg.Timestamp,
		unreadInc, boolToInt(isEdit), boolToInt(isEdit), boolToInt(isEdit), boolToInt(inserted),
	); err != nil {
		return fmt.Errorf("upsert chat for message: %w", err)
	}

	if err := repairSummary(ctx, tx, msg.ChatID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpsertHistoryBatch persists a history sync chunk inside a single transaction using prepared statements.
func (s *Store) UpsertHistoryBatch(
	ctx context.Context,
	chats []Chat,
	messages []Message,
	contacts []Contact,
	media []MediaRecord,
) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin history batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(contacts) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
INSERT INTO contacts (jid, push_name, full_name, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	push_name = CASE WHEN excluded.push_name != '' THEN excluded.push_name ELSE contacts.push_name END,
	full_name = CASE WHEN excluded.full_name != '' THEN excluded.full_name ELSE contacts.full_name END,
	updated_at = excluded.updated_at;
`)
		if err != nil {
			return fmt.Errorf("prepare contact batch: %w", err)
		}
		now := time.Now().Unix()
		for _, c := range contacts {
			if c.JID == "" {
				continue
			}
			if _, err := stmt.ExecContext(ctx, c.JID, c.PushName, c.FullName, now); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("exec contact batch: %w", err)
			}
		}
		_ = stmt.Close()
	}

	if len(chats) > 0 {
		stmt, err := tx.PrepareContext(ctx, `
INSERT INTO chats (id, name, is_group, unread_count, last_message_id, last_message_preview, last_message_ts, archived, pinned, mute_until)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
	is_group = CASE WHEN excluded.is_group = 1 THEN 1 ELSE chats.is_group END,
	unread_count = CASE WHEN chats.unread_count = 0 AND excluded.unread_count > 0 AND excluded.last_message_ts > chats.read_through AND excluded.last_message_ts >= chats.last_message_ts THEN excluded.unread_count ELSE chats.unread_count END,
	last_message_id = CASE WHEN excluded.last_message_id != '' AND excluded.last_message_ts >= chats.last_message_ts THEN excluded.last_message_id ELSE chats.last_message_id END,
	last_message_preview = CASE WHEN excluded.last_message_id != '' AND excluded.last_message_ts >= chats.last_message_ts AND excluded.last_message_preview != '' THEN excluded.last_message_preview ELSE chats.last_message_preview END,
	last_message_ts = CASE WHEN excluded.last_message_id != '' OR chats.last_message_id = '' THEN MAX(chats.last_message_ts, excluded.last_message_ts) ELSE chats.last_message_ts END,
	archived = CASE WHEN chats.last_message_ts = 0 THEN excluded.archived ELSE MAX(chats.archived, excluded.archived) END,
	pinned = CASE WHEN chats.last_message_ts = 0 OR chats.pinned = 0 THEN excluded.pinned ELSE chats.pinned END,
	mute_until = CASE WHEN chats.last_message_ts = 0 OR chats.mute_until = 0 THEN excluded.mute_until ELSE chats.mute_until END;
`)
		if err != nil {
			return fmt.Errorf("prepare chat batch: %w", err)
		}
		for _, ch := range chats {
			if ch.ID == "" {
				continue
			}
			if gone, err := isRemoved(ctx, tx, ch.ID, ch.LastMessageID); err != nil {
				return err
			} else if gone {
				ch.LastMessageID = ""
				ch.LastMessagePreview = ""
				ch.LastMessageTS = 0
				ch.UnreadCount = 0
			}
			if _, err := stmt.ExecContext(
				ctx, ch.ID, ch.Name, boolToInt(ch.IsGroup), ch.UnreadCount,
				ch.LastMessageID, ch.LastMessagePreview, ch.LastMessageTS,
				boolToInt(ch.Archived), ch.Pinned, ch.MuteUntil,
			); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("exec chat batch: %w", err)
			}
		}
		_ = stmt.Close()
	}

	if len(messages) > 0 {
		stmt, err := tx.PrepareContext(ctx, messageUpsertSQL)
		if err != nil {
			return fmt.Errorf("prepare message batch: %w", err)
		}
		for _, m := range messages {
			if m.ID == "" || m.ChatID == "" {
				continue
			}
			if _, err := stmt.ExecContext(
				ctx, m.ID, m.ChatID, m.SenderJID, boolToInt(m.FromMe), m.Timestamp,
				m.Type, m.Body, m.ReplyToID, m.ReplyToSender, m.ReplyToPreview,
				m.Status, boolToInt(m.Edited), boolToInt(m.Deleted), m.ExpiresAt,
			); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("exec message batch: %w", err)
			}
		}
		_ = stmt.Close()
	}

	if len(media) > 0 {
		stmt, err := tx.PrepareContext(ctx, mediaUpsertSQL)
		if err != nil {
			return fmt.Errorf("prepare media batch: %w", err)
		}
		for _, md := range media {
			if md.MessageID == "" || md.ChatID == "" {
				continue
			}
			if _, err := stmt.ExecContext(ctx, mediaUpsertArgs(md)...); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("exec media batch: %w", err)
			}
		}
		_ = stmt.Close()
	}

	for _, ch := range chats {
		if err := repairSummary(ctx, tx, ch.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateReceipts upgrades delivery/read status for matching messages without downgrading.
func (s *Store) UpdateReceipts(ctx context.Context, chatID string, messageIDs []string, status string) error {
	if len(messageIDs) == 0 || status == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin receipt tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Never downgrade: '' < 'sent' < 'delivered' < 'read' < 'played'
	stmt, err := tx.PrepareContext(ctx, `
UPDATE messages
SET status = ?
WHERE chat_id = ? AND id = ? AND from_me = 1 AND (
	CASE status
		WHEN 'played' THEN 4
		WHEN 'read' THEN 3
		WHEN 'delivered' THEN 2
		WHEN 'sent' THEN 1
		ELSE 0
	END
) < (
	CASE ?
		WHEN 'played' THEN 4
		WHEN 'read' THEN 3
		WHEN 'delivered' THEN 2
		WHEN 'sent' THEN 1
		ELSE 0
	END
);
`)
	if err != nil {
		return fmt.Errorf("prepare receipt update: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, id := range messageIDs {
		if _, err := stmt.ExecContext(ctx, status, chatID, id, status); err != nil {
			return fmt.Errorf("update receipt: %w", err)
		}
	}
	return tx.Commit()
}

// MarkChatRead resets the unread counter for a chat.
func (s *Store) MarkChatRead(ctx context.Context, chatID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE chats SET unread_count = 0,read_through=MAX(read_through,last_message_ts) WHERE id = ?;", chatID)
	if err != nil {
		return fmt.Errorf("mark chat read: %w", err)
	}
	return nil
}

// MarkChatUnread ensures a chat has at least 1 unread item when marked unread from another device.
func (s *Store) MarkChatUnread(ctx context.Context, chatID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE chats SET unread_count = MAX(unread_count, 1) WHERE id = ?;", chatID)
	if err != nil {
		return fmt.Errorf("mark chat unread: %w", err)
	}
	return nil
}

// UpdateMessageStatus updates the delivery status (and optional server timestamp) of a single message
// without downgrading higher delivery ranks ('sent' < 'delivered' < 'read' < 'played').
func (s *Store) UpdateMessageStatus(ctx context.Context, chatID, msgID, status string, serverTS int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message status tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if serverTS > 0 {
		if _, err := tx.ExecContext(ctx, `
UPDATE messages
SET status = CASE
	WHEN (CASE status WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
	   <= (CASE ? WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
	THEN ? ELSE status END,
	timestamp = ?
WHERE chat_id = ? AND id = ?;
`, status, status, serverTS, chatID, msgID); err != nil {
			return fmt.Errorf("update message status and ts: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE chats SET last_message_ts = ? WHERE id = ? AND last_message_id = ?;
`, serverTS, chatID, msgID); err != nil {
			return fmt.Errorf("update chat last_message_ts: %w", err)
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE messages
SET status = CASE
	WHEN (CASE status WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
	   <= (CASE ? WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
	THEN ? ELSE status END
WHERE chat_id = ? AND id = ?;
`, status, status, chatID, msgID); err != nil {
		return fmt.Errorf("update message status: %w", err)
	}
	return tx.Commit()
}

// UpdatePresence stores a contact's online status and last seen timestamp.
func (s *Store) UpdatePresence(ctx context.Context, jid string, online bool, lastSeen int64) error {
	if jid == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO contacts (jid, online, last_seen, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	online = excluded.online,
	last_seen = CASE WHEN excluded.last_seen > 0 THEN excluded.last_seen ELSE contacts.last_seen END,
	updated_at = excluded.updated_at;
`, jid, boolToInt(online), lastSeen, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("update presence: %w", err)
	}
	return nil
}

// UpdatePushName stores a contact's latest push name.
func (s *Store) UpdatePushName(ctx context.Context, jid, pushName string) error {
	if jid == "" || pushName == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO contacts (jid, push_name, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	push_name = excluded.push_name,
	updated_at = excluded.updated_at;
`, jid, pushName, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("update push name: %w", err)
	}
	return nil
}

// UpsertContacts batch-upserts contact names inside a single transaction.
func (s *Store) UpsertContacts(ctx context.Context, contacts []Contact) error {
	if len(contacts) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin contacts tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO contacts (jid, push_name, full_name, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	push_name = CASE WHEN excluded.push_name != '' THEN excluded.push_name ELSE contacts.push_name END,
	full_name = CASE WHEN excluded.full_name != '' THEN excluded.full_name ELSE contacts.full_name END,
	updated_at = excluded.updated_at;
`)
	if err != nil {
		return fmt.Errorf("prepare contacts upsert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	now := time.Now().Unix()
	for _, c := range contacts {
		if c.JID == "" || (c.PushName == "" && c.FullName == "") {
			continue
		}
		if _, err := stmt.ExecContext(ctx, c.JID, c.PushName, c.FullName, now); err != nil {
			return fmt.Errorf("exec contacts upsert: %w", err)
		}
	}
	return tx.Commit()
}

const messageUpsertSQL = `
INSERT INTO messages (
	id, chat_id, sender_jid, from_me, timestamp,
	msg_type, body, reply_to_id, reply_to_sender, reply_to_preview,
	status, edited, deleted, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(chat_id, id) DO UPDATE SET
	expires_at=CASE WHEN messages.expires_at=0 THEN excluded.expires_at WHEN excluded.expires_at=0 THEN messages.expires_at ELSE MIN(messages.expires_at,excluded.expires_at) END,
 body = CASE
 WHEN messages.deleted = 1 OR excluded.deleted = 1 THEN ''
		WHEN excluded.edited = 1 OR messages.body = '' THEN excluded.body
		ELSE messages.body
	END,
	timestamp = CASE
		WHEN messages.edited = 1 AND excluded.edited = 0 AND excluded.timestamp > 0 THEN MIN(messages.timestamp, excluded.timestamp)
		ELSE messages.timestamp
	END,
	reply_to_id = CASE WHEN messages.reply_to_id = '' AND excluded.reply_to_id != '' THEN excluded.reply_to_id ELSE messages.reply_to_id END,
	reply_to_sender = CASE WHEN messages.reply_to_id = '' AND excluded.reply_to_id != '' THEN excluded.reply_to_sender ELSE messages.reply_to_sender END,
	reply_to_preview = CASE WHEN messages.reply_to_id = '' AND excluded.reply_to_id != '' THEN excluded.reply_to_preview ELSE messages.reply_to_preview END,
	edited = MAX(messages.edited, excluded.edited),
	deleted = MAX(messages.deleted, excluded.deleted),
	status = CASE
		WHEN excluded.status != '' AND
			(CASE messages.status WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
			<= (CASE excluded.status WHEN 'played' THEN 4 WHEN 'read' THEN 3 WHEN 'delivered' THEN 2 WHEN 'sent' THEN 1 ELSE 0 END)
		THEN excluded.status ELSE messages.status END;
`

const mediaUpsertSQL = `
INSERT INTO media (
	message_id, chat_id, path, thumb_path, mime, size, status,
	direct_path, media_url, media_key, file_enc_sha256, file_sha256,
	file_name, duration, width, height, is_ptt, is_animated, last_accessed
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(chat_id, message_id) DO UPDATE SET
	path = CASE WHEN excluded.path != '' THEN excluded.path ELSE media.path END,
	thumb_path = CASE WHEN excluded.thumb_path != '' THEN excluded.thumb_path ELSE media.thumb_path END,
	mime = CASE WHEN excluded.mime != '' THEN excluded.mime ELSE media.mime END,
	size = CASE WHEN excluded.size > 0 THEN excluded.size ELSE media.size END,
	status = CASE WHEN media.status = 'ready' AND excluded.status = 'pending' THEN media.status WHEN excluded.status != '' THEN excluded.status ELSE media.status END,
	direct_path = CASE WHEN excluded.direct_path != '' THEN excluded.direct_path ELSE media.direct_path END,
	media_url = CASE WHEN excluded.media_url != '' THEN excluded.media_url ELSE media.media_url END,
	media_key = CASE WHEN excluded.media_key IS NOT NULL AND length(excluded.media_key) > 0 THEN excluded.media_key ELSE media.media_key END,
	file_enc_sha256 = CASE WHEN excluded.file_enc_sha256 IS NOT NULL AND length(excluded.file_enc_sha256) > 0 THEN excluded.file_enc_sha256 ELSE media.file_enc_sha256 END,
	file_sha256 = CASE WHEN excluded.file_sha256 IS NOT NULL AND length(excluded.file_sha256) > 0 THEN excluded.file_sha256 ELSE media.file_sha256 END,
	file_name = CASE WHEN excluded.file_name != '' THEN excluded.file_name ELSE media.file_name END,
	duration = CASE WHEN excluded.duration > 0 THEN excluded.duration ELSE media.duration END,
	width = CASE WHEN excluded.width > 0 THEN excluded.width ELSE media.width END,
	height = CASE WHEN excluded.height > 0 THEN excluded.height ELSE media.height END,
	is_ptt = MAX(media.is_ptt, excluded.is_ptt),
	is_animated = MAX(media.is_animated, excluded.is_animated),
	last_accessed = MAX(media.last_accessed, excluded.last_accessed);
`

func mediaUpsertArgs(md MediaRecord) []any {
	return []any{
		md.MessageID, md.ChatID, md.Path, md.ThumbPath, md.Mime, md.Size, md.Status,
		md.DirectPath, md.MediaURL, md.MediaKey, md.FileEncSHA256, md.FileSHA256,
		md.FileName, md.Duration, md.Width, md.Height,
		boolToInt(md.IsPTT), boolToInt(md.IsAnimated), md.LastAccessed,
	}
}

func upsertMessageTx(ctx context.Context, tx *sql.Tx, m Message) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM messages WHERE chat_id = ? AND id = ?", m.ChatID, m.ID).Scan(&exists)
	if err != nil && err != sql.ErrNoRows {
		return false, fmt.Errorf("check message exists: %w", err)
	}
	inserted := err == sql.ErrNoRows

	if _, err := tx.ExecContext(
		ctx, messageUpsertSQL,
		m.ID, m.ChatID, m.SenderJID, boolToInt(m.FromMe), m.Timestamp,
		m.Type, m.Body, m.ReplyToID, m.ReplyToSender, m.ReplyToPreview,
		m.Status, boolToInt(m.Edited), boolToInt(m.Deleted), m.ExpiresAt,
	); err != nil {
		return false, fmt.Errorf("upsert message: %w", err)
	}
	return inserted, nil
}

func upsertMediaTx(ctx context.Context, tx *sql.Tx, md MediaRecord) error {
	if _, err := tx.ExecContext(ctx, mediaUpsertSQL, mediaUpsertArgs(md)...); err != nil {
		return fmt.Errorf("upsert media: %w", err)
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// HistoryReaction represents a reaction entry imported during history sync.
type HistoryReaction struct {
	ChatID    string
	MessageID string
	SenderJID string
	Emoji     string
	Timestamp int64
}

// UpsertReactionsBatch persists historical reactions in a single transaction, respecting timestamp order.
func (s *Store) UpsertReactionsBatch(ctx context.Context, reactions []HistoryReaction) error {
	if len(reactions) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reactions batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO reactions (chat_id, message_id, sender_jid, emoji, timestamp)
SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM messages WHERE chat_id=? AND id=? AND deleted=0)
ON CONFLICT(chat_id, message_id, sender_jid) DO UPDATE SET
	emoji = excluded.emoji,
	timestamp = excluded.timestamp
WHERE excluded.timestamp >= reactions.timestamp;
`)
	if err != nil {
		return fmt.Errorf("prepare reactions batch: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, r := range reactions {
		if r.ChatID == "" || r.MessageID == "" || r.SenderJID == "" || r.Emoji == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, r.ChatID, r.MessageID, r.SenderJID, r.Emoji, r.Timestamp, r.ChatID, r.MessageID); err != nil {
			return fmt.Errorf("exec reactions batch: %w", err)
		}
	}
	return tx.Commit()
}
