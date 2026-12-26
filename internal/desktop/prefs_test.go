package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPrefsLoadSaveAndSanitize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	ps, err := LoadPrefsStore(path)
	if err != nil {
		t.Fatalf("LoadPrefsStore missing file: %v", err)
	}
	got := ps.Get()
	if got.WindowWidth != DefaultWindowWidth || got.WindowHeight != DefaultWindowHeight || !got.NotificationsEnabled {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	if err := ps.Update(func(p *Prefs) {
		p.WindowX = 120
		p.WindowY = 80
		p.WindowWidth = 1280
		p.WindowHeight = 820
		p.WindowHasPos = true
		p.StartMinimized = true
		p.NotificationsEnabled = false
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	reloaded, err := LoadPrefsStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got = reloaded.Get()
	if got.WindowX != 120 || got.WindowY != 80 || got.WindowWidth != 1280 || got.WindowHeight != 820 || !got.WindowHasPos || !got.StartMinimized || got.NotificationsEnabled {
		t.Fatalf("unexpected reloaded prefs: %+v", got)
	}

	// Ensure Windows minimized (-32000, -32000) and undersized dimensions are sanitized.
	if err := reloaded.Update(func(p *Prefs) {
		p.WindowX = -32000
		p.WindowY = -32000
		p.WindowHasPos = true
		p.WindowWidth = 200
		p.WindowHeight = 100
	}); err != nil {
		t.Fatalf("Update sanitized: %v", err)
	}
	got = reloaded.Get()
	if got.WindowHasPos || got.WindowWidth != DefaultWindowWidth || got.WindowHeight != DefaultWindowHeight {
		t.Fatalf("expected sanitized prefs, got: %+v", got)
	}
}

func TestRenderTrayIcons(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 0, G: 168, B: 132, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	normal, unread, err := RenderTrayIcons(buf.Bytes())
	if err != nil {
		t.Fatalf("RenderTrayIcons: %v", err)
	}
	if normal.Bounds().Dx() != 32 || normal.Bounds().Dy() != 32 {
		t.Fatalf("unexpected normal size: %v", normal.Bounds())
	}
	// Badge center at top-right should be bright red-orange on unread icon, green on normal icon.
	nc := normal.RGBAAt(24, 7)
	uc := unread.RGBAAt(24, 7)
	if nc.G < 150 || uc.R < 240 {
		t.Fatalf("expected badge dot on unread icon: normal=%+v unread=%+v", nc, uc)
	}
}

func TestLinkPreviewConsent(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"linkPreviews":false}`:                         false,
		`{"linkPreviews":true}`:                          true,
		`{"linkPreviews":true,"autoLinkPreviews":false}`: false,
		`{"autoLinkPreviews":true}`:                      true,
		`{}`:                                             false,
		`{"autoLinkPreviews":false}`:                     false,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		ps, err := LoadPrefsStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := ps.Get().LinkPreviews; got != want {
			t.Errorf("%s: got %v", raw, got)
		}
	}
}
