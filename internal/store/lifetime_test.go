package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestReplayingDeletedHistory(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	check(t, err)
	defer s.Close()
	msg := Message{ChatID: "chat", ID: "one", Timestamp: 100, Type: "text", Body: "original", ReplyToID: "ref", ReplyToPreview: "quote"}
	ch := Chat{ID: "chat", LastMessageID: "one", LastMessageTS: 100, LastMessagePreview: "original", UnreadCount: 3}
	check(t, s.UpsertMessage(ctx, msg, nil, false, msg.Body))
	check(t, s.MarkMessageDeleted(ctx, "chat", "one"))
	check(t, s.MarkChatRead(ctx, "chat"))
	replay := func() {
		check(t, s.UpsertHistoryBatch(ctx, []Chat{ch}, []Message{msg}, nil, []MediaRecord{{ChatID: "chat", MessageID: "one"}}))
		check(t, s.UpsertMessage(ctx, msg, nil, false, msg.Body))
		media, err := s.GetMedia(ctx, "chat", "one")
		check(t, err)
		if media != nil {
			t.Fatal("media resurrected")
		}
	}
	replay()
	replay()
	got, err := s.GetMessage(ctx, "chat", "one")
	check(t, err)
	if got == nil || !got.Deleted || got.Body != "" || got.ReplyToPreview != "" || got.ReplyToID != "" {
		t.Fatalf("revoked row: %+v", got)
	}
	row, err := s.GetChat(ctx, "chat")
	check(t, err)
	if row.UnreadCount != 0 || row.LastMessagePreview != "This message was deleted" {
		t.Fatalf("chat: %+v", row)
	}
	check(t, s.DeleteMessageForMe(ctx, "chat", "one"))
	replay()
	got, err = s.GetMessage(ctx, "chat", "one")
	check(t, err)
	if got != nil {
		t.Fatal("local deletion reversed")
	}
	check(t, s.Clear(ctx))
	check(t, s.UpsertMessage(ctx, msg, nil, false, msg.Body))
	if got, err = s.GetMessage(ctx, "chat", "one"); err != nil || got == nil {
		t.Fatal("marker leaked across logout", err)
	}
}

func TestExpirationAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.db")
	s, err := Open(ctx, path)
	check(t, err)
	m := Message{ChatID: "a", ID: "m", Type: "image", Timestamp: 20, ExpiresAt: 50, Body: "vanishing"}
	file := filepath.Join(dir, "image")
	check(t, os.WriteFile(file, []byte("photo"), 0600))
	check(t, s.UpsertMessage(ctx, m, &MediaRecord{ChatID: "a", MessageID: "m", Path: file}, false, m.Body))
	reply := Message{ID: "reply", ChatID: "a", Timestamp: 30, ReplyToID: "m", ReplyToPreview: m.Body, Body: "reply"}
	check(t, s.UpsertMessage(ctx, reply, nil, false, "reply"))
	check(t, s.Expire(ctx, 49, nil))
	check(t, s.Close())
	s, err = Open(ctx, path)
	check(t, err)
	defer s.Close()
	removed := 0
	check(t, s.Expire(ctx, 50, func(chat, id string) { removed++ }))
	if removed != 1 {
		t.Fatalf("removed %d", removed)
	}
	check(t, s.UpsertHistoryBatch(ctx, nil, []Message{m, reply}, nil, nil))
	msgs, err := s.ListMessages(ctx, "a", 0, "", 20)
	check(t, err)
	if len(msgs) != 1 || msgs[0].ReplyToPreview != "" || msgs[0].ReplyToID != "" {
		t.Fatalf("messages %+v", msgs)
	}
	hits, err := s.SearchMessages(ctx, "vanishing", "", 10)
	check(t, err)
	if len(hits) > 0 {
		t.Fatal("expired text still searchable")
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("attachment remains")
	}
}

func TestArchivePagesAndReadBoundary(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	check(t, err)
	defer s.Close()
	var chats []Chat
	var messages []Message
	for i := range 121 {
		id := fmt.Sprint(i)
		chats = append(chats, Chat{ID: id, Archived: i < 60, LastMessageTS: int64(i + 1), LastMessageID: id})
		messages = append(messages, Message{ID: id, ChatID: "inbox", Timestamp: int64(i + 1), SenderJID: "s"})
	}
	check(t, s.UpsertHistoryBatch(ctx, chats, messages, nil, nil))
	n, err := s.ArchivedCount(ctx)
	check(t, err)
	if n != 60 {
		t.Fatal(n)
	}
	first, err := s.ListFolder(ctx, 0, "", 50, 1)
	check(t, err)
	if len(first) != 50 || first[0].ID != "59" {
		t.Fatal(first)
	}
	rest, err := s.ListFolder(ctx, first[49].LastMessageTS, first[49].ID, 50, 1)
	check(t, err)
	if len(rest) != 10 {
		t.Fatal(len(rest))
	}
	incoming, err := s.ListRecentIncoming(ctx, "inbox", 121)
	check(t, err)
	if len(incoming) != 121 {
		t.Fatal(len(incoming))
	}
	ch, err := s.GetChat(ctx, "59")
	check(t, err)
	check(t, s.UpsertMessage(ctx, Message{ChatID: "59", ID: "new", Timestamp: 999}, nil, false, "new"))
	if s.MarkReadThrough(ctx, ch) == nil {
		t.Fatal("stale receipt cleared a newer arrival")
	}
	ch, err = s.GetChat(ctx, "59")
	check(t, err)
	if ch.UnreadCount != 1 {
		t.Fatal(ch)
	}
	check(t, s.MarkReadThrough(ctx, ch))
}

func TestCleanupFailureRetainsMarker(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "cache.db")
	s, err := Open(ctx, db)
	check(t, err)
	check(t, s.UpsertMessage(ctx, Message{ID: "id", ChatID: "chat", Timestamp: 1, Body: "old"}, nil, false, "old"))
	check(t, s.SetAccount(ctx, "", true))
	_, err = s.db.Exec("CREATE TRIGGER fail_clear BEFORE DELETE ON messages BEGIN SELECT RAISE(ABORT,'failed'); END")
	check(t, err)
	if s.Clear(ctx) == nil {
		t.Fatal("expected failure")
	}
	check(t, s.Close())
	s, err = Open(ctx, db)
	check(t, err)
	defer s.Close()
	if _, pending, err := s.Account(ctx); err != nil || !pending {
		t.Fatal("cleanup marker not durable", err)
	}
	_, err = s.db.Exec("DROP TRIGGER fail_clear")
	check(t, err)
	check(t, s.Clear(ctx))
	if msg, err := s.GetMessage(ctx, "chat", "id"); err != nil || msg != nil {
		t.Fatal(msg, err)
	}
}
