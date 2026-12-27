package media

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func suggestedFilename(name, kind, mime string) string {
	// The sender controls the filename. Never suggest a path or a device name.
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if !filepath.IsLocal(name) || len(name) > 220 {
		name = "WhatsApp " + kind
	}
	if filepath.Ext(name) == "" {
		name += extFromMime(mime)
	}
	return name
}

// SaveAs prompts before fetching and keeps the exported file independent of cache eviction.
func (m *Manager) SaveAs(ctx context.Context, chatID, msgID string, choose func(string) (string, error)) (bool, error) {
	item, err := m.store.GetMedia(ctx, chatID, msgID)
	if err != nil {
		return false, err
	}
	if item == nil {
		return false, errors.New("attachment unavailable")
	}
	dst, err := choose(suggestedFilename(item.Record.FileName, item.MsgType, item.Record.Mime))
	if err != nil || dst == "" {
		return false, err
	}
	path, err := m.EnsureDownloaded(ctx, chatID, msgID)
	if err != nil {
		return false, err
	}
	src, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer src.Close()

	// Preserve any existing destination if the copy fails.
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".wa-download-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, src)
	closeErr := tmp.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	ApplyMOTW(tmp.Name())
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return false, err
	}
	return true, nil
}
