package wa

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUploadReportsEncryptedRequestBytes(t *testing.T) {
	payload := bytes.Repeat([]byte("media"), 32768)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, payload) {
			t.Error("upload body changed")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	counts := make(chan int64, 1024)
	report := func(sent, total int64) {
		if total != int64(len(payload)) {
			t.Errorf("unexpected total %d", total)
		}
		counts <- sent
	}
	req, err := http.NewRequestWithContext(context.WithValue(context.Background(), progressKey{}, report), "POST", server.URL, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Transport: progressTransport{server.Client().Transport}}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	close(counts)
	var previous int64
	for n := range counts {
		if n <= previous {
			t.Fatalf("progress went from %d to %d", previous, n)
		}
		previous = n
	}
	if previous != int64(len(payload)) {
		t.Fatalf("last byte count %d", previous)
	}
}
