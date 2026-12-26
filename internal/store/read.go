package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
)

// ListChats returns chats ordered by pinned DESC, last_message_ts DESC using cursor pagination.
// Pass beforeTS <= 0 for the first page.
func (s *Store) ListChats(ctx context.Context, beforeTS int64, beforeID string, limit int) ([]Chat, error) {
	return s.ListFolder(ctx, beforeTS, beforeID, limit, -1)
}

func (s *Store) ArchivedCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM chats WHERE hidden=0 AND archived=1").Scan(&count)
	return count, err
}

func (s *Store) ListFolder(ctx context.Context, beforeTS int64, beforeID string, limit, folder int) ([]Chat, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var (
		rows *sql.Rows
		err  error
	)

	if beforeID == "" && beforeTS <= 0 {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
WHERE c.hidden = 0 AND (?=-1 OR c.archived=?)
ORDER BY c.pinned DESC, c.last_message_ts DESC, c.id DESC
LIMIT ?;
`, folder, folder, limit)
	} else if beforeID == "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
WHERE c.hidden = 0 AND (?=-1 OR c.archived=?)
  AND (c.pinned, c.last_message_ts) < (0, ?)
ORDER BY c.pinned DESC, c.last_message_ts DESC, c.id DESC
LIMIT ?;
`, folder, folder, beforeTS, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
WHERE c.hidden = 0 AND (?=-1 OR c.archived=?)
  AND (c.pinned, c.last_message_ts, c.id) < (COALESCE((SELECT pinned FROM chats WHERE id = ?), 0), ?, ?)
ORDER BY c.pinned DESC, c.last_message_ts DESC, c.id DESC
LIMIT ?;
`, folder, folder, beforeID, beforeTS, beforeID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	chats := make([]Chat, 0, limit)
	for rows.Next() {
		ch, err := scanChatRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		chats = append(chats, ch)
	}
	return chats, rows.Err()
}

func scanChatRow(sc rowScanner) (Chat, error) {
	var (
		ch        Chat
		isGroup   int
		archived  int
		hidden    int
		hasAvatar int
	)
	if err := sc.Scan(
		&ch.ID, &ch.Name, &isGroup, &ch.UnreadCount,
		&ch.LastMessageID, &ch.LastMessagePreview, &ch.LastMessageTS,
		&archived, &ch.Pinned, &ch.MuteUntil,
		&hidden, &ch.CustomName, &hasAvatar,
	); err != nil {
		return Chat{}, err
	}
	ch.IsGroup = isGroup != 0
	ch.Archived = archived != 0
	ch.Hidden = hidden != 0
	ch.HasCustomAvatar = hasAvatar != 0
	return ch, nil
}

// ListMessages returns messages for a chat using cursor pagination (beforeTS, beforeID),
// returned in chronological order (oldest first) for direct UI rendering.
// Pass beforeTS <= 0 to fetch the latest page.
func (s *Store) ListMessages(ctx context.Context, chatID string, beforeTS int64, beforeID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)

	var (
		rows *sql.Rows
		err  error
	)

	if beforeTS <= 0 {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	m.id, m.rowid, m.chat_id, m.sender_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.from_me, m.timestamp, m.msg_type, m.body,
	m.reply_to_id, m.reply_to_sender,
	CASE WHEN rm.id IS NOT NULL AND rm.deleted = 0 AND rm.body != '' THEN rm.body ELSE m.reply_to_preview END,
	COALESCE(rm.msg_type, ''),
	CASE WHEN COALESCE(rmd.thumb_path, '') != '' THEN 1 ELSE 0 END,
	COALESCE(rmd.status, ''),
	m.status, m.edited, m.deleted,
	md.mime, md.size, md.status, md.file_name, md.duration,
	md.width, md.height, md.is_ptt, md.is_animated, md.thumb_path
FROM messages m
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides lo ON lo.jid = m.sender_jid
LEFT JOIN media md ON md.chat_id = m.chat_id AND md.message_id = m.id
LEFT JOIN messages rm ON rm.chat_id = m.chat_id AND rm.id = m.reply_to_id
LEFT JOIN media rmd ON rmd.chat_id = m.chat_id AND rmd.message_id = m.reply_to_id
WHERE m.chat_id = ?
ORDER BY m.timestamp DESC, m.rowid DESC, m.id DESC
LIMIT ?;
`, chatID, limit)
	} else {
		var cursorSeq int64 = math.MaxInt64
		if beforeID != "" {
			var seq int64
			if qErr := s.db.QueryRowContext(ctx, `SELECT rowid FROM messages WHERE chat_id = ? AND id = ?;`, chatID, beforeID).Scan(&seq); qErr == nil {
				cursorSeq = seq
			}
		}
		rows, err = s.db.QueryContext(ctx, `
SELECT
	m.id, m.rowid, m.chat_id, m.sender_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.from_me, m.timestamp, m.msg_type, m.body,
	m.reply_to_id, m.reply_to_sender,
	CASE WHEN rm.id IS NOT NULL AND rm.deleted = 0 AND rm.body != '' THEN rm.body ELSE m.reply_to_preview END,
	COALESCE(rm.msg_type, ''),
	CASE WHEN COALESCE(rmd.thumb_path, '') != '' THEN 1 ELSE 0 END,
	COALESCE(rmd.status, ''),
	m.status, m.edited, m.deleted,
	md.mime, md.size, md.status, md.file_name, md.duration,
	md.width, md.height, md.is_ptt, md.is_animated, md.thumb_path
FROM messages m
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides lo ON lo.jid = m.sender_jid
LEFT JOIN media md ON md.chat_id = m.chat_id AND md.message_id = m.id
LEFT JOIN messages rm ON rm.chat_id = m.chat_id AND rm.id = m.reply_to_id
LEFT JOIN media rmd ON rmd.chat_id = m.chat_id AND rmd.message_id = m.reply_to_id
WHERE m.chat_id = ?
  AND ((m.timestamp < ?) OR (m.timestamp = ? AND (m.rowid < ? OR (m.rowid = ? AND m.id < ?))))
ORDER BY m.timestamp DESC, m.rowid DESC, m.id DESC
LIMIT ?;
`, chatID, beforeTS, beforeTS, cursorSeq, cursorSeq, beforeID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	msgs := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessageWithMedia(rows)
		if err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Reverse DESC slice into chronological ASC order.
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	if err := s.attachReactions(ctx, chatID, msgs); err != nil {
		return nil, err
	}
	return msgs, nil
}

// GetMessage returns a single message by chat ID and message ID, or nil if not found.
func (s *Store) GetMessage(ctx context.Context, chatID, msgID string) (*Message, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT
	m.id, m.rowid, m.chat_id, m.sender_jid,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), '') AS sender_name,
	m.from_me, m.timestamp, m.msg_type, m.body,
	m.reply_to_id, m.reply_to_sender,
	CASE WHEN rm.id IS NOT NULL AND rm.deleted = 0 AND rm.body != '' THEN rm.body ELSE m.reply_to_preview END,
	COALESCE(rm.msg_type, ''),
	CASE WHEN COALESCE(rmd.thumb_path, '') != '' THEN 1 ELSE 0 END,
	COALESCE(rmd.status, ''),
	m.status, m.edited, m.deleted,
	md.mime, md.size, md.status, md.file_name, md.duration,
	md.width, md.height, md.is_ptt, md.is_animated, md.thumb_path
