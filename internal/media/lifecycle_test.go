package media

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestThumbnailOnlyEviction(t *testing.T) {
	m, _, _ := newTestMedia(t)
	m.mu.Lock()
	m.maxBytes = 32
	m.mu.Unlock()
	if _, err := m.SaveThumbnail("chat", "one", make([]byte, 64)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if m.Stats().UsedBytes <= 32 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("thumbnail alone exceeded limit")
}

func TestLogoutDrainsLinkWorker(t *testing.T) {
	m, st, _ := newTestMedia(t)
	started := make(chan struct{}, 1)
	m.linkHTTPCli = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	const url = "https://example.org/account"
	done := make(chan struct{})
	go func() { defer close(done); _, _ = m.FetchLinkPreview(context.Background(), url) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	if err := m.ClearAll(); err != nil {
		t.Fatal(err)
	}
	<-done
	if got, err := st.GetLinkPreview(context.Background(), url); err != nil || got != nil {
		t.Fatalf("old preview persisted: %+v %v", got, err)
	}
}
