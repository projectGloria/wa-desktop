package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wa-desktop/internal/desktop"
	"wa-desktop/internal/media"
	"wa-desktop/internal/store"
	"wa-desktop/internal/wa"
)

const (
	eventWAReady    = "wa:ready"
	eventWAStatus   = "wa:status"
	eventWAQR       = "wa:qr"
	eventWAMessage  = "wa:message"
	eventWAReceipt  = "wa:receipt"
	eventWAPresence = "wa:presence"
	eventWATyping   = "wa:typing"
	eventWAContact  = "wa:contact"
	eventWASync     = "wa:sync"
	eventWAMedia    = "wa:media"
)

// App holds the application lifecycle context and Wails-bound methods.
type App struct {
	attachments sync.Map // upload ID to *attachmentDraft
	ctx         context.Context
	prefs       *desktop.PrefsStore
	iconPNG     []byte

	mu           sync.Mutex
	cache        *store.Store
	mediaMgr     *media.Manager
	waMgr        *wa.Manager
	tray         *desktop.Tray
	initErr      string
	shuttingDown bool

	uiMu            sync.RWMutex
	activeChatID    string
	signedOut       atomic.Bool
	windowVisible   atomic.Bool
	windowFocused   atomic.Bool
	notifReady      atomic.Bool
	quitting        atomic.Bool
	pendingMaximise atomic.Bool
	unreadCh        chan struct{}
}

// NewApp creates a new App instance.
func NewApp(prefs *desktop.PrefsStore, iconPNG []byte, startHidden bool) *App {
	a := &App{
		prefs:    prefs,
		iconPNG:  iconPNG,
		unreadCh: make(chan struct{}, 1),
	}
	a.windowVisible.Store(!startHidden)
	a.windowFocused.Store(!startHidden)
	if startHidden && prefs != nil && prefs.Get().WindowMaximised {
		a.pendingMaximise.Store(true)
	}
	return a
}

func (a *App) getCtx() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ctx
}

func (a *App) isShuttingDown() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.shuttingDown
}

func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.mu.Unlock()
	if err := desktop.GuardWebViewFocus(); err != nil {
		log.Printf("desktop: guard web view focus: %v", err)
	}
	go a.unreadWorker(ctx)
	go a.initBackend()
}

func (a *App) initBackend() {
	dataDir, err := desktop.DataDir()
	if err != nil {
		a.failInit(err)
		return
	}
	cacheDB := filepath.Join(dataDir, "cache.db")
	cache, err := store.Open(a.ctx, cacheDB)
	if err != nil {
		a.failInit(fmt.Errorf("open message cache: %w", err))
		return
	}

	maxMediaBytes := media.DefaultMaxBytes
	if a.prefs != nil {
		if mb := a.prefs.Get().CacheMaxMB; mb > 0 {
			maxMediaBytes = int64(mb) << 20
		}
	}

	mediaDir := filepath.Join(dataDir, "media-cache")
	mediaMgr, err := media.NewManager(mediaDir, cache, maxMediaBytes, func(e media.MediaEvent) {
		a.emit(eventWAMedia, e)
	})
	if err != nil {
		_ = cache.Close()
		a.failInit(fmt.Errorf("init media cache: %w", err))
		return
	}

	sessionDB := filepath.Join(dataDir, "session.db")
	mgr, err := wa.NewManager(a.ctx, sessionDB, cache, wa.Callbacks{
		OnStatus: func(s wa.Status) {
			a.signedOut.Store(s.State == wa.StateLoggedOut)
			if s.State == wa.StateLoggedOut {
				a.scheduleTrayUnread()
			}
			a.emit(eventWAStatus, s)
		},
		OnQR: func(q wa.QREvent) {
			a.emit(eventWAQR, q)
		},
		OnMessage: func(e wa.MessageEvent) {
			a.emit(eventWAMessage, e)
			a.scheduleTrayUnread()
			if e.Notify {
				go a.maybeNotify(e)
			}
		},
		OnReceipt: func(e wa.ReceiptEvent) {
			a.emit(eventWAReceipt, e)
		},
		OnPresence: func(e wa.PresenceEvent) {
			a.emit(eventWAPresence, e)
		},
		OnTyping: func(e wa.TypingEvent) {
			a.emit(eventWATyping, e)
		},
		OnContact: func(e wa.ContactEvent) {
			a.emit(eventWAContact, e)
		},
		OnSync: func(e wa.SyncEvent) {
			a.emit(eventWASync, e)
			a.scheduleTrayUnread()
		},
		OnReaction: func(e wa.ReactionEvent) {
			a.emit(eventWAReaction, e)
		},
		OnChatUpdate: func(e wa.ChatUpdateEvent) {
			a.emit(eventWAChatUpdate, e)
			a.scheduleTrayUnread()
		},
		SaveThumbnail:    mediaMgr.SaveThumbnail,
		StoreLocalFile:   mediaMgr.StoreLocalFile,
		EnsureDownloaded: mediaMgr.EnsureDownloaded,
		FetchLinkPreview: func(ctx context.Context, rawURL string) (*store.LinkPreview, []byte) {
			lp, err := mediaMgr.FetchLinkPreview(ctx, rawURL)
			if err != nil || lp == nil {
				return nil, nil
			}
			return lp, mediaMgr.ReadLinkThumbBytes(lp)
		},
		OnClearMedia: func() error {
			a.cancelAttachmentDrafts()
			return mediaMgr.ClearAll()
		},
		OnMediaSaved: mediaMgr.ScheduleEviction,
	})
	if err != nil {
		mediaMgr.Close()
		_ = cache.Close()
		a.failInit(fmt.Errorf("init whatsapp manager: %w", err))
		return
	}

	mediaMgr.SetBackend(mgr)
	if err = mgr.PrepareCache(a.ctx); err == nil {
		err = cache.Expire(a.ctx, time.Now().Unix(), nil)
	}
	if err != nil {
		mgr.Close()
		mediaMgr.Close()
		_ = cache.Close()
		a.failInit(fmt.Errorf("account cleanup failed, restart to retry: %w", err))
		return
	}

	a.mu.Lock()
	if a.shuttingDown {
		a.mu.Unlock()
		mediaMgr.Close()
		mgr.Close()
		_ = cache.Close()
		return
	}
	a.cache = cache
	a.mediaMgr = mediaMgr
	a.waMgr = mgr
	a.mu.Unlock()

	go a.expiryWorker(a.ctx, cache)
	a.emit(eventWAReady, true)
	a.scheduleTrayUnread()

	if err := mgr.Start(a.getCtx()); err != nil {
		log.Printf("app: whatsapp start error: %v", err)
	}
}

