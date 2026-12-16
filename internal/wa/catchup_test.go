package wa

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

func TestCatchUpNotificationsAndLoading(t *testing.T) {
	ctx := context.Background()
	cache, err := store.Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	var seen []MessageEvent
	m := &Manager{cache: cache, cb: Callbacks{OnMessage: func(e MessageEvent) { seen = append(seen, e) }}}
	m.setStatus(Status{State: StateOnline})
	chat := types.NewJID("123", types.DefaultUserServer)
	deliver := func(id string, notify bool) {
		t.Helper()
		m.handleEvent(nil, &events.Message{
			Info:    types.MessageInfo{ID: id, Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: chat, Sender: chat}},
			Message: &waE2E.Message{Conversation: proto.String(id)},
		})
		if len(seen) == 0 || seen[len(seen)-1].MessageID != id || seen[len(seen)-1].Notify != notify {
			t.Fatalf("unexpected notification for %s: %+v", id, seen)
		}
		got, err := cache.GetMessage(ctx, chat.String(), id)
		if err != nil || got == nil {
			t.Fatalf("message %s missing: %v", id, err)
		}
	}
	deliver("missed", false)
	m.updateStatus(func() { m.historyPending++ })
	m.handleEvent(nil, &events.OfflineSyncCompleted{})
	if !m.Status().Syncing {
		t.Fatal("finished before history was saved")
	}
	m.updateStatus(func() { m.historyPending-- })
	if m.Status().Syncing {
		t.Fatal("still loading after catch-up")
	}
	deliver("live", true)
	m.setStatus(Status{State: StateOffline})
	m.handleEvent(nil, &events.OfflineSyncPreview{})
	deliver("replayed", false)
	// Connected is dispatched asynchronously and may follow the empty-queue marker.
	m.handleEvent(nil, &events.OfflineSyncCompleted{})
	m.setStatus(Status{State: StateOnline})
	if m.Status().Syncing {
		t.Fatal("empty backlog left the loading screen active")
	}
}
