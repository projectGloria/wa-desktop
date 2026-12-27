package media

import (
	"os"
	"path/filepath"
	"testing"

	"wa-desktop/internal/store"
)

func TestSuggestedFilename(t *testing.T) {
	for _, test := range []struct{ name, kind, mime, want string }{
		{"", "image", "image/jpeg", "WhatsApp image.jpg"},
		{"", "sticker", "image/webp", "WhatsApp sticker.webp"},
		{"", "video", "video/mp4", "WhatsApp video.mp4"},
		{"voice", "audio", "audio/ogg; codecs=opus", "voice.ogg"},
		{`..\folder/report:1.pdf`, "document", "application/pdf", "report_1.pdf"},
		{"archive.7z", "document", "application/octet-stream", "archive.7z"},
	} {
		if got := suggestedFilename(test.name, test.kind, test.mime); got != test.want {
			t.Errorf("suggestedFilename(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestSaveAs(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(filepath.Join(dir, "cache"), st, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	fb := &fakeBackend{payload: []byte("original")}
	mgr.SetBackend(fb)
	msg := store.Message{ChatID: "chat", ID: "id", Type: "document", FromMe: true, Timestamp: 100}
	rec := &store.MediaRecord{ChatID: msg.ChatID, MessageID: msg.ID, Mime: "text/plain", FileName: "notes.txt", DirectPath: "/file", Status: "pending"}
	if err := st.UpsertMessage(ctx, msg, rec, false, "notes.txt"); err != nil {
		t.Fatal(err)
	}
	ok, err := mgr.SaveAs(ctx, msg.ChatID, msg.ID, func(string) (string, error) { return "", nil })
	if err != nil || ok || fb.downloads.Load() != 0 {
		t.Fatalf("cancel: saved=%v downloads=%d err=%v", ok, fb.downloads.Load(), err)
	}
	dst := filepath.Join(dir, "copy.txt")
	for range 2 {
		ok, err := mgr.SaveAs(ctx, msg.ChatID, msg.ID, func(name string) (string, error) {
			if name != rec.FileName {
				t.Fatalf("unexpected name %q", name)
			}
			return dst, nil
		})
		if err != nil || !ok {
			t.Fatalf("saved=%v err=%v", ok, err)
		}
		if data, err := os.ReadFile(dst); err != nil || string(data) != "original" {
			t.Fatalf("saved %q, err=%v", data, err)
		}
		if err := os.WriteFile(dst, []byte("edited"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n := fb.downloads.Load(); n != 1 {
		t.Fatalf("expected one download, got %d", n)
	}
}
