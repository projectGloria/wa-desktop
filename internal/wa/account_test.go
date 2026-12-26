package wa

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

func TestFailedCleanupPreventsPairing(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m, err := NewManager(ctx, filepath.Join(dir, "session"), s, Callbacks{OnClearMedia: func() error { return errors.New("locked file") }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Logout(ctx); err == nil {
		t.Fatal("logout should report failure")
	}
	if err = m.RequestNewQR(ctx); err == nil || m.client != nil || m.CurrentQR().Event != "error" {
		t.Fatal("paired over failed cleanup")
	}
	if _, pending, err := s.Account(ctx); err != nil || !pending {
		t.Fatal("missing durable marker", err)
	}
	m.cb.OnClearMedia = nil
	if err = m.PrepareCache(ctx); err != nil {
		t.Fatal(err)
	}
	if _, pending, err := s.Account(ctx); err != nil || pending {
		t.Fatal("cleanup retry failed", err)
	}
}

func TestDisappearingDeadline(t *testing.T) {
	jid := types.NewJID("100", types.DefaultUserServer)
	now := time.Now()
	e := &events.Message{IsEphemeral: true, Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: jid, Sender: jid}, Timestamp: now, ID: "x"}, Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("temporary"), ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(60)}}}}
	m, _, _, _, ok := parseMessageEvent(e)
	if !ok || m.ExpiresAt != now.Unix()+60 {
		t.Fatalf("missing deadline %+v", m)
	}
	e.Info.Timestamp = now.Add(-time.Minute * 2)
	if _, _, _, _, ok = parseMessageEvent(e); ok {
		t.Fatal("imported expired message")
	}
	e.Message.ExtendedTextMessage.ContextInfo = nil
	if _, _, _, _, ok = parseMessageEvent(e); ok {
		t.Fatal("retained unbounded disappearing message")
	}
}

func TestDismissedPreview(t *testing.T) {
	m := &Manager{cb: Callbacks{FetchLinkPreview: func(context.Context, string) (*store.LinkPreview, []byte) {
		t.Fatal("unexpected fetch")
		return nil, nil
	}}}
	msg := m.buildOutgoingTextMessage(context.Background(), "https://example.org", nil, false)
	if msg.GetExtendedTextMessage() != nil || msg.GetConversation() == "" {
		t.Fatal("preview attached")
	}
}

func TestOutgoingTimerAndStaleHistory(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	if err := m.cache.SetTimer(ctx, "room", 60, 500); err != nil {
		t.Fatal(err)
	}
	if err := m.cache.SetTimer(ctx, "room", 0, 400); err != nil {
		t.Fatal(err)
	}
	msg := store.Message{ChatID: "room"}
	base := &waE2E.ContextInfo{StanzaID: proto.String("reply")}
	before := time.Now().Unix()
	info, err := m.applyTimer(ctx, &msg, base)
	if err != nil || info.GetExpiration() != 60 || info.GetStanzaID() != "reply" || msg.ExpiresAt < before+60 || base.GetExpiration() != 0 {
		t.Fatalf("incorrect outgoing timer %v %v", info, err)
	}
}
