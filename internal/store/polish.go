package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// SearchMessages performs a local SQLite FTS5 full-text search across cached messages.
// If chatID is non-empty, results are scoped to that chat.
func (s *Store) SearchMessages(ctx context.Context, query, chatID string, limit int) ([]SearchHit, error) {
	ftsQuery := buildFTSQuery(query)
	if ftsQuery == "" {
		return []SearchHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}

	var (
		rows *sql.Rows
		err  error
	)
	if chatID != "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	m.chat_id,
	COALESCE(NULLIF(loChat.custom_name, ''), NULLIF(c.name, ''), NULLIF(ctChat.full_name, ''), NULLIF(ctChat.push_name, ''), m.chat_id) AS chat_name,
	m.id,
	COALESCE(NULLIF(loSender.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.body,
	m.timestamp,
	m.from_me
FROM messages_fts
JOIN messages m ON m.rowid = messages_fts.rowid
LEFT JOIN chats c ON c.id = m.chat_id
LEFT JOIN contacts ctChat ON ctChat.jid = m.chat_id
LEFT JOIN local_overrides loChat ON loChat.jid = m.chat_id
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides loSender ON loSender.jid = m.sender_jid
WHERE messages_fts MATCH ? AND m.chat_id = ? AND m.deleted = 0
ORDER BY m.timestamp DESC
LIMIT ?;
`, ftsQuery, chatID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	m.chat_id,
	COALESCE(NULLIF(loChat.custom_name, ''), NULLIF(c.name, ''), NULLIF(ctChat.full_name, ''), NULLIF(ctChat.push_name, ''), m.chat_id) AS chat_name,
	m.id,
	COALESCE(NULLIF(loSender.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.body,
	m.timestamp,
	m.from_me
FROM messages_fts
JOIN messages m ON m.rowid = messages_fts.rowid
LEFT JOIN chats c ON c.id = m.chat_id
LEFT JOIN contacts ctChat ON ctChat.jid = m.chat_id
LEFT JOIN local_overrides loChat ON loChat.jid = m.chat_id
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides loSender ON loSender.jid = m.sender_jid
WHERE messages_fts MATCH ? AND m.deleted = 0
ORDER BY m.timestamp DESC
LIMIT ?;
`, ftsQuery, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hits := make([]SearchHit, 0, limit)
	for rows.Next() {
		var (
			h      SearchHit
			fromMe int
		)
		if err := rows.Scan(&h.ChatID, &h.ChatName, &h.MessageID, &h.SenderName, &h.Body, &h.Timestamp, &fromMe); err != nil {
			return nil, fmt.Errorf("scan search hit: %w", err)
		}
		h.FromMe = fromMe != 0
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// buildFTSQuery quotes user terms safely and enables prefix matching on each token.
func buildFTSQuery(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, "")
		clean = strings.ReplaceAll(clean, "\x00", "")
		clean = strings.TrimSpace(clean)
		if clean == "" {
			continue
		}
		parts = append(parts, `"`+clean+`"*`)
	}
	return strings.Join(parts, " ")
}

// UpsertReaction inserts, updates, or (when emoji == "") removes a sender's reaction on a message.
func (s *Store) UpsertReaction(ctx context.Context, chatID, messageID, senderJID, emoji string, ts int64) error {
	if chatID == "" || messageID == "" || senderJID == "" {
		return nil
	}
	if strings.TrimSpace(emoji) == "" {
		var err error
		if ts > 0 {
			_, err = s.db.ExecContext(ctx,
				`DELETE FROM reactions WHERE chat_id = ? AND message_id = ? AND sender_jid = ? AND timestamp <= ?;`,
				chatID, messageID, senderJID, ts,
			)
		} else {
			_, err = s.db.ExecContext(ctx,
				`DELETE FROM reactions WHERE chat_id = ? AND message_id = ? AND sender_jid = ?;`,
				chatID, messageID, senderJID,
			)
		}
		if err != nil {
			return fmt.Errorf("delete reaction: %w", err)
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO reactions (chat_id, message_id, sender_jid, emoji, timestamp)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(chat_id, message_id, sender_jid) DO UPDATE SET
	emoji = excluded.emoji,
	timestamp = excluded.timestamp
WHERE excluded.timestamp >= reactions.timestamp;
`, chatID, messageID, senderJID, emoji, ts)
	if err != nil {
		return fmt.Errorf("upsert reaction: %w", err)
	}
	return nil
}

// ListReactionsForMessage returns all reactions for a single message.
func (s *Store) ListReactionsForMessage(ctx context.Context, chatID, messageID string) ([]Reaction, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT sender_jid, emoji, timestamp
FROM reactions
WHERE chat_id = ? AND message_id = ?
ORDER BY timestamp ASC, sender_jid ASC;
`, chatID, messageID)
	if err != nil {
		return nil, fmt.Errorf("list reactions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Reaction
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.SenderJID, &r.Emoji, &r.Timestamp); err != nil {
			return nil, fmt.Errorf("scan reaction: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// attachReactions loads reactions for a page of messages in a single query.
func (s *Store) attachReactions(ctx context.Context, chatID string, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	placeholders := make([]string, len(msgs))
	args := make([]any, 0, len(msgs)+1)
	args = append(args, chatID)
	idxByID := make(map[string]int, len(msgs))
	for i, m := range msgs {
		placeholders[i] = "?"
		args = append(args, m.ID)
		idxByID[m.ID] = i
	}

	query := `SELECT message_id, sender_jid, emoji, timestamp FROM reactions WHERE chat_id = ? AND message_id IN (` +
		strings.Join(placeholders, ",") + `) ORDER BY timestamp ASC, sender_jid ASC;`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("attach reactions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			msgID string
			r     Reaction
		)
		if err := rows.Scan(&msgID, &r.SenderJID, &r.Emoji, &r.Timestamp); err != nil {
			return fmt.Errorf("scan attached reaction: %w", err)
		}
		if idx, ok := idxByID[msgID]; ok {
			msgs[idx].Reactions = append(msgs[idx].Reactions, r)
		}
	}
	return rows.Err()
}

// MarkMessageDeleted marks a message as revoked/deleted (keeps placeholder bubble) and cleans up attached media.
func (s *Store) MarkMessageDeleted(ctx context.Context, chatID, messageID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin mark deleted: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var mediaPath, thumbPath string
	_ = tx.QueryRowContext(ctx, `SELECT path, thumb_path FROM media WHERE chat_id = ? AND message_id = ?;`, chatID, messageID).Scan(&mediaPath, &thumbPath)

	if _, err := tx.ExecContext(ctx, `
UPDATE messages SET deleted = 1, body = '' WHERE chat_id = ? AND id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("mark message deleted: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM media WHERE chat_id = ? AND message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("clear deleted message media: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM reactions WHERE chat_id = ? AND message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("clear deleted message reactions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM message_receipts WHERE chat_id = ? AND message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("clear deleted message receipts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chats SET last_message_preview = 'This message was deleted'
WHERE id = ? AND last_message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("update chat deleted preview: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	removeFileBestEffort(mediaPath)
	removeFileBestEffort(thumbPath)
	return nil
}

// DeleteMessageForMe keeps a marker so later syncs cannot restore the message.
func (s *Store) DeleteMessageForMe(ctx context.Context, chatID, messageID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete message: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// An expired unread message must not leave a badge or make an earlier row look unread.
	if _, err := tx.ExecContext(ctx, `UPDATE chats SET unread_count=unread_count-1
 WHERE id=? AND unread_count>0 AND EXISTS (
 SELECT 1 FROM messages WHERE chat_id=? AND id=? AND from_me=0 AND timestamp>chats.read_through)`, chatID, chatID, messageID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO removed_messages VALUES (?,?)", chatID, messageID); err != nil {
		return err
	}
	var mediaPath, thumbPath string
	_ = tx.QueryRowContext(ctx, "SELECT path, thumb_path FROM media WHERE chat_id = ? AND message_id = ?;", chatID, messageID).Scan(&mediaPath, &thumbPath)

	if _, err := tx.ExecContext(ctx, `DELETE FROM reactions WHERE chat_id = ? AND message_id = ?;`, chatID, messageID); err != nil {
		return fmt.Errorf("delete message reactions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_receipts WHERE chat_id = ? AND message_id = ?;`, chatID, messageID); err != nil {
		return fmt.Errorf("delete message receipts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM media WHERE chat_id = ? AND message_id = ?;`, chatID, messageID); err != nil {
		return fmt.Errorf("delete message media: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE chat_id = ? AND id = ?;`, chatID, messageID); err != nil {
		return fmt.Errorf("delete message: %w", err)
	}

	// Refresh chat's last message summary if the deleted message was the latest one.
	var (
		lastID   string
		lastBody string
		lastType string
		lastTS   int64
		deleted  int
	)
	err = tx.QueryRowContext(ctx, `
SELECT id, body, msg_type, timestamp, deleted
FROM messages
WHERE chat_id = ?
ORDER BY timestamp DESC, rowid DESC, id DESC
LIMIT 1;
`, chatID).Scan(&lastID, &lastBody, &lastType, &lastTS, &deleted)
	if err == sql.ErrNoRows {
		_, err = tx.ExecContext(ctx, `
UPDATE chats SET last_message_id = '', last_message_preview = '', last_message_ts = 0 WHERE id = ? AND last_message_id = ?;
`, chatID, messageID)
		if err != nil {
			return fmt.Errorf("clear chat last message: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("lookup new last message: %w", err)
	} else {
		preview := lastBody
		if deleted != 0 {
			preview = "This message was deleted"
		} else if preview == "" && lastType != "" && lastType != "text" {
			preview = formatMediaPreviewLabel(lastType)
		}
		_, err = tx.ExecContext(ctx, `
UPDATE chats
SET last_message_id = ?, last_message_preview = ?, last_message_ts = ?
WHERE id = ? AND last_message_id = ?;
`, lastID, preview, lastTS, chatID, messageID)
		if err != nil {
			return fmt.Errorf("refresh chat last message: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	removeFileBestEffort(mediaPath)
	removeFileBestEffort(thumbPath)
	return nil
}

func removeFileBestEffort(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

// SetChatPinned sets the pinned timestamp (0 = unpinned) for a chat.
func (s *Store) SetChatPinned(ctx context.Context, chatID string, pinned int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET pinned = ? WHERE id = ?;`, pinned, chatID)
	if err != nil {
		return fmt.Errorf("set chat pinned: %w", err)
	}
	return nil
}

// SetChatArchived updates the archived flag for a chat (archiving also clears pin).
func (s *Store) SetChatArchived(ctx context.Context, chatID string, archived bool) error {
	if archived {
		_, err := s.db.ExecContext(ctx, `UPDATE chats SET archived = 1, pinned = 0 WHERE id = ?;`, chatID)
		if err != nil {
			return fmt.Errorf("archive chat: %w", err)
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET archived = 0 WHERE id = ?;`, chatID)
	if err != nil {
		return fmt.Errorf("unarchive chat: %w", err)
	}
	return nil
}

// SetChatMuted updates mute_until (unix seconds; 0 = unmuted, -1 or far future = forever) for a chat.
func (s *Store) SetChatMuted(ctx context.Context, chatID string, muteUntil int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET mute_until = ? WHERE id = ?;`, muteUntil, chatID)
	if err != nil {
		return fmt.Errorf("set chat muted: %w", err)
	}
	return nil
}

// SetChatHidden hides or unhides a chat from the local sidebar (UI-only, never synced to WhatsApp).
func (s *Store) SetChatHidden(ctx context.Context, chatID string, hidden bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET hidden = ? WHERE id = ?;`, boolToInt(hidden), chatID)
	if err != nil {
		return fmt.Errorf("set chat hidden: %w", err)
	}
	return nil
}

// UpdateChatName updates the cached WhatsApp name (e.g., after renaming a group).
func (s *Store) UpdateChatName(ctx context.Context, chatID, name string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET name = ? WHERE id = ?;`, name, chatID)
	if err != nil {
		return fmt.Errorf("update chat name: %w", err)
	}
	return nil
}

// SetLocalCustomName sets (or clears when empty) a local UI-only custom display name for jid.
func (s *Store) SetLocalCustomName(ctx context.Context, jid, customName string) error {
	if jid == "" {
		return nil
	}
	customName = strings.TrimSpace(customName)
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO local_overrides (jid, custom_name, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	custom_name = excluded.custom_name,
	updated_at = excluded.updated_at;
`, jid, customName, now); err != nil {
		return fmt.Errorf("set local custom name: %w", err)
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM local_overrides WHERE jid = ? AND custom_name = '' AND avatar_path = '';`, jid)
	return nil
}

// SetLocalAvatarPath sets (or clears when empty) a local UI-only custom avatar path for jid.
func (s *Store) SetLocalAvatarPath(ctx context.Context, jid, avatarPath string) error {
	if jid == "" {
		return nil
	}
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO local_overrides (jid, avatar_path, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(jid) DO UPDATE SET
	avatar_path = excluded.avatar_path,
	updated_at = excluded.updated_at;
`, jid, avatarPath, now); err != nil {
		return fmt.Errorf("set local avatar path: %w", err)
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM local_overrides WHERE jid = ? AND custom_name = '' AND avatar_path = '';`, jid)
	return nil
}

// GetLocalOverride returns any local custom name/avatar override for jid, or nil if none exists.
func (s *Store) GetLocalOverride(ctx context.Context, jid string) (*LocalOverride, error) {
	if jid == "" {
		return nil, nil
	}
	var lo LocalOverride
	err := s.db.QueryRowContext(ctx, `
SELECT jid, custom_name, avatar_path, updated_at
FROM local_overrides WHERE jid = ?;
`, jid).Scan(&lo.JID, &lo.CustomName, &lo.AvatarPath, &lo.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get local override: %w", err)
	}
	lo.HasAvatar = lo.AvatarPath != ""
	return &lo, nil
}

// ResolveDisplayName returns the best display name for a JID (local override -> chat name -> full_name -> push_name).
func (s *Store) ResolveDisplayName(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil
	}
	var name string
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(
	(SELECT NULLIF(custom_name, '') FROM local_overrides WHERE jid = ?),
	(SELECT NULLIF(name, '') FROM chats WHERE id = ?),
	(SELECT NULLIF(full_name, '') FROM contacts WHERE jid = ?),
	(SELECT NULLIF(push_name, '') FROM contacts WHERE jid = ?),
	''
);
`, jid, jid, jid, jid).Scan(&name)
	if err != nil {
		return "", fmt.Errorf("resolve display name: %w", err)
	}
	return name, nil
}

// GetLinkPreview returns a cached LinkPreview by URL, or nil if not cached.
func (s *Store) GetLinkPreview(ctx context.Context, rawURL string) (*LinkPreview, error) {
	if rawURL == "" {
		return nil, nil
	}
	var lp LinkPreview
	err := s.db.QueryRowContext(ctx, `
SELECT url, domain, title, description, site_name, image_url, image_path, fetched_at
FROM link_previews
WHERE url = ?;
`, rawURL).Scan(
		&lp.URL, &lp.Domain, &lp.Title, &lp.Description,
		&lp.SiteName, &lp.ImageURL, &lp.ImagePath, &lp.FetchedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get link preview: %w", err)
	}
	lp.HasImage = lp.ImagePath != ""
	return &lp, nil
}

// UpsertLinkPreview caches fetched link preview metadata.
func (s *Store) UpsertLinkPreview(ctx context.Context, lp LinkPreview) error {
	if lp.URL == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO link_previews (url, domain, title, description, site_name, image_url, image_path, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(url) DO UPDATE SET
	domain = excluded.domain,
	title = excluded.title,
	description = excluded.description,
	site_name = excluded.site_name,
	image_url = excluded.image_url,
	image_path = CASE WHEN excluded.image_path != '' THEN excluded.image_path ELSE link_previews.image_path END,
	fetched_at = excluded.fetched_at;
`, lp.URL, lp.Domain, lp.Title, lp.Description, lp.SiteName, lp.ImageURL, lp.ImagePath, lp.FetchedAt)
	if err != nil {
		return fmt.Errorf("upsert link preview: %w", err)
	}
	return nil
}

// UpsertMessageReceipts records per-user delivery/read/played timestamps for messages.
func (s *Store) UpsertMessageReceipts(ctx context.Context, chatID string, messageIDs []string, userJID, status string, ts int64) error {
	if chatID == "" || userJID == "" || len(messageIDs) == 0 || ts <= 0 {
		return nil
	}
	var delivTS, readTS, playedTS int64
	switch status {
	case "delivered":
		delivTS = ts
	case "read":
		readTS = ts
	case "played":
		playedTS = ts
	default:
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message receipts tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO message_receipts (chat_id, message_id, user_jid, delivered_at, read_at, played_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(chat_id, message_id, user_jid) DO UPDATE SET
	delivered_at = CASE
		WHEN message_receipts.delivered_at = 0 THEN excluded.delivered_at
		WHEN excluded.delivered_at > 0 AND excluded.delivered_at < message_receipts.delivered_at THEN excluded.delivered_at
		ELSE message_receipts.delivered_at
	END,
	read_at = CASE
		WHEN message_receipts.read_at = 0 THEN excluded.read_at
		WHEN excluded.read_at > 0 AND excluded.read_at < message_receipts.read_at THEN excluded.read_at
		ELSE message_receipts.read_at
	END,
	played_at = CASE
		WHEN message_receipts.played_at = 0 THEN excluded.played_at
		WHEN excluded.played_at > 0 AND excluded.played_at < message_receipts.played_at THEN excluded.played_at
		ELSE message_receipts.played_at
	END;
`)
	if err != nil {
		return fmt.Errorf("prepare message receipts: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, id := range messageIDs {
		if id == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, chatID, id, userJID, delivTS, readTS, playedTS); err != nil {
			return fmt.Errorf("exec message receipt: %w", err)
		}
	}
	return tx.Commit()
}

// GetMessageInfo returns receipt timestamps and reaction details for a message.
func (s *Store) GetMessageInfo(ctx context.Context, chatID, messageID string) (*MessageInfo, error) {
	msg, err := s.GetMessage(ctx, chatID, messageID)
	if err != nil {
		return nil, err
	}
	if msg == nil {
		return nil, nil
	}

	info := &MessageInfo{
		ChatID:    msg.ChatID,
		MessageID: msg.ID,
		FromMe:    msg.FromMe,
		Timestamp: msg.Timestamp,
		Status:    msg.Status,
		Edited:    msg.Edited,
		Receipts:  []ReceiptDetail{},
		Reactions: []ReactionDetail{},
	}

	rRows, err := s.db.QueryContext(ctx, `
SELECT
	mr.user_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), NULLIF(c.name, ''), mr.user_jid) AS display_name,
	mr.delivered_at,
	mr.read_at,
	mr.played_at
FROM message_receipts mr
LEFT JOIN local_overrides lo ON lo.jid = mr.user_jid
LEFT JOIN contacts ct ON ct.jid = mr.user_jid
LEFT JOIN chats c ON c.id = mr.user_jid
WHERE mr.chat_id = ? AND mr.message_id = ?
ORDER BY mr.played_at DESC, mr.read_at DESC, mr.delivered_at DESC, mr.user_jid ASC;
`, chatID, messageID)
	if err != nil {
		return nil, fmt.Errorf("query message receipts: %w", err)
	}
	defer func() { _ = rRows.Close() }()
	for rRows.Next() {
		var rd ReceiptDetail
		if err := rRows.Scan(&rd.UserJID, &rd.DisplayName, &rd.DeliveredAt, &rd.ReadAt, &rd.PlayedAt); err != nil {
			return nil, fmt.Errorf("scan message receipt: %w", err)
		}
		info.Receipts = append(info.Receipts, rd)
	}
	if err := rRows.Err(); err != nil {
		return nil, err
	}

	rxRows, err := s.db.QueryContext(ctx, `
SELECT
	rx.sender_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), NULLIF(c.name, ''), rx.sender_jid) AS display_name,
	rx.emoji,
	rx.timestamp
FROM reactions rx
LEFT JOIN local_overrides lo ON lo.jid = rx.sender_jid
LEFT JOIN contacts ct ON ct.jid = rx.sender_jid
LEFT JOIN chats c ON c.id = rx.sender_jid
WHERE rx.chat_id = ? AND rx.message_id = ?
ORDER BY rx.timestamp DESC, rx.sender_jid ASC;
`, chatID, messageID)
	if err != nil {
		return nil, fmt.Errorf("query message reactions info: %w", err)
	}
	defer func() { _ = rxRows.Close() }()
	for rxRows.Next() {
		var rd ReactionDetail
		if err := rxRows.Scan(&rd.SenderJID, &rd.DisplayName, &rd.Emoji, &rd.Timestamp); err != nil {
			return nil, fmt.Errorf("scan message reaction info: %w", err)
		}
		info.Reactions = append(info.Reactions, rd)
	}
	if err := rxRows.Err(); err != nil {
		return nil, err
	}

	return info, nil
}

// ListChatMedia returns cached media, document, or link messages for a chat's Info drawer.
func (s *Store) ListChatMedia(ctx context.Context, chatID, kind string, limit int) ([]Message, error) {
	if chatID == "" {
		return []Message{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 60
	}

	var filter string
	switch kind {
	case "media":
		filter = "m.msg_type IN ('image', 'video')"
	case "docs":
		filter = "m.msg_type = 'document'"
	case "links":
		filter = "(m.body LIKE '%http://%' OR m.body LIKE '%https://%' OR m.body LIKE '%www.%')"
	default:
		return []Message{}, nil
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT
	m.id, m.rowid, m.chat_id, m.sender_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.from_me, m.timestamp, m.msg_type, m.body,
	m.reply_to_id, m.reply_to_sender, m.reply_to_preview,
	'' AS reply_to_type,
	0 AS reply_to_has_thumb,
	'' AS reply_to_media_status,
	m.status, m.edited, m.deleted,
	md.mime, md.size, md.status, md.file_name, md.duration,
	md.width, md.height, md.is_ptt, md.is_animated, md.thumb_path
FROM messages m
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides lo ON lo.jid = m.sender_jid
LEFT JOIN media md ON md.chat_id = m.chat_id AND md.message_id = m.id
WHERE m.chat_id = ? AND m.deleted = 0 AND `+filter+`
ORDER BY m.timestamp DESC, m.id DESC
LIMIT ?;
`, chatID, limit)
	if err != nil {
		return nil, fmt.Errorf("list chat media (%s): %w", kind, err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessageWithMedia(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat media: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func formatMediaPreviewLabel(msgType string) string {
	switch msgType {
	case "image":
		return "[Photo]"
	case "video":
		return "[Video]"
	case "audio":
		return "[Voice message]"
	case "document":
		return "[Document]"
	case "sticker":
		return "[Sticker]"
	default:
		return "[" + msgType + "]"
	}
}
