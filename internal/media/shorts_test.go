package media

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"wa-desktop/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShortsUseVerticalThumbnail(t *testing.T) {
	const link = "https://youtube.com/shorts/abcDEF12345"
	for _, vertical := range []bool{true, false} {
		m, st, _ := newTestMedia(t)
		// Cached before vertical pictures existed.
		if err := st.UpsertLinkPreview(context.Background(), store.LinkPreview{
			URL: link, Title: "Old", ImageURL: "https://i.ytimg.com/vi/abcDEF12345/hq2.jpg", FetchedAt: time.Now().Unix(),
		}); err != nil {
			t.Fatal(err)
		}
		requests := 0
		m.linkHTTPCli = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			status, kind, body := http.StatusOK, "application/json", []byte(`{"title":"New","author_name":"Someone","thumbnail_url":"https://i.ytimg.com/vi/abcDEF12345/hq2.jpg"}`)
			if r.URL.Host == "i.ytimg.com" {
				size := image.Rect(0, 0, 480, 360)
				if strings.HasSuffix(r.URL.Path, "/oardefault.jpg") {
					size = image.Rect(0, 0, 1080, 1920)
					if !vertical {
						status = http.StatusNotFound
					}
				}
				var buf bytes.Buffer
				_ = jpeg.Encode(&buf, image.NewRGBA(size), nil)
				kind, body = "image/jpeg", buf.Bytes()
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
		})}

		lp, err := m.FetchLinkPreview(context.Background(), link)
		if err != nil || lp.Title != "New" || !lp.HasImage {
			t.Fatalf("vertical=%v: got %+v, %v", vertical, lp, err)
		}
		f, err := os.Open(lp.ImagePath)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _, err := image.DecodeConfig(f)
		_ = f.Close()
		want := [2]int{480, 360}
		if vertical {
			want = [2]int{540, 960}
		}
		if err != nil || [2]int{cfg.Width, cfg.Height} != want {
			t.Fatalf("vertical=%v: got %dx%d, %v", vertical, cfg.Width, cfg.Height, err)
		}

		before := requests
		if _, err := m.FetchLinkPreview(context.Background(), link); err != nil || requests != before {
			t.Fatalf("vertical=%v: fetched again (%d requests), %v", vertical, requests-before, err)
		}
	}
}
