package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"wa-desktop/internal/store"
)

func newTestMedia(t *testing.T) (*Manager, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, "media")
	m, err := NewManager(base, st, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(); _ = st.Close() })
	return m, st, base
}

func TestClearAllRemovesEveryAccountFile(t *testing.T) {
	m, _, base := newTestMedia(t)
	dirs := []string{"files", "thumbs", "avatars", "custom-avatars"}
	for _, d := range dirs {
		if err := os.WriteFile(filepath.Join(base, d, "x.jpg"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	running := m.opCtx()
	if err := m.ClearAll(); err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if left, _ := os.ReadDir(filepath.Join(base, d)); len(left) != 0 {
			t.Errorf("%s still has %d files", d, len(left))
		}
	}
	if running.Err() == nil || m.opCtx().Err() != nil {
		t.Fatal("running downloads must stop and later ones must work")
	}
}

func TestQuotedThumbnailIsServed(t *testing.T) {
	m, _, _ := newTestMedia(t)
	if _, err := m.SaveThumbnail("c", "quote:m1", []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"quote:m1": http.StatusOK, "quote:../m1": http.StatusNotFound} {
		rec := httptest.NewRecorder()
		m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/media/thumb?chat=c&id="+id, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", id, rec.Code, want)
		}
	}
}

func TestInterruptedDownloadIsRetryable(t *testing.T) {
	ctx := context.Background()
	m, st, base := newTestMedia(t)
	thumb, _ := m.SaveThumbnail("c", "m1", []byte("jpeg"))
	msg := store.Message{ID: "m1", ChatID: "c", Timestamp: 1, Type: "image"}
	if err := st.UpsertMessage(ctx, msg, &store.MediaRecord{MessageID: "m1", ChatID: "c", Status: "downloading", ThumbPath: thumb}, false, ""); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewManager(base, st, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := st.ClearThumbPaths(ctx, []string{thumb}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetMedia(ctx, "c", "m1"); err != nil || got.Record.Status != "pending" || got.Record.ThumbPath != "" {
		t.Fatalf("unexpected media: %+v, %v", got, err)
	}
}

func TestLinkThumbRejectsHugeDimensions(t *testing.T) {
	m, _, _ := newTestMedia(t)
	var small bytes.Buffer
	if err := png.Encode(&small, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	huge := bytes.Clone(small.Bytes())
	binary.BigEndian.PutUint32(huge[16:], 30000)
	binary.BigEndian.PutUint32(huge[20:], 30000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/huge" {
			_, _ = w.Write(huge)
			return
		}
		_, _ = w.Write(small.Bytes())
	}))
	defer srv.Close()
	if _, err := m.downloadLinkThumb(context.Background(), srv.Client(), "https://a.test", srv.URL+"/ok"); err != nil {
		t.Fatal(err)
	}
	if path, err := m.downloadLinkThumb(context.Background(), srv.Client(), "https://b.test", srv.URL+"/huge"); err == nil {
		t.Fatalf("stored a 30000x30000 image at %s", path)
	}
}

func TestEmbeddedPrivateAddressesAreBlocked(t *testing.T) {
	for ip, want := range map[string]bool{
		"64:ff9b::7f00:1": false, "64:ff9b::808:808": true, "2002:c0a8:101::1": false,
		"2001:0:1::1": false, "2606:4700::1111": true,
	} {
		if got := isPublicIP(net.ParseIP(ip)); got != want {
			t.Errorf("%s: got %v", ip, got)
		}
	}
}

func TestCachedLinkPreviewNeverFetches(t *testing.T) {
	m, st, _ := newTestMedia(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	m.linkHTTPCli = srv.Client()
	if lp, err := m.CachedLinkPreview(context.Background(), srv.URL); err != nil || lp != nil || hits != 0 {
		t.Fatalf("got %+v, %v after %d requests", lp, err, hits)
	}
	if err := st.UpsertLinkPreview(context.Background(), store.LinkPreview{URL: srv.URL, Title: "Old", FetchedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if lp, err := m.CachedLinkPreview(context.Background(), srv.URL); err != nil || lp == nil || lp.Title != "Old" || hits != 0 {
		t.Fatalf("got %+v, %v after %d requests", lp, err, hits)
	}
}
