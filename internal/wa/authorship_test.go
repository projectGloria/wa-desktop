package wa

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

var (
	alice   = types.NewJID("111", types.DefaultUserServer)
	mallory = types.NewJID("222", types.DefaultUserServer)
	admin   = types.NewJID("333", types.DefaultUserServer)
	group   = types.NewJID("987", types.GroupServer)
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	cache, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	return &Manager{cache: cache}
}

func seedMessage(t *testing.T, m *Manager, chat types.JID, id string, sender types.JID, fromMe bool) {
	t.Helper()
	msg := store.Message{ID: id, ChatID: chat.String(), SenderJID: sender.String(), FromMe: fromMe, Timestamp: 100, Type: "text", Body: "original"}
	if fromMe {
		msg.Status = "sent"
	}
	if err := m.cache.UpsertMessage(context.Background(), msg, nil, chat.Server == types.GroupServer, msg.Body); err != nil {
		t.Fatal(err)
	}
}

func loadMessage(t *testing.T, m *Manager, chat types.JID, id string) store.Message {
	t.Helper()
	msg, err := m.cache.GetMessage(context.Background(), chat.String(), id)
	if err != nil || msg == nil {
		t.Fatalf("load %s: %+v, %v", id, msg, err)
	}
	return *msg
}

// incoming builds an event exactly as whatsmeow dispatches it, including container unwrapping.
func incoming(chat, sender types.JID, id string, raw *waE2E.Message) *events.Message {
	evt := &events.Message{RawMessage: raw, Info: types.MessageInfo{
		ID: id, Timestamp: time.Unix(200, 0),
		MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: chat.Server == types.GroupServer},
	}}
	return evt.UnwrapRaw()
}

func wireEdit(chat types.JID, target, body string) *waE2E.Message {
	return (&whatsmeow.Client{}).BuildEdit(chat, target, &waE2E.Message{Conversation: proto.String(body)})
}

func wireRevoke(target string) *waE2E.Message {
	return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: &waCommon.MessageKey{ID: proto.String(target)},
	}}
}

func TestValidateEdit(t *testing.T) {
	now := time.Unix(10000, 0)
	msg := store.Message{FromMe: true, Type: "text", Body: "before", Timestamp: now.Unix(), Status: "read"}
	if err := validateEdit(&msg, "after", now); err != nil {
		t.Fatal(err)
	}
	for _, mediaType := range []string{"image", "video", "document"} {
		mediaMsg := msg
		mediaMsg.Type = mediaType
		if err := validateEdit(&mediaMsg, "after", now); err != nil {
			t.Errorf("rejected %s caption edit: %v", mediaType, err)
		}
		if err := validateEdit(&mediaMsg, "", now); err != nil {
			t.Errorf("rejected clearing %s caption: %v", mediaType, err)
		}
	}
	for name, change := range map[string]func(*store.Message){
		"incoming": func(m *store.Message) { m.FromMe = false },
		"deleted":  func(m *store.Message) { m.Deleted = true },
		"pending":  func(m *store.Message) { m.Status = "pending" },
		"failed":   func(m *store.Message) { m.Status = "failed" },
		"sticker":  func(m *store.Message) { m.Type = "sticker" },
		"audio":    func(m *store.Message) { m.Type = "audio" },
		"expired":  func(m *store.Message) { m.Timestamp = now.Add(-whatsmeow.EditWindow).Unix() },
	} {
		target := msg
		change(&target)
		if validateEdit(&target, "after", now) == nil {
			t.Errorf("accepted %s edit", name)
		}
	}
	if validateEdit(nil, "after", now) == nil || validateEdit(&msg, "", now) == nil || validateEdit(&msg, msg.Body, now) == nil {
		t.Fatal("accepted missing target, blank or unchanged edit")
	}
}

func TestIncomingEdits(t *testing.T) {
	m := newTestManager(t)
	seedMessage(t, m, group, "alice1", alice, false)
	seedMessage(t, m, alice, "mine", alice, true)

	m.handleMessage(incoming(group, alice, "e1", wireEdit(group, "alice1", "fixed typo")))
	if got := loadMessage(t, m, group, "alice1"); got.Body != "fixed typo" || !got.Edited || got.Timestamp != 100 {
		t.Fatalf("author's edit was not applied: %+v", got)
	}
	m.handleMessage(incoming(group, mallory, "e2", wireEdit(group, "alice1", "forged")))
	if got := loadMessage(t, m, group, "alice1"); got.Body != "fixed typo" {
		t.Fatalf("another member rewrote the message: %+v", got)
	}
	m.handleMessage(incoming(alice, alice, "e3", wireEdit(alice, "mine", "forged")))
	if got := loadMessage(t, m, alice, "mine"); got.Body != "original" || got.Edited {
		t.Fatalf("a contact rewrote our message: %+v", got)
	}
	// Reusing the ID directly, without an edit protocol message, must not work either.
	m.handleMessage(incoming(group, mallory, "alice1", &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{
		Message: &waE2E.Message{Conversation: proto.String("forged")},
	}}))
	if got := loadMessage(t, m, group, "alice1"); got.Body != "fixed typo" {
		t.Fatalf("a reused message ID rewrote the message: %+v", got)
	}
}

