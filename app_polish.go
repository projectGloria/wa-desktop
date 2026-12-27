package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"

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
	LinkPreviews         bool   `json:"linkPreviews"`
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

// GetSelfIDs returns the numeric user parts of the logged-in account's JID and LID (for self-mention highlighting).
func (a *App) GetSelfIDs() []string {
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr == nil {
		return nil
	}
	var out []string
	for _, raw := range []string{mgr.SelfJID(), mgr.SelfLID()} {
		if raw == "" {
			continue
		}
		if at := strings.IndexByte(raw, '@'); at > 0 {
			out = append(out, raw[:at])
		}
	}
	return out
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

func (a *App) EditMessage(chatID, messageID, text, owner string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.EditMessage(a.getCtx(), chatID, messageID, text, owner)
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
	a.scheduleTrayUnread()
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
		LinkPreviews:         p.LinkPreviews,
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
		p.LinkPreviews = s.LinkPreviews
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

// SetChatHidden hides or unhides a chat from the left sidebar (local UI-only).
func (a *App) SetChatHidden(chatID string, hidden bool) error {
	st, err := a.store()
	if err != nil {
		return err
	}
	if err := st.SetChatHidden(a.ctx, chatID, hidden); err != nil {
		return err
	}
	a.emit(eventWAChatUpdate, wa.ChatUpdateEvent{ChatID: chatID})
	return nil
}

// SetCustomName sets (or clears when empty) a local UI-only custom display name for jid.
func (a *App) SetCustomName(jid, name string) error {
	st, err := a.store()
	if err != nil {
		return err
	}
	if err := st.SetLocalCustomName(a.ctx, jid, name); err != nil {
		return err
	}
	a.emit(eventWAChatUpdate, wa.ChatUpdateEvent{ChatID: jid})
	a.emit(eventWAContact, wa.ContactEvent{JID: jid})
	return nil
}

// PickCustomAvatar opens an image picker and saves a local UI-only avatar override for jid.
// Returns true if an image was selected and saved, false if cancelled.
func (a *App) PickCustomAvatar(jid string) (bool, error) {
	if a.ctx == nil {
		return false, errors.New("window context not ready")
	}
	mm, err := a.mediaManager()
	if err != nil {
		return false, err
	}
	selected, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select custom avatar image",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.jpg, *.jpeg, *.png, *.webp, *.gif)", Pattern: "*.jpg;*.jpeg;*.png;*.webp;*.gif"},
		},
	})
	if err != nil {
		return false, fmt.Errorf("open image dialog: %w", err)
	}
	if selected == "" {
		return false, nil
	}
	if _, err := mm.SetCustomAvatar(a.ctx, jid, selected); err != nil {
		return false, err
	}
	a.emit(eventWAChatUpdate, wa.ChatUpdateEvent{ChatID: jid})
	return true, nil
}

// ClearCustomAvatar removes any local UI-only avatar override for jid.
func (a *App) ClearCustomAvatar(jid string) error {
	mm, err := a.mediaManager()
	if err != nil {
		return err
	}
	if err := mm.ClearCustomAvatar(a.ctx, jid); err != nil {
		return err
	}
	a.emit(eventWAChatUpdate, wa.ChatUpdateEvent{ChatID: jid})
	return nil
}

// UpdateGroupName changes a WhatsApp group's name (subject).
func (a *App) UpdateGroupName(chatID, name string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.UpdateGroupName(a.ctx, chatID, name)
}

// UpdateGroupTopic changes a WhatsApp group's description.
func (a *App) UpdateGroupTopic(chatID, topic string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.UpdateGroupTopic(a.ctx, chatID, topic)
}

// PickAndSetGroupPhoto opens an image picker, converts the image to JPEG, and updates the group's WhatsApp icon.
// Returns true if updated, false if cancelled.
func (a *App) PickAndSetGroupPhoto(chatID string) (bool, error) {
	if a.ctx == nil {
		return false, errors.New("window context not ready")
	}
	mgr, err := a.manager()
	if err != nil {
		return false, err
	}
	selected, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select group icon image",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.jpg, *.jpeg, *.png, *.gif)", Pattern: "*.jpg;*.jpeg;*.png;*.gif"},
		},
	})
	if err != nil {
		return false, fmt.Errorf("open image dialog: %w", err)
	}
	if selected == "" {
		return false, nil
	}
	jpegBytes, err := encodeFileAsJPEG(selected)
	if err != nil {
		return false, err
	}
	if err := mgr.UpdateGroupPhoto(a.ctx, chatID, jpegBytes); err != nil {
		return false, err
	}
	if mm, mmErr := a.mediaManager(); mmErr == nil {
		mm.CacheAvatarBytes(chatID, jpegBytes)
	}
	return true, nil
}

