package wa

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"wa-desktop/internal/store"
)

func TestPrepareReply(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := Manager{cache: st}
	out := store.Message{ChatID: "chat"}
	if _, err := m.prepareReply(ctx, &out, "missing", "me"); err == nil {
		t.Fatal("accepted missing target")
	}
	if info, err := m.prepareReply(ctx, &out, "", "me"); err != nil || info != nil {
		t.Fatal("ordinary message got reply context")
	}
	target := store.Message{ID: "id", ChatID: "chat", SenderJID: "alice", Type: "image", Body: "caption"}
	path := filepath.Join(dir, "thumb.jpg")
	thumb := []byte("cached thumbnail")
	if err := os.WriteFile(path, thumb, 0600); err != nil {
		t.Fatal(err)
	}
	md := store.MediaRecord{ChatID: "chat", MessageID: "id", ThumbPath: path, Mime: "image/jpeg"}
	if err := st.UpsertMessage(ctx, target, &md, false, "caption"); err != nil {
		t.Fatal(err)
	}
	info, err := m.prepareReply(ctx, &out, target.ID, "me")
	if err != nil {
		t.Fatal(err)
	}
	img := info.GetQuotedMessage().GetImageMessage()
	if img.GetCaption() != "caption" || !bytes.Equal(img.GetJPEGThumbnail(), thumb) || info.GetParticipant() != "alice" || info.GetStanzaID() != "id" || out.ReplyToPreview != "[Photo] caption" {
		t.Fatalf("unexpected reply: %v, %+v", info, out)
	}
}

func TestQuotedMediaTypes(t *testing.T) {
	md := &store.MessageMedia{IsPTT: true, FileName: "notes.pdf", IsAnimated: true}
	for kind, want := range map[string]string{"audio": "[Voice message]", "video": "[Video] caption", "document": "[Document] notes.pdf", "sticker": "[Sticker]", "text": "caption"} {
		q := quotedContent(&store.Message{Type: kind, Media: md, Body: "caption"}, nil)
		if got := extractQuotedPreview(q); got != want {
			t.Errorf("%s: got %q, want %q", kind, got, want)
		}
	}
}
