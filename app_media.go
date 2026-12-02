package main

import (
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wa-desktop/internal/media"
	"wa-desktop/internal/store"
)

// mediaHandler returns an http.Handler for Wails' AssetServer that delegates /media/*
// requests to the media manager once initialized.
func (a *App) mediaHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	path, err := mm.EnsureDownloaded(a.ctx, chatID, messageID)
	if err != nil {
		return err
	}
	return openPathWithOS(path)
}

// PickAndSendFile opens a native file picker and sends the chosen file to chatID.
// Returns nil when the user cancels the dialog.
func (a *App) PickAndSendFile(chatID, caption, replyToID string) (*store.Message, error) {
	if a.ctx == nil {
		return nil, errors.New("window context not ready")
	}
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}

	selected, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select image or file to send",
	})
	if err != nil {
		return nil, fmt.Errorf("open file dialog: %w", err)
	}
	if selected == "" {
		return nil, nil
	}

	msg, err := mgr.SendMediaFile(a.ctx, chatID, selected, filepath.Base(selected), caption, replyToID)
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

func openPathWithOS(path string) error {
	switch goruntime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}
