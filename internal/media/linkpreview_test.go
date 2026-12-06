package media

import (
	"net"
	"testing"
)

func TestLinkPreviewHelpers(t *testing.T) {
	if got := ExtractFirstURL("Check https://www.youtube.com/watch?v=dQw4w9WgXcQ!"); got != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Fatalf("unexpected extracted url: %q", got)
	}
	if _, _, err := NormalizeLinkURL("javascript:alert(1)"); err == nil {
		t.Fatal("expected javascript: scheme to be rejected")
	}
	norm, _, err := NormalizeLinkURL("www.instagram.com/p/abc/")
	if err != nil || norm != "https://www.instagram.com/p/abc/" {
		t.Fatalf("unexpected normalized url: %q (err=%v)", norm, err)
	}

	if isPublicIP(net.ParseIP("127.0.0.1")) || isPublicIP(net.ParseIP("10.0.0.1")) || isPublicIP(net.ParseIP("192.168.1.1")) || isPublicIP(net.ParseIP("169.254.169.254")) {
		t.Fatal("expected private/loopback/link-local IPs to be rejected")
	}
	if !isPublicIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("expected 8.8.8.8 to be public")
	}

	htmlDoc := `<html><head>
		<meta property="og:title" content="Test &amp; Title" />
		<meta property="og:description" content="Desc here" />
		<meta property="og:site_name" content="Example" />
		<meta property="og:image" content="/thumb.jpg" />
	</head></html>`
	meta := parseHTMLMeta(htmlDoc, "https://example.com/post")
	if meta.Title != "Test & Title" || meta.Description != "Desc here" || meta.SiteName != "Example" || meta.ImageURL != "https://example.com/thumb.jpg" {
		t.Fatalf("unexpected parsed meta: %+v", meta)
	}
}