func TestIncomingRevokes(t *testing.T) {
	m := newTestManager(t)
	revoked := make(chan string, 4)
	m.cb.OnMessage = func(e MessageEvent) { revoked <- e.MessageID }
	lookedUp := make(chan struct{}, 4)
	m.fetchGroupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		defer func() { lookedUp <- struct{}{} }()
		return &types.GroupInfo{Participants: []types.GroupParticipant{{JID: alice}, {JID: mallory}, {JID: admin, IsAdmin: true}}}, nil
	}
	for _, id := range []string{"own", "forged", "moderated"} {
		seedMessage(t, m, group, id, alice, false)
	}
	seedMessage(t, m, alice, "mine", alice, true)
	expect := func(id string) {
		t.Helper()
		select {
		case got := <-revoked:
			if got != id {
				t.Fatalf("revoked %s, want %s", got, id)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s was not revoked", id)
		}
	}

	m.handleMessage(incoming(group, alice, "r1", wireRevoke("own")))
	expect("own")
	m.handleMessage(incoming(alice, alice, "r2", wireRevoke("mine")))
	m.handleMessage(incoming(group, mallory, "r3", wireRevoke("forged")))
	<-lookedUp
	// The admin's request uses the member list cached by the forged one.
	m.handleMessage(incoming(group, admin, "r4", wireRevoke("moderated")))
	expect("moderated")
	time.Sleep(50 * time.Millisecond)
	if loadMessage(t, m, alice, "mine").Deleted || loadMessage(t, m, group, "forged").Deleted {
		t.Fatal("someone else's message was deleted")
	}
	if !loadMessage(t, m, group, "own").Deleted || !loadMessage(t, m, group, "moderated").Deleted {
		t.Fatal("a legitimate deletion was ignored")
	}
}

func TestReceiptStatus(t *testing.T) {
	m := newTestManager(t)
	updates := make(chan string, 8)
	m.cb.OnReceipt = func(e ReceiptEvent) { updates <- e.Status }
	m.fetchGroupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		lid := types.NewJID("555", types.HiddenUserServer)
		return &types.GroupInfo{Participants: []types.GroupParticipant{{JID: lid, PhoneNumber: alice}, {JID: mallory}}}, nil
	}
	seedMessage(t, m, group, "g", alice, true)
	seedMessage(t, m, alice, "d", alice, true)
	receipt := func(chat, sender types.JID, id string, kind types.ReceiptType) {
		m.handleReceipt(&events.Receipt{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: chat == group},
			MessageIDs:    []string{id}, Timestamp: time.Unix(300, 0), Type: kind,
		})
	}

	receipt(alice, alice, "d", types.ReceiptTypeSender)
	if got := loadMessage(t, m, alice, "d").Status; got != "sent" {
		t.Fatalf("our own device's receipt set status %q", got)
	}
	receipt(alice, alice, "d", types.ReceiptTypeRead)
	if got := loadMessage(t, m, alice, "d").Status; got != "read" || <-updates != "read" {
		t.Fatalf("direct read gave %q", got)
	}

	receipt(group, alice, "g", types.ReceiptTypeRead)
	receipt(group, mallory, "g", types.ReceiptTypeDelivered)
	if got := <-updates; got != "delivered" {
		t.Fatalf("one reader gave %q", got)
	}
	receipt(group, mallory, "g", types.ReceiptTypeRead)
	if got := <-updates; got != "read" {
		t.Fatalf("all readers gave %q", got)
	}
}

func TestHistoryStatus(t *testing.T) {
	for want, in := range map[string]*waWeb.WebMessageInfo{
		"sent": {}, "read": {Status: waWeb.WebMessageInfo_READ.Enum()},
		"delivered": {Status: waWeb.WebMessageInfo_DELIVERY_ACK.Enum()}, "failed": {Status: waWeb.WebMessageInfo_ERROR.Enum()},
	} {
		if got := historyStatus(in); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestForwardContinuesAfterFailure(t *testing.T) {
	var tried []string
	failed := forwardEach([]string{"a", "b", "c"}, func(id string) error {
		tried = append(tried, id)
		if id == "b" {
			return errors.New("offline")
		}
		return nil
	})
	if !slices.Equal(tried, []string{"a", "b", "c"}) || !slices.Equal(failed, []string{"b"}) {
		t.Fatalf("tried %v, failed %v", tried, failed)
	}
}

func TestQRSessionDoesNotDeadlock(t *testing.T) {
	m, err := NewManager(context.Background(), filepath.Join(t.TempDir(), "session.db"), nil, Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.initClient(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.client.InitialAutoReconnect {
		t.Fatal("pairing must report connection errors")
	}
	done := make(chan error, 1)
	go func() {
		_, cancel, _, err := m.beginQRSession()
		if err == nil {
			cancel()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		m.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("starting QR pairing deadlocked")
	}
}
