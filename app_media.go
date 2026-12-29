package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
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
		if a.signedOut.Load() {
			http.Error(w, "no linked account", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/media/attachments/") {
			a.handleAttachment(w, r)
			return
		}
		if r.URL.Path == "/media/video-edit" {
			a.handleVideoEdit(w, r)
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
			serveSticker(w, data)
			return
		}
		if r.URL.Path == "/media/recent-sticker" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			mgr, err := a.manager()
			if err != nil {
				http.Error(w, "offline", 503)
				return
			}
			data, err := mgr.RecentStickerData(r.Context(), r.URL.Query().Get("id"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			serveSticker(w, data)
			return
		}
		if r.URL.Path == "/media/own-sticker" {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			st, err := a.store()
			if err != nil {
				http.Error(w, "message cache unavailable", http.StatusServiceUnavailable)
				return
			}
			data, err := st.OwnSticker(r.Context(), r.URL.Query().Get("id"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			serveSticker(w, data)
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

// SaveMediaAs returns false when the user dismisses the native save dialog.
func (a *App) SaveMediaAs(chatID, messageID string) (bool, error) {
	mm, err := a.mediaManager()
	if err != nil {
		return false, err
	}
	ctx := a.getCtx()
	return mm.SaveAs(ctx, chatID, messageID, func(name string) (string, error) {
		return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
			Title: "Save attachment as", DefaultFilename: name,
		})
	})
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
	if a.signedOut.Load() {
		return nil, errors.New("no linked account")
	}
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

func (a *App) SyncFavoriteStickers() ([]string, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.SyncFavoriteStickers(a.ctx)
}

func (a *App) SendFavoriteSticker(chat, id, reply string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SendFavoriteSticker(a.ctx, chat, id, reply)
}

func (a *App) ListRecentStickers() ([]string, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.ListRecentStickers(a.ctx)
}

func (a *App) SendRecentSticker(chat, id, reply string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SendRecentSticker(a.ctx, chat, id, reply)
}

// SaveMessageSticker downloads a sticker message from chat and saves it into the user's own sticker collection.
func (a *App) SaveMessageSticker(chatID, messageID string) (string, error) {
	mm, err := a.mediaManager()
	if err != nil {
		return "", err
	}
	st, err := a.store()
	if err != nil {
		return "", err
	}
	path, err := mm.EnsureDownloaded(a.getCtx(), chatID, messageID)
	if err != nil {
		return "", fmt.Errorf("download sticker: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read sticker: %w", err)
	}
	if len(data) > maxOwnStickerBytes {
		return "", errors.New("the sticker is too large")
	}
	if http.DetectContentType(data) != "image/webp" {
		return "", errors.New("the sticker is not a WebP image")
	}
	return st.SaveOwnSticker(a.getCtx(), data)
}

func serveSticker(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(data)
}

const maxOwnStickerBytes = 1 << 20

// SaveOwnSticker stores a sticker made in the app, given as base64 WebP data, and returns its ID.
func (a *App) SaveOwnSticker(encoded string) (string, error) {
	st, err := a.store()
	if err != nil {
		return "", err
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxOwnStickerBytes {
		return "", errors.New("the sticker is too large")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("read sticker: %w", err)
	}
	if http.DetectContentType(data) != "image/webp" {
		return "", errors.New("the sticker is not a WebP image")
	}
	return st.SaveOwnSticker(a.ctx, data)
}

// ListOwnStickers returns the IDs of stickers made in the app, newest first.
func (a *App) ListOwnStickers() ([]string, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	return st.OwnStickerIDs(a.ctx)
}

// DeleteOwnSticker removes a sticker made in the app.
func (a *App) DeleteOwnSticker(id string) error {
	st, err := a.store()
	if err != nil {
		return err
	}
	return st.DeleteOwnSticker(a.ctx, id)
}

// SendOwnSticker sends a sticker made in the app to chat.
func (a *App) SendOwnSticker(chat, id, reply string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	st, err := a.store()
	if err != nil {
		return err
	}
	data, err := st.OwnSticker(a.ctx, id)
	if err != nil {
		return fmt.Errorf("load sticker: %w", err)
	}
	return mgr.SendStickerData(a.ctx, chat, data, reply)
}
