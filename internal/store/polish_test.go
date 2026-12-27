package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAdjacentMedia(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, msg := range []Message{
		{ChatID: "chat", ID: "z", Timestamp: 11, Type: "image"},
		{ChatID: "other", ID: "other", Timestamp: 11, Type: "image"},
		{ChatID: "chat", ID: "gone", Timestamp: 11, Type: "image", Deleted: true},
		{ChatID: "chat", ID: "expired", Timestamp: 11, Type: "image", ExpiresAt: 12},
		{ChatID: "chat", ID: "voice", Timestamp: 11, Type: "audio"},
		{ChatID: "chat", ID: "a", Timestamp: 11, Type: "video"},
		{ChatID: "chat", ID: "old", Timestamp: 10, Type: "image"},
	} {
		md := &MediaRecord{ChatID: msg.ChatID, MessageID: msg.ID, Status: "pending"}
		if err := st.UpsertMessage(ctx, msg, md, false, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		from, want string
		newer      bool
	}{{"z", "a", true}, {"a", "z", false}, {"z", "old", false}, {"old", "", false}, {"a", "", true}} {
		got, err := st.AdjacentMedia(ctx, "chat", tc.from, tc.newer)
		if err != nil || (got == nil) != (tc.want == "") || (got != nil && got.ID != tc.want) {
			t.Errorf("adjacent %+v: got %+v, err %v", tc, got, err)
		}
	}
}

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

func TestSecurityAndIntegrityFixes(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	chatID := "c1@s.whatsapp.net"
	msg := Message{ID: "m1", ChatID: chatID, SenderJID: chatID, FromMe: true, Timestamp: 100, Type: "text", Body: "secret", Status: "read"}
	if err := st.UpsertMessage(ctx, msg, nil, false, msg.Body); err != nil {
		t.Fatalf("UpsertMessage: %v", err)
	}

	// Status should not downgrade from read to sent.
	if err := st.UpdateMessageStatus(ctx, chatID, "m1", "sent", 101); err != nil {
		t.Fatalf("UpdateMessageStatus: %v", err)
	}
	got, err := st.GetMessage(ctx, chatID, "m1")
	if err != nil || got == nil || got.Status != "read" {
		t.Fatalf("expected status to remain 'read', got %+v (err=%v)", got, err)
	}

	// Revoked message body should not resurrect on re-delivery.
	if err := st.MarkMessageDeleted(ctx, chatID, "m1"); err != nil {
		t.Fatalf("MarkMessageDeleted: %v", err)
	}
	if err := st.UpsertMessage(ctx, msg, nil, false, msg.Body); err != nil {
		t.Fatalf("re-upsert deleted message: %v", err)
	}
	got, _ = st.GetMessage(ctx, chatID, "m1")
	if got == nil || !got.Deleted || got.Body != "" {
		t.Fatalf("expected deleted message body to stay empty, got %+v", got)
	}

	// TotalUnread should exclude hidden chats.
	hiddenChat := "hidden@s.whatsapp.net"
	_ = st.UpsertMessage(ctx, Message{ID: "h1", ChatID: hiddenChat, SenderJID: hiddenChat, Timestamp: 200, Type: "text", Body: "hi"}, nil, false, "hi")
	_ = st.SetChatHidden(ctx, hiddenChat, true)
	if unread, err := st.TotalUnread(ctx); err != nil || unread != 0 {
		t.Fatalf("expected TotalUnread=0 with hidden chat, got %d (err=%v)", unread, err)
	}

	// UpsertReaction should ignore older timestamps.
	_ = st.UpsertReaction(ctx, chatID, "m1", "u1@s.whatsapp.net", "❤️", 200)
	_ = st.UpsertReaction(ctx, chatID, "m1", "u1@s.whatsapp.net", "👍", 150)
	rxns, _ := st.ListReactionsForMessage(ctx, chatID, "m1")
	if len(rxns) != 1 || rxns[0].Emoji != "❤️" {
		t.Fatalf("expected newer reaction preserved, got %+v", rxns)
	}

	// buildFTSQuery should strip NUL bytes and SearchChats should escape wildcards.
	if q := buildFTSQuery("hello\x00world"); q != `"helloworld"*` {
		t.Fatalf("unexpected FTS query: %q", q)
	}
	if res, err := st.SearchChats(ctx, "%", 10); err != nil || len(res) != 0 {
		t.Fatalf("expected wildcard %% search to match 0 chats, got %d (err=%v)", len(res), err)
	}
}

func TestUXFeaturesStore(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	chatID := "grp@g.us"
	// Original photo message + reply to it
	orig := Message{ID: "p1", ChatID: chatID, SenderJID: "u1@s.whatsapp.net", Timestamp: 100, Type: "image", Body: "pic"}
	origMedia := &MediaRecord{MessageID: "p1", ChatID: chatID, Mime: "image/jpeg", ThumbPath: "/tmp/p1.jpg", Status: "ready"}
	if err := st.UpsertMessage(ctx, orig, origMedia, true, "[Photo] pic"); err != nil {
		t.Fatalf("upsert orig: %v", err)
	}
	rep := Message{ID: "r1", ChatID: chatID, SenderJID: "u2@s.whatsapp.net", FromMe: true, Timestamp: 110, Type: "text", Body: "nice", ReplyToID: "p1", ReplyToPreview: "[Photo] pic", Status: "sent"}
	if err := st.UpsertMessage(ctx, rep, nil, true, "nice"); err != nil {
		t.Fatalf("upsert reply: %v", err)
	}

	gotRep, err := st.GetMessage(ctx, chatID, "r1")
	if err != nil || gotRep == nil || gotRep.ReplyToType != "image" || !gotRep.ReplyToHasThumb {
		t.Fatalf("expected ReplyToType=image & ReplyToHasThumb=true, got %+v (err=%v)", gotRep, err)
	}

	// Receipts & GetMessageInfo
	if err := st.UpsertMessageReceipts(ctx, chatID, []string{"r1"}, "u1@s.whatsapp.net", "delivered", 115); err != nil {
		t.Fatalf("upsert delivered: %v", err)
	}
	if err := st.UpsertMessageReceipts(ctx, chatID, []string{"r1"}, "u1@s.whatsapp.net", "read", 120); err != nil {
		t.Fatalf("upsert read: %v", err)
	}
	_ = st.UpsertReaction(ctx, chatID, "r1", "u1@s.whatsapp.net", "🔥", 125)
	info, err := st.GetMessageInfo(ctx, chatID, "r1")
	if err != nil || info == nil || len(info.Receipts) != 1 || info.Receipts[0].DeliveredAt != 115 || info.Receipts[0].ReadAt != 120 || len(info.Reactions) != 1 {
		t.Fatalf("unexpected GetMessageInfo: %+v (err=%v)", info, err)
	}

	// Link previews & ListChatMedia
	if err := st.UpsertLinkPreview(ctx, LinkPreview{URL: "https://youtu.be/abc", Domain: "youtu.be", Title: "Video", FetchedAt: 200}); err != nil {
		t.Fatalf("upsert link preview: %v", err)
	}
	lp, err := st.GetLinkPreview(ctx, "https://youtu.be/abc")
	if err != nil || lp == nil || lp.Title != "Video" {
		t.Fatalf("unexpected GetLinkPreview: %+v (err=%v)", lp, err)
	}
	_ = st.UpsertMessage(ctx, Message{ID: "l1", ChatID: chatID, SenderJID: "u1@s.whatsapp.net", Timestamp: 130, Type: "text", Body: "watch https://youtu.be/abc"}, nil, true, "watch")
	links, err := st.ListChatMedia(ctx, chatID, "links", 10)
	if err != nil || len(links) != 1 || links[0].ID != "l1" {
		t.Fatalf("unexpected ListChatMedia(links): %+v (err=%v)", links, err)
	}
	mediaList, err := st.ListChatMedia(ctx, chatID, "media", 10)
	if err != nil || len(mediaList) != 1 || mediaList[0].ID != "p1" {
		t.Fatalf("unexpected ListChatMedia(media): %+v (err=%v)", mediaList, err)
	}
}
