package main

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	close(d.ready)
	if code := request(http.MethodPut); code != 410 {
		t.Fatalf("canceled upload: %d", code)
	}
}