func (a *App) emit(eventName string, payload any) {
	if ctx := a.getCtx(); ctx != nil {
		runtime.EventsEmit(ctx, eventName, payload)
	}
}

func (a *App) failInit(err error) {
	log.Printf("app: %v", err)
	a.mu.Lock()
	a.initErr = err.Error()
	a.mu.Unlock()
	a.emit(eventWAStatus, wa.Status{
		State: wa.StateOffline,
		Error: err.Error(),
	})
}

func (a *App) shutdown(ctx context.Context) {
	a.cancelAttachmentDrafts()
	a.mu.Lock()
	a.shuttingDown = true
	mgr := a.waMgr
	mediaMgr := a.mediaMgr
	cache := a.cache
	tray := a.tray
	a.waMgr = nil
	a.mediaMgr = nil
	a.cache = nil
	a.tray = nil
	a.mu.Unlock()

	if tray != nil {
		tray.Close()
	}
	if a.notifReady.Load() && ctx != nil {
		runtime.CleanupNotifications(ctx)
	}
	if mediaMgr != nil {
		mediaMgr.Close()
	}
	if mgr != nil {
		mgr.Close()
	}
	if cache != nil {
		if err := cache.Close(); err != nil {
			log.Printf("app: close cache db: %v", err)
		}
	}
}

// IsWindowMaximised reports whether the main window is currently maximised.
func (a *App) IsWindowMaximised() bool {
	if a.ctx == nil {
		return false
	}
	return runtime.WindowIsMaximised(a.ctx)
}

// GetConnectionStatus returns the current WhatsApp connection status snapshot.
func (a *App) GetConnectionStatus() wa.Status {
	a.mu.Lock()
	mgr := a.waMgr
	initErr := a.initErr
	a.mu.Unlock()

	if mgr == nil {
		if initErr != "" {
			return wa.Status{State: wa.StateOffline, Error: initErr}
		}
		return wa.Status{State: wa.StateConnecting}
	}
	return mgr.Status()
}

// GetCurrentQR returns the latest QR pairing payload snapshot.
func (a *App) GetCurrentQR() wa.QREvent {
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()

	if mgr == nil {
		return wa.QREvent{Event: "idle"}
	}
	return mgr.CurrentQR()
}

// RequestNewQR starts a fresh QR pairing session.
func (a *App) RequestNewQR() error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.RequestNewQR(a.ctx)
}

// Reconnect attempts to reconnect an existing stored WhatsApp session.
func (a *App) Reconnect() error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.Reconnect()
}

// Logout unlinks the device from WhatsApp and clears local session and cache data.
func (a *App) Logout() error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	a.cancelAttachmentDrafts()
	return mgr.Logout(a.ctx)
}

// GetChats returns a cursor-paginated page of chats from the local SQLite cache.
func (a *App) ArchivedCount() (int, error) {
	st, err := a.store()
	if err != nil {
		return 0, err
	}
	return st.ArchivedCount(a.ctx)
}

