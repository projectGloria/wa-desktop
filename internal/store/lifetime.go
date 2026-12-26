package store

import (
	"context"
	"database/sql"
	"errors"
)

func isRemoved(ctx context.Context, tx *sql.Tx, chat, id string) (bool, error) {
	var removed bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM removed_messages WHERE chat_id=? AND id=?)", chat, id).Scan(&removed)
	return removed, err
}

// A historical snapshot may have been taken before a local revoke or edit.
func repairSummary(ctx context.Context, tx *sql.Tx, chat string) error {
	_, err := tx.ExecContext(ctx, `UPDATE chats SET last_message_preview=(
 SELECT CASE WHEN deleted THEN 'This message was deleted' ELSE substr(body,1,120) END
 FROM messages WHERE chat_id=chats.id AND id=chats.last_message_id)
 WHERE id=? AND EXISTS(SELECT 1 FROM messages WHERE chat_id=chats.id AND id=chats.last_message_id AND (deleted OR edited))`, chat)
	return err
}

func (s *Store) Suppressed(ctx context.Context, chat, id string) (bool, error) {
	var gone bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM removed_messages WHERE chat_id=? AND id=?)
 OR EXISTS(SELECT 1 FROM messages WHERE chat_id=? AND id=? AND deleted=1)`, chat, id, chat, id).Scan(&gone)
	return gone, err
}

func (s *Store) Expire(ctx context.Context, now int64, removed func(string, string)) error {
	for {
		var chat, id string
		err := s.db.QueryRowContext(ctx, "SELECT chat_id,id FROM messages WHERE expires_at>0 AND expires_at<=? ORDER BY expires_at LIMIT 1", now).Scan(&chat, &id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = s.DeleteMessageForMe(ctx, chat, id); err != nil {
			return err
		}
		if removed != nil {
			removed(chat, id)
		}
	}
}

func (s *Store) MarkReadThrough(ctx context.Context, ch *Chat) error {
	res, err := s.db.ExecContext(ctx, `UPDATE chats SET unread_count=0,read_through=MAX(read_through,last_message_ts)
 WHERE id=? AND last_message_id=? AND unread_count=?`, ch.ID, ch.LastMessageID, ch.UnreadCount)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return errors.New("chat changed while marking read")
	}
	return err
}

func (s *Store) Account(ctx context.Context) (string, bool, error) {
	var owner string
	var clearing bool
	err := s.db.QueryRowContext(ctx, "SELECT owner,clearing FROM account_state WHERE singleton=1").Scan(&owner, &clearing)
	return owner, clearing, err
}

func (s *Store) SetAccount(ctx context.Context, owner string, clearing bool) error {
	_, err := s.db.ExecContext(ctx, "UPDATE account_state SET owner=?,clearing=? WHERE singleton=1", owner, clearing)
	return err
}

func (s *Store) SetTimer(ctx context.Context, chat string, seconds uint32, changed int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO chat_timers VALUES(?,?,?)
 ON CONFLICT(chat_id) DO UPDATE SET seconds=excluded.seconds,changed=excluded.changed
 WHERE excluded.changed>=chat_timers.changed`, chat, seconds, changed)
	return err
}

func (s *Store) Timer(ctx context.Context, chat string) (uint32, int64, error) {
	var seconds uint32
	var changed int64
	err := s.db.QueryRowContext(ctx, "SELECT seconds,changed FROM chat_timers WHERE chat_id=?", chat).Scan(&seconds, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return seconds, changed, err
}

// Embedded quote images live outside the media row. Never persist a second
// copy of a timed image, or one whose original has been removed.
func (s *Store) CanCacheQuote(ctx context.Context, chat, id string) (bool, error) {
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM removed_messages WHERE chat_id=? AND id=?)
 AND NOT EXISTS(SELECT 1 FROM messages WHERE chat_id=? AND id=? AND (deleted=1 OR expires_at>0))`, chat, id, chat, id).Scan(&allowed)
	return allowed, err
}
