package store

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestClearLeavesNoMessageText(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(ctx, filepath.Join(dir, "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := range 300 {
		msg := Message{ID: fmt.Sprint("m", i), ChatID: "c", SenderJID: "c", Timestamp: int64(i + 1), Type: "text", Body: "zebrasecret word"}
		if err := st.UpsertMessage(ctx, msg, nil, false, msg.Body); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("zebrasecret")) {
			t.Errorf("%s still contains message text", f.Name())
		}
	}
	// The store and its search index must keep working for the next account.
	msg := Message{ID: "new", ChatID: "c", SenderJID: "c", Timestamp: 1, Type: "text", Body: "fresh"}
	if err := st.UpsertMessage(ctx, msg, nil, false, msg.Body); err != nil {
		t.Fatal(err)
	}
	if hits, err := st.SearchMessages(ctx, "fresh", "", 10); err != nil || len(hits) != 1 {
		t.Fatalf("search after clear: %v, %v", hits, err)
	}
}

func TestListMessagesCapsLargeLimits(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var batch []Message
	for i := range 250 {
		batch = append(batch, Message{ID: fmt.Sprint("m", i), ChatID: "c", Timestamp: int64(i + 1), Type: "text", Body: "x"})
	}
	if err := st.UpsertHistoryBatch(ctx, nil, batch, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ListMessages(ctx, "c", 0, "", 230); err != nil || len(got) != 200 {
		t.Fatalf("got %d messages, %v", len(got), err)
	}
}
