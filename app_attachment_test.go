package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentConfirmationRequiresCompletedActiveUpload(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	a := &App{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &attachmentDraft{ctx: ctx, cancel: cancel, ready: make(chan struct{})}
	request := func(method string) int {
		w := httptest.NewRecorder()
		a.handleAttachment(w, httptest.NewRequest(method, "/media/attachments/"+id, strings.NewReader("{}")))
		return w.Code
	}
	if code := request(http.MethodPut); code != 410 {
		t.Fatalf("unknown upload: %d", code)
	}
	a.attachments.Store(id, d)
	if code := request(http.MethodPut); code != 409 {
		t.Fatalf("unfinished upload: %d", code)
	}
	if code := request(http.MethodDelete); code != 204 {
		t.Fatalf("cancel: %d", code)
	}
	d.path = filepath.Join(t.TempDir(), "draft")
	if err := os.WriteFile(d.path, []byte("draft"), 0600); err != nil {
		t.Fatal(err)
	}
	close(d.ready)
	if code := request(http.MethodPut); code != 410 {
		t.Fatalf("canceled upload: %d", code)
	}
	if _, err := os.Stat(d.path); !os.IsNotExist(err) {
		t.Fatal("canceled file remains")
	}
}