func (a *App) GetChats(beforeTS int64, beforeID string, limit int, archived bool) ([]store.Chat, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	folder := 0
	if archived {
		folder = 1
	}
	chats, err := st.ListFolder(a.ctx, beforeTS, beforeID, limit, folder)
	if err != nil {
		return nil, err
	}
	a.resolveChatPreviews(chats)
	return chats, nil
}

// GetChat returns a single chat by ID from the local SQLite cache.
func (a *App) GetChat(chatID string) (*store.Chat, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	ch, err := st.GetChat(a.ctx, chatID)
	if err != nil || ch == nil {
		return ch, err
	}
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr != nil {
		if ch.LastMessagePreview != "" {
			ch.LastMessagePreview = mgr.ResolveMentionText(a.ctx, ch.LastMessagePreview)
		}
		if !ch.IsGroup {
			ch.Phone = mgr.ResolvePhoneNumber(a.ctx, ch.ID)
		}
	}
	return ch, nil
}

// SearchChats searches cached chats by display name, contact name, or JID.
func (a *App) SearchChats(query string, limit int) ([]store.Chat, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	chats, err := st.SearchChats(a.ctx, query, limit)
	if err != nil {
		return nil, err
	}
	a.resolveChatPreviews(chats)
	return chats, nil
}

func (a *App) resolveChatPreviews(chats []store.Chat) {
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr == nil {
		return
	}
	for i := range chats {
		if chats[i].LastMessagePreview != "" {
			chats[i].LastMessagePreview = mgr.ResolveMentionText(a.ctx, chats[i].LastMessagePreview)
		}
		if !chats[i].IsGroup {
			chats[i].Phone = mgr.ResolvePhoneNumber(a.ctx, chats[i].ID)
		}
	}
}

// GetMessages returns a cursor-paginated page of messages for a chat from the local SQLite cache.
func (a *App) GetMessages(chatID string, beforeTS int64, beforeID string, limit int) ([]store.Message, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	msgs, err := st.ListMessages(a.ctx, chatID, beforeTS, beforeID, limit)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	mgr := a.waMgr
	a.mu.Unlock()
	if mgr != nil {
		mgr.ResolveMessageNames(a.ctx, msgs)
	}
	return msgs, nil
}

func (a *App) GetMessage(chatID, id string) (*store.Message, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	msg, err := st.GetMessage(a.ctx, chatID, id)
	if err != nil || msg == nil {
		return msg, err
	}
	if mgr, err := a.manager(); err == nil {
		list := []store.Message{*msg}
		mgr.ResolveMessageNames(a.ctx, list)
		return &list[0], nil
	}
	return msg, nil
}

// GetContact returns a cached contact record by JID.
func (a *App) GetContact(jid string) (*store.Contact, error) {
	st, err := a.store()
	if err != nil {
		return nil, err
	}
	return st.GetContact(a.ctx, jid)
}

// GetCacheStats returns local cache counts for chats, messages, and contacts.
func (a *App) GetCacheStats() (store.Stats, error) {
	st, err := a.store()
	if err != nil {
		return store.Stats{}, err
	}
	return st.GetStats(a.ctx)
}

// SendMessage sends a text message (optionally replying to replyToID) and returns the stored message.
func (a *App) SendMessage(chatID, text, replyToID, owner string, preview bool) (store.Message, error) {
	mgr, err := a.manager()
	if err != nil {
		return store.Message{}, err
	}
	return mgr.SendText(a.ctx, chatID, text, replyToID, owner, preview)
}

// SendTyping notifies WhatsApp that the user is composing or paused in chatID.
func (a *App) SendTyping(chatID string, typing bool) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	return mgr.SendTyping(a.ctx, chatID, typing)
}

// MarkChatRead sends read receipts for unread incoming messages and clears the local unread counter.
func (a *App) MarkChatRead(chatID string) error {
	mgr, err := a.manager()
	if err != nil {
		return err
	}
	if err := mgr.MarkChatRead(a.ctx, chatID); err != nil {
		return err
	}
	a.scheduleTrayUnread()
	return nil
}

func (a *App) manager() (*wa.Manager, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.waMgr == nil {
		return nil, errors.New("whatsapp client is still initializing")
	}
	return a.waMgr, nil
}

func (a *App) store() (*store.Store, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.signedOut.Load() {
		return nil, errors.New("no linked account")
	}
	if a.cache == nil {
		return nil, errors.New("local cache is still initializing")
	}
	return a.cache, nil
}

func (a *App) expiryWorker(ctx context.Context, cache *store.Store) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if a.isShuttingDown() {
				return
			}
			if err := cache.Expire(ctx, now.Unix(), func(chat, id string) {
				a.emit(eventWAMessage, wa.MessageEvent{ChatID: chat, MessageID: id})
				a.scheduleTrayUnread()
			}); err != nil {
				log.Printf("expire messages: %v", err)
			}
		}
	}
}
