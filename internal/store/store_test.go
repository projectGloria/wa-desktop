package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStoreCRUDAndCursorPagination(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	if err := st.UpdatePushName(ctx, "111@s.whatsapp.net", "Alice"); err != nil {
		t.Fatalf("UpdatePushName failed: %v", err)
	}
	if err := st.UpdatePresence(ctx, "111@s.whatsapp.net", true, 1700000100); err != nil {
		t.Fatalf("UpdatePresence failed: %v", err)
	}

	// Insert 3 messages into a chat
	msgs := []Message{
		{ID: "m1", ChatID: "111@s.whatsapp.net", SenderJID: "111@s.whatsapp.net", Timestamp: 100, Type: "text", Body: "first"},
		{ID: "m2", ChatID: "111@s.whatsapp.net", SenderJID: "me@s.whatsapp.net", FromMe: true, Timestamp: 200, Type: "text", Body: "second", Status: "sent"},
		{ID: "m3", ChatID: "111@s.whatsapp.net", SenderJID: "111@s.whatsapp.net", Timestamp: 300, Type: "text", Body: "third"},
	}
	for _, m := range msgs {
		if err := st.UpsertMessage(ctx, m, nil, false, m.Body); err != nil {
			t.Fatalf("UpsertMessage %s failed: %v", m.ID, err)
		}
	}

	// Receipts must upgrade but never downgrade
	if err := st.UpdateReceipts(ctx, "111@s.whatsapp.net", []string{"m2"}, "read"); err != nil {
		t.Fatalf("UpdateReceipts read failed: %v", err)
	}
	if err := st.UpdateReceipts(ctx, "111@s.whatsapp.net", []string{"m2"}, "delivered"); err != nil {
		t.Fatalf("UpdateReceipts delivered failed: %v", err)
	}

	// Page 1 (latest 2 messages, returned chronologically)
	page1, err := st.ListMessages(ctx, "111@s.whatsapp.net", 0, "", 2)
	if err != nil {
		t.Fatalf("ListMessages page1 failed: %v", err)
	}
	if len(page1) != 2 || page1[0].ID != "m2" || page1[1].ID != "m3" {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if page1[0].Status != "read" {
		t.Fatalf("expected status 'read', got %q", page1[0].Status)
	}

	// Page 2 (cursor before m2)
	page2, err := st.ListMessages(ctx, "111@s.whatsapp.net", page1[0].Timestamp, page1[0].ID, 2)
	if err != nil {
		t.Fatalf("ListMessages page2 failed: %v", err)
	}
	if len(page2) != 1 || page2[0].ID != "m1" {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Chats list resolves contact push_name
	chats, err := st.ListChats(ctx, 0, "", 10)
	if err != nil {
		t.Fatalf("ListChats failed: %v", err)
	}
	if len(chats) != 1 || chats[0].Name != "Alice" || chats[0].UnreadCount != 2 {
		t.Fatalf("unexpected chats: %+v", chats)
	}

	// Contact presence check
	ct, err := st.GetContact(ctx, "111@s.whatsapp.net")
	if err != nil || ct == nil || !ct.Online || ct.PushName != "Alice" {
		t.Fatalf("unexpected contact: %+v err=%v", ct, err)
	}
}
