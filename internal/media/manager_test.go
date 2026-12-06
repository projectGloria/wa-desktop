package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"wa-desktop/internal/store"
)

type fakeBackend struct {
	downloads atomic.Int32
	payload   []byte
}

func (f *fakeBackend) DownloadMediaToFile(_ context.Context, _ string, _ store.MediaRecord, dst *os.File) error {
	f.downloads.Add(1)
	_, err := dst.Write(f.payload)
	return err
}

func (f *fakeBackend) GetProfilePictureURL(_ context.Context, _ string) (string, error) {
	return "", nil
}

func (f *fakeBackend) SendVoice(_ context.Context, _, _, _ string) (store.Message, error) {
	return store.Message{}, nil
}

func (f *fakeBackend) SendMediaFile(_ context.Context, _, _, _, _, _ string) (store.Message, error) {
	return store.Message{}, nil
}

func TestMediaDownloadServeAndLRU(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmpDir, "cache.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Small maxBytes to test LRU eviction
	mgr, err := NewManager(filepath.Join(tmpDir, "media-cache"), st, 150, nil)
	if err != nil {
		t.Fatalf("new media manager: %v", err)
	}
	fb := &fakeBackend{payload: make([]byte, 100)}
	mgr.SetBackend(fb)

	thumbPath, err := mgr.SaveThumbnail("c1@s.whatsapp.net", "m1", []byte{0xff, 0xd8, 0xff, 0xd9})
	if err != nil || thumbPath == "" {
		t.Fatalf("save thumb failed: %v", err)
	}

	m1 := store.Message{
		ID: "m1", ChatID: "c1@s.whatsapp.net", SenderJID: "c1@s.whatsapp.net",
		Timestamp: 100, Type: "image", Body: "pic 1",
	}
	r1 := &store.MediaRecord{
		MessageID: "m1", ChatID: "c1@s.whatsapp.net", Mime: "image/jpeg",
		ThumbPath: thumbPath, DirectPath: "/v/m1", Status: "pending",
	}
	if err := st.UpsertMessage(ctx, m1, r1, false, "[Photo] pic 1"); err != nil {
		t.Fatalf("upsert m1: %v", err)
	}

	// Serve thumbnail via HTTP handler
	h := mgr.Handler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/thumb?chat=c1@s.whatsapp.net&id=m1", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 4 {
		t.Fatalf("expected 200 and 4 bytes for thumb, got %d (%d bytes)", rec.Code, rec.Body.Len())
	}

	// Download m1 via EnsureDownloaded
	p1, err := mgr.EnsureDownloaded(ctx, "c1@s.whatsapp.net", "m1")
	if err != nil {
		t.Fatalf("download m1: %v", err)
	}
	if _, err := os.Stat(p1); err != nil {
		t.Fatalf("expected downloaded file at %s: %v", p1, err)
	}

	// Second call should hit cache without downloading again
	if _, err := mgr.EnsureDownloaded(ctx, "c1@s.whatsapp.net", "m1"); err != nil {
		t.Fatalf("second download m1: %v", err)
	}
	if fb.downloads.Load() != 1 {
		t.Fatalf("expected 1 download call, got %d", fb.downloads.Load())
	}

	// Serve file via HTTP handler
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/media/file?chat=c1@s.whatsapp.net&id=m1", nil)
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Body.Len() != 100 {
		t.Fatalf("expected 200 and 100 bytes for file, got %d (%d bytes)", rec2.Code, rec2.Body.Len())
	}

	// Ensure m2 has newer last_accessed and triggers LRU eviction of m1 (100+100 > 150)
	time.Sleep(1100 * time.Millisecond)
	m2 := store.Message{
		ID: "m2", ChatID: "c1@s.whatsapp.net", SenderJID: "c1@s.whatsapp.net",
		Timestamp: 200, Type: "image", Body: "pic 2",
	}
	r2 := &store.MediaRecord{
		MessageID: "m2", ChatID: "c1@s.whatsapp.net", Mime: "image/jpeg",
		DirectPath: "/v/m2", Status: "pending",
	}
	if err := st.UpsertMessage(ctx, m2, r2, false, "[Photo] pic 2"); err != nil {
		t.Fatalf("upsert m2: %v", err)
	}
	if _, err := mgr.EnsureDownloaded(ctx, "c1@s.whatsapp.net", "m2"); err != nil {
		t.Fatalf("download m2: %v", err)
	}
	mgr.evictIfNeeded()

	got1, err := st.GetMedia(ctx, "c1@s.whatsapp.net", "m1")
	if err != nil || got1 == nil {
		t.Fatalf("get m1 after eviction: %v", err)
	}
	if got1.Record.Status != "pending" {
		t.Fatalf("expected m1 evicted back to pending, got %q", got1.Record.Status)
	}
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("expected evicted file removed from disk")
	}
}

func TestSecurityExtensionsAndContentDisposition(t *testing.T) {
	for _, mime := range []string{"application/x-msdownload", "application/hta", "text/javascript", "text/html", "image/svg+xml"} {
		if ext := extFromMime(mime); ext != ".bin" {
			t.Fatalf("expected .bin for %q, got %q", mime, ext)
		}
	}

	ctx := context.Background()
	tmpDir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmpDir, "cache.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	mgr, err := NewManager(filepath.Join(tmpDir, "media-cache"), st, 10<<20, nil)
	if err != nil {
		t.Fatalf("new media manager: %v", err)
	}
	defer mgr.Close()

	fb := &fakeBackend{payload: []byte(`<svg onload="alert(1)"></svg>`)}
	mgr.SetBackend(fb)

	msg := store.Message{ID: "svg1", ChatID: "c1@s.whatsapp.net", SenderJID: "c1@s.whatsapp.net", Timestamp: 100, Type: "document"}
	recMedia := &store.MediaRecord{
		MessageID: "svg1", ChatID: "c1@s.whatsapp.net", Mime: "image/svg+xml",
		DirectPath: "/v/svg1", Status: "pending",
	}
	if err := st.UpsertMessage(ctx, msg, recMedia, false, "[Document]"); err != nil {
		t.Fatalf("upsert svg1: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/file?chat=c1@s.whatsapp.net&id=svg1&auto=1", nil)
	mgr.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("expected application/octet-stream, got %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "attachment" {
		t.Fatalf("expected Content-Disposition attachment, got %q", cd)
	}
	if nosniff := rec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("expected nosniff, got %q", nosniff)
	}
}
