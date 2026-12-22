package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wa-desktop/internal/store"
)

const (
	linkPreviewCacheTTL = 7 * 24 * time.Hour
	maxLinkHTMLBytes    = 512 << 10
	maxLinkThumbBytes   = 2 << 20
	maxLinkThumbPixels  = 16 << 20
)

var (
	urlExtractRe = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"'\)\]]+`)
	metaTagRe    = regexp.MustCompile(`(?is)<meta\s+[^>]*>`)
	metaAttrRe   = regexp.MustCompile(`(?is)([a-zA-Z0-9_:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	titleTagRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// ExtractFirstURL returns the first http(s) or www URL found in text, or "".
func ExtractFirstURL(text string) string {
	m := urlExtractRe.FindString(text)
	if m == "" {
		return ""
	}
	return trimTrailingPunct(m)
}

func trimTrailingPunct(s string) string {
	return strings.TrimRight(s, ".,;:!?")
}

// NormalizeLinkURL ensures a URL has an http/https scheme and strips fragments.
func NormalizeLinkURL(raw string) (string, *url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, errors.New("empty url")
	}
	if strings.HasPrefix(strings.ToLower(raw), "www.") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", nil, fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", nil, errors.New("missing host")
	}
	u.Scheme = scheme
	u.Fragment = ""
	return u.String(), u, nil
}

var blockedIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

// These ranges carry an IPv4 address that a gateway connects to, so that address is what counts.
var (
	nat64Prefix  = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourPfx = netip.MustParsePrefix("2002::/16")
)

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if addr, ok := netip.AddrFromSlice(ip); ok {
		addr = addr.Unmap()
		if addr.Is6() {
			raw := addr.As16()
			if nat64Prefix.Contains(addr) {
				return isPublicIP(net.IP(raw[12:16]))
			}
			if sixToFourPfx.Contains(addr) {
				return isPublicIP(net.IP(raw[2:6]))
			}
		}
		for _, pfx := range blockedIPPrefixes {
			if pfx.Contains(addr) {
				return false
			}
		}
	}
	return true
}

func safeLinkHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	tr := &http.Transport{
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			tried := false
			for _, ipAddr := range ips {
				if !isPublicIP(ipAddr.IP) {
					continue
				}
				tried = true
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if dErr == nil {
					return conn, nil
				}
				lastErr = dErr
			}
			if !tried {
				return nil, errors.New("blocked non-public host")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: tr,
	}
}

// CachedLinkPreview returns a previously fetched preview of any age, or nil. It never uses the network.
func (m *Manager) CachedLinkPreview(ctx context.Context, rawURL string) (*store.LinkPreview, error) {
	normURL, _, err := NormalizeLinkURL(rawURL)
	if err != nil || m.store == nil {
		return nil, err
	}
	return m.store.GetLinkPreview(ctx, normURL)
}

// FetchLinkPreview returns cached or freshly fetched OpenGraph/oEmbed metadata for rawURL.
// It always returns a valid fallback LinkPreview so every URL can render a banner.
func (m *Manager) FetchLinkPreview(ctx context.Context, rawURL string) (*store.LinkPreview, error) {
	normURL, parsed, err := NormalizeLinkURL(rawURL)
	if err != nil {
		return nil, err
	}
	domain := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")

	if m.store != nil {
		if cached, cErr := m.store.GetLinkPreview(ctx, normURL); cErr == nil && cached != nil {
			if time.Since(time.Unix(cached.FetchedAt, 0)) < linkPreviewCacheTTL {
				if cached.ImagePath != "" {
					if _, sErr := os.Stat(cached.ImagePath); sErr != nil {
						cached.ImagePath = ""
						cached.HasImage = false
					}
				}
				return cached, nil
			}
		}
	}

	m.mu.Lock()
	if existing, ok := m.linkInFlight[normURL]; ok {
		m.mu.Unlock()
		select {
		case <-existing.done:
			return existing.lp, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &linkInFlightCall{done: make(chan struct{})}
	if m.linkInFlight == nil {
		m.linkInFlight = make(map[string]*linkInFlightCall)
	}
	m.linkInFlight[normURL] = call
	m.mu.Unlock()

	go func() {
		lp := &store.LinkPreview{
			URL:       normURL,
			Domain:    domain,
			Title:     domain,
			SiteName:  domain,
			FetchedAt: time.Now().Unix(),
		}

		fetchCtx, cancel := context.WithTimeout(m.opCtx(), 5*time.Second)
		defer cancel()

		client := m.linkHTTPCli
		if client == nil {
			client = safeLinkHTTPClient()
		}
		fetchedMeta := false
		if isYouTubeHost(parsed.Hostname()) {
			if yt, ytErr := fetchYouTubeOEmbed(fetchCtx, client, normURL); ytErr == nil && yt != nil {
				fetchedMeta = true
				if yt.Title != "" {
					lp.Title = yt.Title
				}
				if yt.Description != "" {
					lp.Description = yt.Description
				}
				if yt.SiteName != "" {
					lp.SiteName = yt.SiteName
				}
				if yt.ImageURL != "" {
					lp.ImageURL = yt.ImageURL
				}
			}
		}

		if lp.Title == domain || lp.Description == "" {
			if og, ogErr := fetchHTMLMeta(fetchCtx, client, normURL); ogErr == nil && og != nil {
				fetchedMeta = true
				if og.Title != "" && lp.Title == domain {
					lp.Title = og.Title
				}
				if og.Description != "" && lp.Description == "" {
					lp.Description = og.Description
				}
				if og.SiteName != "" && lp.SiteName == domain {
					lp.SiteName = og.SiteName
				}
				if og.ImageURL != "" && lp.ImageURL == "" {
					lp.ImageURL = og.ImageURL
				}
			}
		}

		if lp.ImageURL != "" {
			if imgPath, imgErr := m.downloadLinkThumb(fetchCtx, client, normURL, lp.ImageURL); imgErr == nil && imgPath != "" {
				lp.ImagePath = imgPath
				lp.HasImage = true
			}
		}

		if m.store != nil && fetchedMeta {
			_ = m.store.UpsertLinkPreview(m.opCtx(), *lp)
		}

		m.mu.Lock()
		call.lp = lp
		close(call.done)
		delete(m.linkInFlight, normURL)
		m.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.lp, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ReadLinkThumbBytes reads the cached link preview thumbnail bytes (if JPEG) for outgoing WhatsApp previews.
func (m *Manager) ReadLinkThumbBytes(lp *store.LinkPreview) []byte {
	if lp == nil || lp.ImagePath == "" {
		return nil
	}
	data, err := os.ReadFile(lp.ImagePath)
	if err != nil || len(data) < 2 || len(data) > 256<<10 {
		return nil
	}
	if data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	return data
}

func isYouTubeHost(host string) bool {
	h := strings.ToLower(strings.TrimPrefix(host, "www."))
	return h == "youtube.com" || h == "m.youtube.com" || h == "music.youtube.com" || h == "youtu.be"
}

func fetchYouTubeOEmbed(ctx context.Context, client *http.Client, targetURL string) (*store.LinkPreview, error) {
	endpoint := "https://www.youtube.com/oembed?format=json&url=" + url.QueryEscape(targetURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oembed http %d", resp.StatusCode)
	}
	var payload struct {
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&payload); err != nil {
		return nil, err
	}
	return &store.LinkPreview{
		Title:       strings.TrimSpace(payload.Title),
		Description: strings.TrimSpace(payload.AuthorName),
		SiteName:    "YouTube",
		ImageURL:    strings.TrimSpace(payload.ThumbnailURL),
	}, nil
}

func fetchHTMLMeta(ctx context.Context, client *http.Client, targetURL string) (*store.LinkPreview, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return nil, errors.New("non-html content")
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxLinkHTMLBytes))
	if err != nil {
		return nil, err
	}
	return parseHTMLMeta(string(bodyBytes), targetURL), nil
}

func parseHTMLMeta(htmlStr, pageURL string) *store.LinkPreview {
	out := &store.LinkPreview{}
	baseParsed, _ := url.Parse(pageURL)

	for _, tag := range metaTagRe.FindAllString(htmlStr, 100) {
		var key, content string
		for _, m := range metaAttrRe.FindAllStringSubmatch(tag, -1) {
			attr := strings.ToLower(m[1])
			val := m[2]
			if val == "" {
				val = m[3]
			}
			if val == "" {
				val = m[4]
			}
			val = strings.TrimSpace(html.UnescapeString(val))
			switch attr {
			case "property", "name":
				key = strings.ToLower(val)
			case "content":
				content = val
			}
		}
		if key == "" || content == "" {
			continue
		}
		switch key {
		case "og:title", "twitter:title":
			if out.Title == "" || key == "og:title" {
				out.Title = content
			}
		case "og:description", "twitter:description", "description":
			if out.Description == "" || key == "og:description" {
				out.Description = content
			}
		case "og:site_name":
			if out.SiteName == "" {
				out.SiteName = content
			}
		case "og:image", "twitter:image", "twitter:image:src":
			if out.ImageURL == "" || key == "og:image" {
				if baseParsed != nil {
					if rel, err := url.Parse(content); err == nil {
						content = baseParsed.ResolveReference(rel).String()
					}
				}
				out.ImageURL = content
			}
		}
	}

	if out.Title == "" {
		if m := titleTagRe.FindStringSubmatch(htmlStr); len(m) > 1 {
			out.Title = strings.TrimSpace(html.UnescapeString(m[1]))
		}
	}
	return out
}

func (m *Manager) downloadLinkThumb(ctx context.Context, client *http.Client, pageURL, imgURL string) (string, error) {
	normImg, _, err := NormalizeLinkURL(imgURL)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normImg, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("thumb http %d", resp.StatusCode)
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(ct, "image/") || ct == "image/svg+xml" {
		return "", errors.New("unsupported link thumb mime")
	}

	raw, rErr := io.ReadAll(io.LimitReader(resp.Body, maxLinkThumbBytes+1))
	if rErr != nil || len(raw) == 0 || len(raw) > maxLinkThumbBytes {
		return "", errors.New("failed to read link thumb")
	}
	// A tiny file can declare enormous dimensions, so check them before decoding.
	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw)); cfgErr == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxLinkThumbPixels {
			return "", fmt.Errorf("link thumb dimensions too large (%dx%d)", cfg.Width, cfg.Height)
		}
	}
	if img, _, decErr := image.Decode(bytes.NewReader(raw)); decErr == nil && img != nil {
		var buf bytes.Buffer
		if encErr := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); encErr == nil && buf.Len() > 0 {
			raw = buf.Bytes()
		}
	}

	dst := filepath.Join(m.thumbsDir, "link-"+mediaHash("link", pageURL)+".jpg")
	f, err := os.CreateTemp(m.thumbsDir, ".tmp-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	_, wErr := f.Write(raw)
	clErr := f.Close()
	if wErr != nil || clErr != nil {
		_ = os.Remove(tmp)
		return "", errors.New("failed to save link thumb")
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst, nil
}