FROM messages m
LEFT JOIN contacts ct ON ct.jid = m.sender_jid
LEFT JOIN local_overrides lo ON lo.jid = m.sender_jid
LEFT JOIN media md ON md.chat_id = m.chat_id AND md.message_id = m.id
LEFT JOIN messages rm ON rm.chat_id = m.chat_id AND rm.id = m.reply_to_id
LEFT JOIN media rmd ON rmd.chat_id = m.chat_id AND rmd.message_id = m.reply_to_id
WHERE m.chat_id = ? AND m.id = ?;
`, chatID, msgID)
	m, err := scanMessageWithMedia(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	rxns, rErr := s.ListReactionsForMessage(ctx, chatID, msgID)
	if rErr != nil {
		return nil, rErr
	}
	if len(rxns) > 0 {
		m.Reactions = rxns
	}
	return &m, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMessageWithMedia(sc rowScanner) (Message, error) {
	var (
		m            Message
		fromMe       int
		edited       int
		deleted      int
		replyHasThmb int
		mdMime       sql.NullString
		mdSize       sql.NullInt64
		mdStatus     sql.NullString
		mdFileName   sql.NullString
		mdDuration   sql.NullInt64
		mdWidth      sql.NullInt64
		mdHeight     sql.NullInt64
		mdIsPTT      sql.NullInt64
		mdIsAnim     sql.NullInt64
		mdThumb      sql.NullString
	)
	if err := sc.Scan(
		&m.ID, &m.Seq, &m.ChatID, &m.SenderJID, &m.SenderName,
		&fromMe, &m.Timestamp, &m.Type, &m.Body,
		&m.ReplyToID, &m.ReplyToSender, &m.ReplyToPreview,
		&m.ReplyToType, &replyHasThmb, &m.ReplyToMediaStatus,
		&m.Status, &edited, &deleted,
		&mdMime, &mdSize, &mdStatus, &mdFileName, &mdDuration,
		&mdWidth, &mdHeight, &mdIsPTT, &mdIsAnim, &mdThumb,
	); err != nil {
		return Message{}, err
	}
	m.FromMe = fromMe != 0
	m.Edited = edited != 0
	m.Deleted = deleted != 0
	m.ReplyToHasThumb = replyHasThmb != 0
	if mdStatus.Valid {
		m.Media = &MessageMedia{
			Mime:       mdMime.String,
			Size:       mdSize.Int64,
			Status:     mdStatus.String,
			FileName:   mdFileName.String,
			Duration:   int(mdDuration.Int64),
			Width:      int(mdWidth.Int64),
			Height:     int(mdHeight.Int64),
			IsPTT:      mdIsPTT.Int64 != 0,
			IsAnimated: mdIsAnim.Int64 != 0,
			HasThumb:   mdThumb.String != "",
		}
	}
	return m, nil
}

// ListRecentIncoming returns up to limit most recent incoming (from_me=0) messages for a chat.
func (s *Store) ListRecentIncoming(ctx context.Context, chatID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, chat_id, sender_jid, timestamp
FROM messages
WHERE chat_id = ? AND from_me = 0 AND deleted=0
ORDER BY timestamp DESC, rowid DESC
LIMIT ?;
`, chatID, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent incoming: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.ChatID, &m.SenderJID, &m.Timestamp); err != nil {
			return nil, fmt.Errorf("scan incoming message: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetContact returns a contact record by JID, or nil if not found.
func (s *Store) GetContact(ctx context.Context, jid string) (*Contact, error) {
	var (
		c      Contact
		online int
	)
	err := s.db.QueryRowContext(ctx, `
SELECT jid, push_name, full_name, online, last_seen, updated_at
FROM contacts WHERE jid = ?;
`, jid).Scan(&c.JID, &c.PushName, &c.FullName, &online, &c.LastSeen, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get contact: %w", err)
	}
	c.Online = online != 0
	return &c, nil
}

// GetChat returns a single chat by ID, or nil if not found.
func (s *Store) GetChat(ctx context.Context, chatID string) (*Chat, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
WHERE c.id = ?;
`, chatID)
	ch, err := scanChatRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get chat: %w", err)
	}
	return &ch, nil
}

// SearchChats finds cached chats (including hidden chats) whose custom name, name, contact name, or ID matches query.
func (s *Store) SearchChats(ctx context.Context, query string, limit int) ([]Chat, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var (
		rows *sql.Rows
		err  error
	)
	if query == "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
ORDER BY c.hidden ASC, c.pinned DESC, c.last_message_ts DESC, c.id DESC
LIMIT ?;
`, limit)
	} else {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
		pattern := "%" + escaped + "%"
		rows, err = s.db.QueryContext(ctx, `
SELECT
	c.id,
	COALESCE(NULLIF(lo.custom_name, ''), NULLIF(c.name, ''), NULLIF(ct.full_name, ''), NULLIF(ct.push_name, ''), c.id) AS display_name,
	c.is_group,
	c.unread_count,
	c.last_message_id,
	c.last_message_preview,
	c.last_message_ts,
	c.archived,
	c.pinned,
	c.mute_until,
	c.hidden,
	COALESCE(lo.custom_name, ''),
	CASE WHEN COALESCE(lo.avatar_path, '') != '' THEN 1 ELSE 0 END
FROM chats c
LEFT JOIN contacts ct ON ct.jid = c.id
LEFT JOIN local_overrides lo ON lo.jid = c.id
WHERE lo.custom_name LIKE ? ESCAPE '\' COLLATE NOCASE
   OR c.name LIKE ? ESCAPE '\' COLLATE NOCASE
   OR ct.full_name LIKE ? ESCAPE '\' COLLATE NOCASE
   OR ct.push_name LIKE ? ESCAPE '\' COLLATE NOCASE
   OR c.id LIKE ? ESCAPE '\' COLLATE NOCASE
ORDER BY c.hidden ASC, c.pinned DESC, c.last_message_ts DESC, c.id DESC
LIMIT ?;
`, pattern, pattern, pattern, pattern, pattern, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("search chats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	chats := make([]Chat, 0, limit)
	for rows.Next() {
		ch, err := scanChatRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan searched chat: %w", err)
		}
		chats = append(chats, ch)
	}
	return chats, rows.Err()
}

// GetStats returns cached counts for chats, messages, and contacts.
func (s *Store) GetStats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM chats),
	(SELECT COUNT(*) FROM messages),
	(SELECT COUNT(*) FROM contacts);
`).Scan(&st.Chats, &st.Messages, &st.Contacts)
	if err != nil {
		return Stats{}, fmt.Errorf("get cache stats: %w", err)
	}
	return st, nil
}

// TotalUnread returns the total unread message count across visible, non-archived chats.
func (s *Store) TotalUnread(ctx context.Context) (int, error) {
	var total int
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(unread_count), 0)
FROM chats
WHERE archived = 0 AND hidden = 0 AND unread_count > 0;
`).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("total unread: %w", err)
	}
	return total, nil
}

// ListAllChatIDs returns all cached chat IDs (used to mirror whatsmeow ChatSettings on connect).
func (s *Store) ListAllChatIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM chats;`)
	if err != nil {
		return nil, fmt.Errorf("list chat ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan chat id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
