package main

import (
	"context"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wa-desktop/internal/desktop"
	"wa-desktop/internal/store"
	"wa-desktop/internal/wa"
)

const (
	eventOpenChat        = "wa:open-chat"
	eventSettingsChanged = "wa:settings-changed"
)

func (a *App) domReady(ctx context.Context) {
	if a.prefs != nil {
		theme := a.prefs.Get().Theme
		if theme == "light" || theme == "claude-light" {
			runtime.WindowSetLightTheme(ctx)
		} else {
			runtime.WindowSetDarkTheme(ctx)
		}
	}
	a.restoreWindowPosition()
	a.initTray()
	if !a.hasTray() {
		a.ShowWindow()
	}
	a.initNotifications()
	a.scheduleTrayUnread()
}

func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	if a.quitting.Load() || !a.hasTray() {
		a.saveWindowGeometry()
		return false
	}
	a.HideWindow()
	return true
}

func (a *App) onSecondInstance(_ options.SecondInstanceData) {
	a.ShowWindow()
}

func (a *App) initTray() {
	if len(a.iconPNG) == 0 {
		return
	}
	tray, err := desktop.StartTray(a.iconPNG, desktop.TrayCallbacks{
		OnToggleWindow: a.ToggleWindow,
		OnToggleStartMin: func() {
			if a.prefs == nil {
				return
			}
			if err := a.prefs.Update(func(p *desktop.Prefs) {
				p.StartMinimized = !p.StartMinimized
			}); err != nil {
				log.Printf("desktop: update startMinimized: %v", err)
				return
			}
			a.emit(eventSettingsChanged, a.GetSettings())
		},
		OnToggleNotifications: func() {
			if a.prefs == nil {
				return
			}
			if err := a.prefs.Update(func(p *desktop.Prefs) {
				p.NotificationsEnabled = !p.NotificationsEnabled
			}); err != nil {
				log.Printf("desktop: update notificationsEnabled: %v", err)
				return
			}
			a.emit(eventSettingsChanged, a.GetSettings())
		},
		OnQuit: a.QuitApp,
		GetMenuState: func() (bool, bool) {
			if a.prefs == nil {
				return false, true
			}
			p := a.prefs.Get()
			return p.StartMinimized, p.NotificationsEnabled
		},
	})
	if err != nil {
		log.Printf("desktop: start system tray: %v", err)
		return
	}
	a.mu.Lock()
	if a.shuttingDown {
		a.mu.Unlock()
		tray.Close()
		return
	}
	a.tray = tray
	a.mu.Unlock()
}

func (a *App) initNotifications() {
	if a.ctx == nil || !runtime.IsNotificationAvailable(a.ctx) {
		return
	}
	if err := runtime.InitializeNotifications(a.ctx); err != nil {
		log.Printf("desktop: initialize notifications: %v", err)
		return
	}
	a.notifReady.Store(true)

	runtime.OnNotificationResponse(a.ctx, func(res runtime.NotificationResult) {
		if res.Error != nil {
			log.Printf("desktop: notification response error: %v", res.Error)
			return
		}
		a.ShowWindow()
		if chatID, ok := res.Response.UserInfo["chatId"].(string); ok && chatID != "" {
			a.emit(eventOpenChat, chatID)
		}
	})
}

func (a *App) restoreWindowPosition() {
	if a.ctx == nil || a.prefs == nil {
		return
	}
	p := a.prefs.Get()
	if !p.WindowHasPos || p.WindowMaximised {
		return
	}

	screens, err := runtime.ScreenGetAll(a.ctx)
	if err == nil && len(screens) > 0 && !isPosReasonable(p.WindowX, p.WindowY, p.WindowWidth, p.WindowHeight, screens) {
		runtime.WindowCenter(a.ctx)
		return
	}
	runtime.WindowSetPosition(a.ctx, p.WindowX, p.WindowY)
}

func isPosReasonable(x, y, w, h int, screens []runtime.Screen) bool {
	// Ensure at least the top-left area of the window sits within total virtual screen bounds,
	// accounting for both horizontal and vertical multi-monitor layouts.
	var totalW, totalH, maxW, maxH int
	for _, s := range screens {
		sw := s.Size.Width
		sh := s.Size.Height
		if sw <= 0 {
			sw = s.Width
		}
		if sh <= 0 {
			sh = s.Height
		}
		totalW += sw
		totalH += sh
		if sw > maxW {
			maxW = sw
		}
		if sh > maxH {
			maxH = sh
		}
	}
	if totalW <= 0 || totalH <= 0 {
		return true
	}
	if len(screens) == 1 {
		return x+w > 60 && x < maxW-60 && y >= -20 && y < maxH-60
	}
	if x+w < -totalW+60 || x > totalW-60 {
		return false
	}
	if y < -totalH+60 || y > totalH-60 {
		return false
	}
	return true
}

func (a *App) saveWindowGeometry() {
	if a.ctx == nil || a.prefs == nil {
		return
	}
	// Do not overwrite saved geometry while hidden or minimized.
	if !a.windowVisible.Load() || runtime.WindowIsMinimised(a.ctx) {
		return
	}
	maximised := runtime.WindowIsMaximised(a.ctx)
	x, y := runtime.WindowGetPosition(a.ctx)
	w, h := runtime.WindowGetSize(a.ctx)

	if err := a.prefs.Update(func(p *desktop.Prefs) {
		p.WindowMaximised = maximised
		if !maximised && w >= desktop.MinWindowWidth && h >= desktop.MinWindowHeight {
			p.WindowWidth = w
			p.WindowHeight = h
			p.WindowX = x
			p.WindowY = y
			p.WindowHasPos = true
		}
	}); err != nil {
		log.Printf("desktop: save window geometry: %v", err)
	}
}

