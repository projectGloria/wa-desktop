package main

import (
	"errors"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wa-desktop/internal/desktop"
	"wa-desktop/internal/media"
	"wa-desktop/internal/store"
	"wa-desktop/internal/wa"
)

const (
	eventWAReaction   = "wa:reaction"
	eventWAChatUpdate = "wa:chat-update"
)

// AppSettings is the user-editable subset of desktop preferences exposed to the Settings modal.
type AppSettings struct {
	Theme                string `json:"theme"` // "dark" | "light"
	NotificationsEnabled bool   `json:"notificationsEnabled"`
	StartMinimized       bool   `json:"startMinimized"`
	CacheMaxMB           int    `json:"cacheMaxMB"`
}

// GetSelfJID returns the canonical JID of the logged-in WhatsApp account.
func (a *App) GetSelfJID() string {
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr == nil {
		return ""
	}
	return mgr.SelfJID()
}

// SearchMessages searches cached messages via local SQLite FTS5.
func (a *App) SearchMessages(query, chatID string, limit int) ([]store.SearchHit, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	return st.SearchMessages(a.ctx, query, chatID, limit)
}

// GetGroupInfo fetches live group metadata and participant list for a group chat.
func (a *App) GetGroupInfo(chatID string) (*wa.GroupInfo, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.GetGroupInfo(a.ctx, chatID)
}

// SendReaction sends (or removes when emoji == "") a reaction on a message.
func (a *App) SendReaction(chatID, messageID, senderJID, emoji string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SendReaction(a.ctx, chatID, messageID, senderJID, emoji)
}

// DeleteMessage deletes a message locally ("delete for me") or revokes it for everyone.
func (a *App) DeleteMessage(chatID, messageID string, forEveryone bool) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.DeleteMessage(a.ctx, chatID, messageID, forEveryone)
}

// SetChatPin pins or unpins a chat.
func (a *App) SetChatPin(chatID string, pinned bool) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SetChatPin(a.ctx, chatID, pinned)
}

// SetChatArchive archives or unarchives a chat.
func (a *App) SetChatArchive(chatID string, archived bool) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	if err := mgr.SetChatArchive(a.ctx, chatID, archived); err != nil {
		return err
	}
	go a.refreshTrayUnread()
	return nil
}

// SetChatMute mutes (durationSec == 0 for forever) or unmutes a chat.
func (a *App) SetChatMute(chatID string, mute bool, durationSec int64) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SetChatMute(a.ctx, chatID, mute, durationSec)
}

// GetSettings returns the current user settings snapshot.
func (a *App) GetSettings() AppSettings {
	p := desktop.DefaultPrefs()
	if a.prefs != nil {
		p = a.prefs.Get()
	}
	return AppSettings{
		Theme:                p.Theme,
		NotificationsEnabled: p.NotificationsEnabled,
		StartMinimized:       p.StartMinimized,
		CacheMaxMB:           p.CacheMaxMB,
	}
}

// UpdateSettings saves updated user settings and applies live effects (theme, cache cap).
func (a *App) UpdateSettings(s AppSettings) (AppSettings, error) {
	if a.prefs == nil {
		return a.GetSettings(), errors.New("preferences store unavailable")
	}
	if err := a.prefs.Update(func(p *desktop.Prefs) {
		p.Theme = s.Theme
		p.NotificationsEnabled = s.NotificationsEnabled
		p.StartMinimized = s.StartMinimized
		p.CacheMaxMB = s.CacheMaxMB
	}); err != nil {
		return a.GetSettings(), err
	}

	saved := a.GetSettings()
	if a.ctx != nil {
		if saved.Theme == "light" || saved.Theme == "claude-light" {
			runtime.WindowSetLightTheme(a.ctx)
		} else {
			runtime.WindowSetDarkTheme(a.ctx)
		}
	}

	a.mu.Lock()
	mm := a.mediaMgr
	a.mu.Unlock()
	if mm != nil {
		mm.SetMaxBytes(int64(saved.CacheMaxMB) << 20)
	}
	return saved, nil
}

// ClearMediaCache deletes all cached media files on disk and resets ready media rows to pending.
func (a *App) ClearMediaCache() (media.CacheStats, error) {
	a.mu.Lock()
	mm := a.mediaMgr
	a.mu.Unlock()
	if mm == nil {
		return media.CacheStats{}, errors.New("media cache is still initializing")
	}
	if err := mm.ClearCache(a.ctx); err != nil {
		return mm.Stats(), err
	}
	return mm.Stats(), nil
}
