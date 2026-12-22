package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"wa-desktop/internal/store"
)

func TestOwnStickers(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &App{ctx: ctx, cache: st}
	webp := func(tail string) string {
		return base64.StdEncoding.EncodeToString([]byte("RIFF\x10\x00\x00\x00WEBPVP8X" + tail))
	}
	first, err := a.SaveOwnSticker(webp("one"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.SaveOwnSticker(webp("two"))
	if err != nil {
		t.Fatal(err)
	}
	if again, err := a.SaveOwnSticker(webp("one")); err != nil || again != first {
		t.Fatalf("saving the same sticker again: %q, %v", again, err)
	}
	if ids, err := a.ListOwnStickers(); err != nil || len(ids) != 2 || ids[0] != second || ids[1] != first {
		t.Fatalf("list: %v, %v", ids, err)
	}
	for name, bad := range map[string]string{
		"not base64": "%%%",
		"not webp":   base64.StdEncoding.EncodeToString([]byte("<html></html>")),
		"too large":  base64.StdEncoding.EncodeToString(append([]byte("RIFF\x10\x00\x00\x00WEBPVP8X"), make([]byte, maxOwnStickerBytes)...)),
	} {
		if _, err := a.SaveOwnSticker(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	get := func(id string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		a.mediaHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/media/own-sticker?id="+id, nil))
		return rec
	}
	if rec := get(first); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("serve: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if err := a.DeleteOwnSticker(first); err != nil {
		t.Fatal(err)
	}
	if rec := get(first); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted sticker still served: %d", rec.Code)
	}
	if err := st.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, err := a.ListOwnStickers(); err != nil || len(ids) != 0 {
		t.Fatalf("logout kept stickers: %v, %v", ids, err)
	}
}