// RemoveGroupPhoto removes a WhatsApp group's icon.
func (a *App) RemoveGroupPhoto(chatID string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	if err := mgr.UpdateGroupPhoto(a.ctx, chatID, nil); err != nil {
		return err
	}
	if mm, mmErr := a.mediaManager(); mmErr == nil {
		mm.InvalidateAvatar(chatID)
	}
	return nil
}

func encodeFileAsJPEG(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open image: %w", err)
	}
	defer func() { _ = f.Close() }()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, fmt.Errorf("decode image header (use JPG, PNG, or GIF): %w", err)
	}
	const maxDim = 8192
	const maxPixels = 32_000_000
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxDim || cfg.Height > maxDim || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, fmt.Errorf("image dimensions too large (%dx%d)", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind image: %w", err)
	}

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode image (use JPG, PNG, or GIF): %w", err)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

// FetchLinkPreview fetches or returns cached OpenGraph/oEmbed metadata for a URL.
func (a *App) FetchLinkPreview(rawURL string) (*store.LinkPreview, error) {
	mm, err := a.mediaManager()
	if err != nil {
		return nil, err
	}
	return mm.FetchLinkPreview(a.getCtx(), rawURL)
}

// GetCachedLinkPreview returns an already fetched preview for a URL, or nil, without using the network.
func (a *App) GetCachedLinkPreview(rawURL string) (*store.LinkPreview, error) {
	mm, err := a.mediaManager()
	if err != nil {
		return nil, err
	}
	return mm.CachedLinkPreview(a.getCtx(), rawURL)
}

// OpenExternalURL opens a validated http/https URL in the user's default browser.
func (a *App) OpenExternalURL(rawURL string) error {
	norm, err := navigationURL(rawURL)
	if err != nil {
		return err
	}
	ctx := a.getCtx()
	if ctx == nil {
		return errors.New("window context not ready")
	}
	runtime.BrowserOpenURL(ctx, norm)
	return nil
}

// GetMessageInfo returns receipt timestamps and reaction details for a message.
func (a *App) GetMessageInfo(chatID, messageID string) (*store.MessageInfo, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	info, err := st.GetMessageInfo(a.getCtx(), chatID, messageID)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, nil
	}
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr != nil {
		for i := range info.Receipts {
			if info.Receipts[i].DisplayName == "" || info.Receipts[i].DisplayName == info.Receipts[i].UserJID {
				info.Receipts[i].DisplayName = mgr.ResolveJIDName(a.getCtx(), info.Receipts[i].UserJID)
			}
		}
		for i := range info.Reactions {
			if info.Reactions[i].DisplayName == "" || info.Reactions[i].DisplayName == info.Reactions[i].SenderJID {
				info.Reactions[i].DisplayName = mgr.ResolveJIDName(a.getCtx(), info.Reactions[i].SenderJID)
			}
		}
	}
	return info, nil
}

// ForwardMessage forwards a message to one or more target chats and returns the chats that failed.
func (a *App) ForwardMessage(fromChatID, messageID string, toChatIDs []string) ([]string, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.ForwardMessage(a.getCtx(), fromChatID, messageID, toChatIDs)
}

// GetContactInfo returns rich profile, About bio, and common groups for a 1:1 chat.
func (a *App) GetContactInfo(chatID string) (*wa.ContactInfo, error) {
	mgr, err := a.manager()
	if err != nil {
		return nil, err
	}
	return mgr.GetContactInfo(a.getCtx(), chatID)
}

func (a *App) AdjacentMedia(chatID, messageID string, newer bool) (*store.Message, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	return st.AdjacentMedia(a.getCtx(), chatID, messageID, newer)
}

// ListChatMedia returns cached media, docs, or link messages for a chat's Info drawer.
func (a *App) ListChatMedia(chatID, kind string, limit int) ([]store.Message, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	return st.ListChatMedia(a.getCtx(), chatID, kind, limit)
}

// Preview cache keys omit fragments, but browser destinations must retain them.
func navigationURL(raw string) (string, error) {
	norm, _, err := media.NormalizeLinkURL(raw)
	if err != nil {
		return "", err
	}
	if _, fragment, ok := strings.Cut(strings.TrimSpace(raw), "#"); ok {
		norm += "#" + fragment
	}
	return norm, nil
}
