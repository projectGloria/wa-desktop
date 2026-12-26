package media

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wa-desktop/internal/store"
)

func TestPreviewsForSitesThatHideFromBrowsers(t *testing.T) {
	const post = "https://www.reddit.com/r/pics/comments/92dd8/test_post/"
	m, st, _ := newTestMedia(t)
	online := true
	m.linkHTTPCli = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		reply := func(status int, kind, body string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		previewer := strings.HasPrefix(r.UserAgent(), "WhatsApp/")
		switch {
		case !online:
			return nil, io.ErrUnexpectedEOF
		case r.URL.Path == "/r/pics/s/share":
			resp, err := reply(http.StatusFound, "text/html", "")
			resp.Header.Set("Location", post+"?share_id=x")
			return resp, err
		case r.URL.Path == "/oembed":
			if got := r.URL.Query().Get("url"); got != post {
				t.Errorf("asked reddit about %q", got)
			}
			return reply(200, "application/json", `{"title":"Test post","author_name":"someone"}`)
		case r.URL.Host == "x.com" && previewer, r.URL.Host == "www.reddit.com" && previewer:
			return reply(200, "text/html", `<meta property="og:title" content="Generic"><meta property="og:description" content="Text">`)
		case r.URL.Host == "browsers.example" && !previewer:
			return reply(200, "text/html", `<meta property="og:title" content="For browsers"><meta property="og:description" content="Text">`)
		case r.URL.Host == "browsers.example":
			return reply(403, "text/html", "")
		}
		return reply(200, "text/html", "<title>JavaScript required</title>")
	})}
	ctx := context.Background()
	for link, want := range map[string][2]string{
		"https://www.reddit.com/r/pics/s/share": {"Test post", "r/pics · u/someone"},
		"https://x.com/jack/status/20":          {"Generic", "Text"},
		"https://browsers.example/":             {"For browsers", "Text"},
	} {
		// What an earlier version saved, before it could read these sites.
		if err := st.UpsertLinkPreview(ctx, store.LinkPreview{URL: link, Title: "Empty", FetchedAt: time.Now().Add(-time.Hour).Unix()}); err != nil {
			t.Fatal(err)
		}
		lp, err := m.FetchLinkPreview(ctx, link)
		if err != nil || lp.Title != want[0] || lp.Description != want[1] {
			t.Errorf("%s: got %+v, %v", link, lp, err)
		}
	}

	// Without a connection, an old preview is better than none.
	online = false
	if err := st.UpsertLinkPreview(ctx, store.LinkPreview{URL: "https://x.com/old", Title: "Kept", FetchedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if lp, err := m.FetchLinkPreview(ctx, "https://x.com/old"); err != nil || lp.Title != "Kept" {
		t.Errorf("offline: got %+v, %v", lp, err)
	}
}

func TestImageSizeReadsWebP(t *testing.T) {
	riff := func(kind string, body ...byte) []byte {
		return append([]byte("RIFF\x00\x00\x00\x00WEBP"+kind+"\x00\x00\x00\x00"), append(body, make([]byte, 16)...)...)
	}
	for name, raw := range map[string][]byte{
		"VP8X": riff("VP8X", 0, 0, 0, 0, 0xFF, 4, 0, 0xCF, 2, 0),
		"VP8 ": riff("VP8 ", 0, 0, 0, 0x9D, 1, 0x2A, 0, 5, 0xD0, 2),
		"VP8L": riff("VP8L", 0x2F, 0xFF, 0xC4, 0xB3, 0),
	} {
		if w, h := imageSize(raw); w != 1280 || h != 720 {
			t.Errorf("%s: got %dx%d", name, w, h)
		}
	}
	if w, h := imageSize([]byte("RIFF")); w != 0 || h != 0 {
		t.Errorf("short file: got %dx%d", w, h)
	}
}