// SaveWindowGeometry persists the current window size and position.
func (a *App) SaveWindowGeometry() {
	a.saveWindowGeometry()
}

// ShowWindow restores and brings the main window to the foreground.
func (a *App) ShowWindow() {
	ctx := a.getCtx()
	if ctx == nil {
		return
	}
	if runtime.WindowIsMinimised(ctx) {
		runtime.WindowUnminimise(ctx)
	}
	runtime.WindowShow(ctx)
	runtime.Show(ctx)
	if a.pendingMaximise.Swap(false) {
		runtime.WindowMaximise(ctx)
	}
	a.windowVisible.Store(true)
}

func (a *App) hasTray() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tray != nil
}

// HideWindow hides the main window to the system tray.
func (a *App) HideWindow() {
	if a.ctx == nil {
		return
	}
	if !a.hasTray() {
		a.QuitApp()
		return
	}
	a.saveWindowGeometry()
	runtime.WindowHide(a.ctx)
	a.windowVisible.Store(false)
	a.windowFocused.Store(false)
}

// ToggleWindow shows the window if hidden or minimized, otherwise hides it to the tray.
func (a *App) ToggleWindow() {
	if a.ctx == nil {
		return
	}
	if !a.windowVisible.Load() || runtime.WindowIsMinimised(a.ctx) {
		a.ShowWindow()
		return
	}
	a.HideWindow()
}

// QuitApp exits wa-desktop cleanly instead of hiding to the system tray.
func (a *App) QuitApp() {
	a.quitting.Store(true)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// SetWindowFocus informs the backend whether the main window currently has input focus.
func (a *App) SetWindowFocus(focused bool) {
	a.windowFocused.Store(focused)
	if focused {
		a.windowVisible.Store(true)
	}
}

// SetActiveChat informs the backend which chat is currently open in the UI.
func (a *App) SetActiveChat(chatID string) {
	a.uiMu.Lock()
	a.activeChatID = chatID
	a.uiMu.Unlock()
}

func (a *App) scheduleTrayUnread() {
	if a.unreadCh == nil {
		return
	}
	select {
	case a.unreadCh <- struct{}{}:
	default:
	}
}

func (a *App) unreadWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.unreadCh:
			a.refreshTrayUnread()
		}
	}
}

func (a *App) refreshTrayUnread() {
	a.mu.Lock()
	st := a.cache
	tray := a.tray
	ctx := a.ctx
	shuttingDown := a.shuttingDown
	a.mu.Unlock()
	if shuttingDown || st == nil || tray == nil || ctx == nil {
		return
	}
	if a.signedOut.Load() {
		tray.SetUnread(0)
		return
	}
	total, err := st.TotalUnread(ctx)
	if err != nil {
		log.Printf("desktop: query total unread: %v", err)
		return
	}
	tray.SetUnread(total)
}

func (a *App) maybeNotify(evt wa.MessageEvent) {
	if a.signedOut.Load() || !a.notifReady.Load() {
		return
	}
	if a.prefs != nil && !a.prefs.Get().NotificationsEnabled {
		return
	}

	a.mu.Lock()
	st := a.cache
	ctx := a.ctx
	shuttingDown := a.shuttingDown
	a.mu.Unlock()
	if st == nil || ctx == nil || shuttingDown {
		return
	}

	msg, err := st.GetMessage(ctx, evt.ChatID, evt.MessageID)
	if err != nil || msg == nil || msg.FromMe || msg.Deleted {
		return
	}

	a.uiMu.RLock()
	activeChat := a.activeChatID
	a.uiMu.RUnlock()
	if a.windowVisible.Load() && a.windowFocused.Load() && activeChat == evt.ChatID {
		return
	}

	chat, err := st.GetChat(ctx, evt.ChatID)
	if err != nil {
		log.Printf("desktop: lookup chat for notification: %v", err)
	}
	if chat != nil && (chat.MuteUntil == -1 || chat.MuteUntil > time.Now().Unix()) {
		return
	}

	title := evt.ChatID
	if chat != nil && strings.TrimSpace(chat.Name) != "" {
		title = chat.Name
	} else if strings.TrimSpace(msg.SenderName) != "" {
		title = msg.SenderName
	}

	preview := formatNotificationPreview(msg)
	if chat != nil && chat.IsGroup && strings.TrimSpace(msg.SenderName) != "" {
		preview = msg.SenderName + ": " + preview
	}

	if err := runtime.SendNotification(ctx, runtime.NotificationOptions{
		ID:    evt.MessageID,
		Title: title,
		Body:  truncateRunes(preview, 140),
		Data: map[string]interface{}{
			"chatId": evt.ChatID,
		},
	}); err != nil {
		log.Printf("desktop: send notification: %v", err)
	}
}

func formatNotificationPreview(m *store.Message) string {
	body := strings.TrimSpace(m.Body)
	switch m.Type {
	case "image":
		if body != "" {
			return "Photo: " + body
		}
		return "Photo"
	case "video":
		if body != "" {
			return "Video: " + body
		}
		return "Video"
	case "audio":
		if m.Media != nil && m.Media.IsPTT {
			return "Voice message"
		}
		return "Audio"
	case "document":
		if m.Media != nil && m.Media.FileName != "" {
			return "Document: " + m.Media.FileName
		}
		return "Document"
	case "sticker":
		return "Sticker"
	default:
		if body == "" {
			return "New message"
		}
		return body
	}
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}
