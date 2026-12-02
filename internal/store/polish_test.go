package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPolishFTSReactionsDeleteAndChatActions(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Seed two messages.
	m1 := Message{ID: "m1", ChatID: "123@s.whatsapp.net", SenderJID: "123@s.whatsapp.net", Timestamp: 100, Type: "text", Body: "Meeting at Istanbul office tomorrow"}
	m2 := Message{ID: "m2", ChatID: "123@s.whatsapp.net", SenderJID: "me@s.whatsapp.net", FromMe: true, Timestamp: 200, Type: "text", Body: "Sounds great, bringing coffee"}
	if err := st.UpsertMessage(ctx, m1, nil, false, m1.Body); err != nil {
		t.Fatalf("UpsertMessage m1: %v", err)
	}
	if err := st.UpsertMessage(ctx, m2, nil, false, m2.Body); err != nil {
		t.Fatalf("UpsertMessage m2: %v", err)
	}

	// FTS5 search.
	hits, err := st.SearchMessages(ctx, "istanbul", "", 10)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if len(hits) != 1 || hits[0].MessageID != "m1" {
		t.Fatalf("unexpected FTS hits: %+v", hits)
	}

	// Reactions upsert & remove.
	if err := st.UpsertReaction(ctx, m1.ChatID, m1.ID, "me@s.whatsapp.net", "👍", 210); err != nil {
		t.Fatalf("UpsertReaction: %v", err)
	}
	msgs, err := st.ListMessages(ctx, m1.ChatID, 0, "", 20)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("ListMessages: err=%v len=%d", err, len(msgs))
	}
	if len(msgs[0].Reactions) != 1 || msgs[0].Reactions[0].Emoji != "👍" {
		t.Fatalf("expected attached reaction, got: %+v", msgs[0].Reactions)
	}
	if err := st.UpsertReaction(ctx, m1.ChatID, m1.ID, "me@s.whatsapp.net", "", 220); err != nil {
		t.Fatalf("remove reaction: %v", err)
	}
	gotM1, err := st.GetMessage(ctx, m1.ChatID, m1.ID)
	if err != nil || gotM1 == nil || len(gotM1.Reactions) != 0 {
		t.Fatalf("expected reaction removed, got: %+v", gotM1)
	}

	// Delete for me refreshes chat preview.
	if err := st.DeleteMessageForMe(ctx, m2.ChatID, m2.ID); err != nil {
		t.Fatalf("DeleteMessageForMe: %v", err)
	}
	ch, err := st.GetChat(ctx, m1.ChatID)
	if err != nil || ch == nil || ch.LastMessageID != "m1" {
		t.Fatalf("expected chat last message reverted to m1, got: %+v", ch)
	}

	// Mark deleted hides from FTS5.
	if err := st.MarkMessageDeleted(ctx, m1.ChatID, m1.ID); err != nil {
		t.Fatalf("MarkMessageDeleted: %v", err)
	}
	hits, err = st.SearchMessages(ctx, "istanbul", "", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("deleted message should not appear in FTS5: %+v", hits)
	}

	// Pin / mute / archive.
	if err := st.SetChatPinned(ctx, m1.ChatID, 300); err != nil {
		t.Fatalf("SetChatPinned: %v", err)
	}
	if err := st.SetChatMuted(ctx, m1.ChatID, 9999999999); err != nil {
		t.Fatalf("SetChatMuted: %v", err)
	}
	if err := st.SetChatArchived(ctx, m1.ChatID, true); err != nil {
		t.Fatalf("SetChatArchived: %v", err)
	}
	ch, _ = st.GetChat(ctx, m1.ChatID)
	if !ch.Archived || ch.Pinned != 0 || ch.MuteUntil != 9999999999 {
		t.Fatalf("unexpected chat state after pin/mute/archive: %+v", ch)
	}
}

func TestHiddenChatsAndLocalOverrides(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	chatID := "5551234@s.whatsapp.net"
	if err := st.UpdatePushName(ctx, chatID, "Alice"); err != nil {
		t.Fatalf("UpdatePushName: %v", err)
	}
	m1 := Message{ID: "m1", ChatID: chatID, SenderJID: chatID, Timestamp: 100, Type: "text", Body: "Hey"}
	if err := st.UpsertMessage(ctx, m1, nil, false, m1.Body); err != nil {
		t.Fatalf("UpsertMessage: %v", err)
	}

	// Hide chat: excluded from ListChats, still found by SearchChats.
	if err := st.SetChatHidden(ctx, chatID, true); err != nil {
		t.Fatalf("SetChatHidden: %v", err)
	}
	visible, err := st.ListChats(ctx, 0, "", 50)
	if err != nil || len(visible) != 0 {
		t.Fatalf("hidden chat should not appear in ListChats: err=%v chats=%+v", err, visible)
	}
	found, err := st.SearchChats(ctx, "Alice", 20)
	if err != nil || len(found) != 1 || !found[0].Hidden {
		t.Fatalf("hidden chat should appear in SearchChats: err=%v found=%+v", err, found)
	}

	// New incoming message automatically unhides the chat.
	m2 := Message{ID: "m2", ChatID: chatID, SenderJID: chatID, Timestamp: 200, Type: "text", Body: "New msg"}
	if err := st.UpsertMessage(ctx, m2, nil, false, m2.Body); err != nil {
		t.Fatalf("UpsertMessage m2: %v", err)
	}
	visible, err = st.ListChats(ctx, 0, "", 50)
	if err != nil || len(visible) != 1 || visible[0].Hidden {
		t.Fatalf("new message should unhide chat: err=%v chats=%+v", err, visible)
	}

	// Local custom name & avatar overrides.
	if err := st.SetLocalCustomName(ctx, chatID, "Best Friend"); err != nil {
		t.Fatalf("SetLocalCustomName: %v", err)
	}
	if err := st.SetLocalAvatarPath(ctx, chatID, "/tmp/custom.png"); err != nil {
		t.Fatalf("SetLocalAvatarPath: %v", err)
	}
	ch, err := st.GetChat(ctx, chatID)
	if err != nil || ch == nil || ch.Name != "Best Friend" || ch.CustomName != "Best Friend" || !ch.HasCustomAvatar {
		t.Fatalf("expected custom name & avatar on chat, got: %+v (err=%v)", ch, err)
	}
	msgs, err := st.ListMessages(ctx, chatID, 0, "", 10)
	if err != nil || len(msgs) != 2 || msgs[0].SenderName != "Best Friend" {
		t.Fatalf("expected custom sender name in ListMessages, got: %+v (err=%v)", msgs, err)
	}

	// Clearing custom name reverts to WhatsApp push name.
	if err := st.SetLocalCustomName(ctx, chatID, ""); err != nil {
		t.Fatalf("clear SetLocalCustomName: %v", err)
	}
	ch, _ = st.GetChat(ctx, chatID)
	if ch.Name != "Alice" || ch.CustomName != "" || !ch.HasCustomAvatar {
		t.Fatalf("expected reverted name with avatar still set, got: %+v", ch)
	}
}
