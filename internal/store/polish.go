package store

import (
	"context"
	"database/sql"
	"fmt"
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
		_, err := s.db.ExecContext(ctx,
			`DELETE FROM reactions WHERE chat_id = ? AND message_id = ? AND sender_jid = ?;`,
			chatID, messageID, senderJID,
		)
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
	timestamp = excluded.timestamp;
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

// MarkMessageDeleted marks a message as revoked/deleted (keeps placeholder bubble).
func (s *Store) MarkMessageDeleted(ctx context.Context, chatID, messageID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin mark deleted: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
UPDATE messages SET deleted = 1, body = '' WHERE chat_id = ? AND id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("mark message deleted: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM reactions WHERE chat_id = ? AND message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("clear deleted message reactions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chats SET last_message_preview = 'This message was deleted'
WHERE id = ? AND last_message_id = ?;
`, chatID, messageID); err != nil {
		return fmt.Errorf("update chat deleted preview: %w", err)
	}
	return tx.Commit()
}

// DeleteMessageForMe permanently removes a message from the local cache and refreshes chat preview.
func (s *Store) DeleteMessageForMe(ctx context.Context, chatID, messageID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete message: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM reactions WHERE chat_id = ? AND message_id = ?;`, chatID, messageID); err != nil {
		return fmt.Errorf("delete message reactions: %w", err)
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
ORDER BY timestamp DESC, id DESC
LIMIT 1;
`, chatID).Scan(&lastID, &lastBody, &lastType, &lastTS, &deleted)
	if err == sql.ErrNoRows {
		_, err = tx.ExecContext(ctx, `
UPDATE chats SET last_message_id = '', last_message_preview = '' WHERE id = ? AND last_message_id = ?;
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
			preview = "[" + lastType + "]"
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

	return tx.Commit()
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

// ResolveDisplayName returns the best display name for a JID (local override -> full_name -> push_name -> chat name).
func (s *Store) ResolveDisplayName(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil
	}
	var name string
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(
	(SELECT NULLIF(custom_name, '') FROM local_overrides WHERE jid = ?),
	(SELECT NULLIF(full_name, '') FROM contacts WHERE jid = ?),
	(SELECT NULLIF(push_name, '') FROM contacts WHERE jid = ?),
	(SELECT NULLIF(name, '') FROM chats WHERE id = ?),
	''
);
`, jid, jid, jid, jid).Scan(&name)
	if err != nil {
		return "", fmt.Errorf("resolve display name: %w", err)
	}
	return name, nil
}
