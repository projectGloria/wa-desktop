package main

import (
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wa-desktop/internal/media"
	"wa-desktop/internal/store"
)

// mediaHandler returns an http.Handler for Wails' AssetServer that delegates /media/*
// requests to the media manager once initialized.
func (a *App) mediaHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/media/attachments/") {
			a.handleAttachment(w, r)
			return
		}
		if r.URL.Path == "/media/favorite" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			mgr, err := a.manager()
			if err != nil {
				http.Error(w, "offline", 503)
				return
			}
			data, err := mgr.FavoriteStickerData(r.Context(), r.URL.Query().Get("id"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/webp")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			_, _ = w.Write(data)
			return
		}
		a.mu.Lock()
		mm := a.mediaMgr
		a.mu.Unlock()
		if mm == nil {
			http.Error(w, "media cache initializing", http.StatusServiceUnavailable)
			return
		}
		mm.Handler().ServeHTTP(w, r)
	})
}

// DownloadMedia lazily downloads and decrypts a message attachment to the local disk cache.
func (a *App) DownloadMedia(chatID, messageID string) error {
	mm, err := a.mediaManager()
	if err != nil {
		return err
	}
	_, err = mm.EnsureDownloaded(a.ctx, chatID, messageID)
	return err
}

// OpenMediaFile ensures the attachment is cached locally and opens it with the OS default handler.
func (a *App) OpenMediaFile(chatID, messageID string) error {
	mm, err := a.mediaManager()
	if err != nil {
		return err
	}
	path, err := mm.EnsureDownloaded(a.getCtx(), chatID, messageID)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if blockedExecutableExts[ext] {
		return fmt.Errorf("opening potentially executable file type %q is blocked for safety", ext)
	}
	media.ApplyMOTW(path)
	return openPathWithOS(path)
}

// PickAttachmentPath opens the native file picker and returns an empty path on cancel.
func (a *App) PickAttachmentPath() (string, error) {
	if a.ctx == nil {
		return "", errors.New("window context not ready")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Select image or file to send"})
}

func (a *App) PickAndSendSticker(chatID, replyToID string) (bool, error) {
	mgr, err := a.manager()
	if err != nil {
		return false, err
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Send a sticker",
		Filters: []runtime.FileFilter{{DisplayName: "WebP stickers", Pattern: "*.webp"}},
	})
	if err != nil || path == "" {
		return false, err
	}
	_, err = mgr.SendSticker(a.ctx, chatID, path, replyToID)
	return err == nil, err
}

// PickAndSendFile opens the picker and sends the chosen file to chatID.
func (a *App) PickAndSendFile(chatID, caption, replyToID string) (*store.Message, error) {
	selected, err := a.PickAttachmentPath()
	if err != nil || selected == "" {
		return nil, err
	}
	msg, err := a.SendLocalFile(chatID, selected, caption, replyToID)
	if err != nil {
		return nil, err
	}
	return &msg, nil
}

// SendLocalFile sends a local file by filesystem path (used by native drag-and-drop).
func (a *App) SendLocalFile(chatID, filePath, caption, replyToID string) (store.Message, error) {
	mgr, err := a.manager()
	if err != nil {
		return store.Message{}, err
	}
	if filePath == "" {
		return store.Message{}, errors.New("missing file path")
	}
	return mgr.SendMediaFile(a.ctx, chatID, filePath, filepath.Base(filePath), caption, replyToID)
}

// GetMediaCacheStats returns current on-disk media cache usage and limits.
func (a *App) GetMediaCacheStats() (media.CacheStats, error) {
	mm, err := a.mediaManager()
	if err != nil {
		return media.CacheStats{}, err
	}
	return mm.Stats(), nil
}

func (a *App) mediaManager() (*media.Manager, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mediaMgr == nil {
		return nil, errors.New("media cache is still initializing")
	}
	return a.mediaMgr, nil
}

var blockedExecutableExts = map[string]bool{
	".exe": true, ".msi": true, ".msp": true, ".bat": true, ".cmd": true,
	".ps1": true, ".psm1": true, ".vbs": true, ".vbe": true, ".js": true,
	".jse": true, ".wsf": true, ".wsh": true, ".hta": true, ".scr": true,
	".com": true, ".pif": true, ".cpl": true, ".lnk": true, ".reg": true,
	".jar": true, ".html": true, ".htm": true, ".xhtml": true, ".svg": true,
	".chm": true, ".inf": true, ".scf": true, ".sh": true, ".app": true,
	".command": true,
}

func openPathWithOS(path string) error {
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) ListFavoriteStickers() ([]string, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.ListFavoriteStickers(a.ctx)
}
func (a *App) SendFavoriteSticker(chat, id, reply string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SendFavoriteSticker(a.ctx, chat, id, reply)
}
