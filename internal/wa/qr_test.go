package wa

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderQRSVG(t *testing.T) {
	svg, err := RenderQRSVG("2@test-pairing-payload,abc123")
	if err != nil {
		t.Fatalf("RenderQRSVG failed: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatalf("unexpected SVG wrapper: %q", svg[:min(40, len(svg))])
	}
	if !strings.Contains(svg, "<path ") {
		t.Fatalf("expected QR path data in SVG")
	}
}

func TestNewManagerOpensWALStore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "session.db")
	mgr, err := NewManager(context.Background(), dbPath, nil, Callbacks{})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	if got := mgr.Status().State; got != StateConnecting {
		t.Fatalf("expected initial state %q, got %q", StateConnecting, got)
	}
	if got := mgr.CurrentQR().Event; got != "idle" {
		t.Fatalf("expected initial QR event idle, got %q", got)
	}
}
