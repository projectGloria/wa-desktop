package wa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	_ "modernc.org/sqlite"

	"wa-desktop/internal/store"
)

// State represents the high-level WhatsApp connection state.
type State string

const (
	StateConnecting State = "connecting"
	StateOnline     State = "online"
	StateOffline    State = "offline"
	StateLoggedOut  State = "logged_out"
)

// Status is the small payload sent to the UI when connection state changes.
type Status struct {
	State     State  `json:"state"`
	Syncing   bool   `json:"syncing,omitempty"`
	SyncError string `json:"syncError,omitempty"`
	Phone     string `json:"phone,omitempty"`
	PushName  string `json:"pushName,omitempty"`
	Error     string `json:"error,omitempty"`
}

// QREvent is the payload emitted during device linking.
type QREvent struct {
	Event      string `json:"event"` // "code", "timeout", "success", "error", "idle"
	SVG        string `json:"svg,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Callbacks decouples the WhatsApp manager from Wails runtime events and media storage.
type Callbacks struct {
	OnStatus         func(Status)
	OnQR             func(QREvent)
	OnMessage        func(MessageEvent)
	OnReceipt        func(ReceiptEvent)
	OnPresence       func(PresenceEvent)
	OnTyping         func(TypingEvent)
	OnContact        func(ContactEvent)
	OnSync           func(SyncEvent)
	OnReaction       func(ReactionEvent)
	OnChatUpdate     func(ChatUpdateEvent)
	SaveThumbnail    func(chatID, msgID string, jpegBytes []byte) (string, error)
	StoreLocalFile   func(chatID, msgID, srcPath, mimeType string) (string, int64, error)
	EnsureDownloaded func(ctx context.Context, chatID, msgID string) (string, error)
	FetchLinkPreview func(ctx context.Context, rawURL string) (*store.LinkPreview, []byte)
	OnClearMedia     func()
}

// Manager owns the whatsmeow client and its SQLite session store.
type Manager struct {
	favoriteRefreshMu  sync.Mutex
	favoriteWaiters    map[string][]chan *waE2E.StickerMessage
	favoriteSyncMu     sync.Mutex
	favoritesSynced    *whatsmeow.Client
	contactSyncMu      sync.Mutex
	chatSettingsSyncMu sync.Mutex
	mu                 sync.Mutex
	statusMu           sync.Mutex
	offlineComplete    bool
	historyPending     int
	historyTail        chan struct{}
	historyCtx         context.Context
	cancelHistory      context.CancelFunc
	sessionCtx         context.Context
	sessionCancel      context.CancelFunc
	container          *sqlstore.Container
	client             *whatsmeow.Client
	cache              *store.Store
	cb                 Callbacks

	status   Status
	lastQR   QREvent
	qrCancel context.CancelFunc
	closed   bool

	groupFetchMu   sync.Mutex // Serializes group lookups; never held together with mu.
	groupCache     map[types.JID]groupMembers
	groupReceipts  map[string]map[string]struct{}
	fetchGroupInfo func(context.Context, types.JID) (*types.GroupInfo, error) // Test hook.
}

// NewManager opens the SQLite session DB in WAL mode and prepares the sqlstore container.
func NewManager(ctx context.Context, dbPath string, cache *store.Store, cb Callbacks) (*Manager, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}

	waStore.SetOSInfo("wa-desktop", [3]uint32{0, 1, 0})

	dsn := dbPath + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open session db: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL;"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply sqlite pragma journal_mode=WAL: %w", err)
	}

	dbLog := waLog.Stdout("WA-DB", "WARN", false)
	container := sqlstore.NewWithDB(db, "sqlite3", dbLog)
	if err := container.Upgrade(ctx); err != nil {
		_ = container.Close()
		return nil, fmt.Errorf("upgrade session store: %w", err)
	}

	sCtx, sCancel := context.WithCancel(context.Background())
	return &Manager{
		container:     container,
		cache:         cache,
		cb:            cb,
		sessionCtx:    sCtx,
		sessionCancel: sCancel,
		status:        Status{State: StateConnecting},
		lastQR:        QREvent{Event: "idle"},
	}, nil
}

// Start loads the stored device and either auto-reconnects or begins QR pairing.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	m.mu.Unlock()

	if err := m.initClient(ctx); err != nil {
		m.setStatus(Status{State: StateOffline, Error: err.Error()})
		return err
	}

	m.mu.Lock()
	if m.closed || m.client == nil || m.client.Store == nil {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	hasSession := m.client.Store.ID != nil
	cli := m.client
	m.mu.Unlock()

	if !hasSession {
		m.setStatus(Status{State: StateLoggedOut})
		return m.startQRFlow()
	}

	go m.syncContactsFromStore(cli)

	m.setStatus(Status{
		State:    StateConnecting,
		Phone:    cli.Store.ID.User,
		PushName: cli.Store.PushName,
	})
	if err := cli.Connect(); err != nil {
		m.setStatus(Status{
			State:    StateOffline,
			Phone:    cli.Store.ID.User,
			PushName: cli.Store.PushName,
			Error:    fmt.Sprintf("connect failed: %v", err),
		})
		return err
	}
	return nil
}

func (m *Manager) initClient(ctx context.Context) error {
	m.mu.Lock()
	if m.closed || m.container == nil {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	container := m.container
	m.mu.Unlock()

	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return fmt.Errorf("load device store: %w", err)
	}

	cliLog := waLog.Stdout("WA", "WARN", false)
	cli := whatsmeow.NewClient(device, cliLog)
	cli.SetMediaHTTPClient(&http.Client{Transport: progressTransport{http.DefaultTransport.(*http.Transport).Clone()}})
	cli.ManualHistorySyncDownload = true
	cli.EmitAppStateEventsOnFullSync = true
	// Keep retrying when the app starts offline. Pairing needs the connection error instead.
	cli.InitialAutoReconnect = device.ID != nil
	sessionCtx := m.getSessionCtx()
	cli.BackgroundEventCtx = sessionCtx
	cli.AddEventHandler(func(evt any) {
		m.handleEvent(cli, evt)
	})

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	if m.cancelHistory != nil {
		m.cancelHistory()
	}
	m.historyCtx, m.cancelHistory = context.WithCancel(sessionCtx)
	m.client = cli
	m.groupCache = nil
	m.mu.Unlock()
	return nil
}

func (m *Manager) handleEvent(cli *whatsmeow.Client, evt any) {
	m.mu.Lock()
	current := m.client
	m.mu.Unlock()
	if current != cli {
		return
	}
	switch e := evt.(type) {
	case *events.AppState:
		if err := m.applyFavoriteAction(context.Background(), e); err != nil {
			log.Printf("wa: save favorite sticker: %v", err)
		}
	case *events.Connected:
		m.mu.Lock()
		phone, pushName := m.currentIdentityLocked()
		cli := m.client
		m.mu.Unlock()
		m.setQR(QREvent{Event: "idle"})
		m.setStatus(Status{State: StateOnline, Phone: phone, PushName: pushName})
		go m.syncContactsFromStore(cli)
		if cli != nil {
			go func() {
				if err := cli.SendPresence(context.Background(), types.PresenceAvailable); err != nil {
					log.Printf("wa: send available presence failed: %v", err)
				}
			}()
			go m.syncChatSettingsFromStore(cli, true)
		}

	case *events.OfflineSyncPreview:
		m.updateStatus(func() { m.offlineComplete = false })
	case *events.OfflineSyncCompleted:
		m.updateStatus(func() { m.offlineComplete = true })

	case *events.Disconnected:
		m.mu.Lock()
		closed := m.closed
		loggedIn := m.client != nil && m.client.Store != nil && m.client.Store.ID != nil
		phone, pushName := m.currentIdentityLocked()
		m.mu.Unlock()
		if !closed && loggedIn {
			m.setStatus(Status{State: StateOffline, Phone: phone, PushName: pushName})
		}

	case *events.PairSuccess:
		m.setStatus(Status{
			State:    StateConnecting,
			Phone:    e.ID.User,
			PushName: e.BusinessName,
		})

	case *events.LoggedOut:
		log.Printf("wa: logged out externally (onConnect=%v reason=%v)", e.OnConnect, e.Reason)
		m.mu.Lock()
		if m.qrCancel != nil {
			m.qrCancel()
			m.qrCancel = nil
		}
		cli := m.client
		m.client = nil
		m.mu.Unlock()
		m.resetSessionCtx()
		m.stopHistory()
		if cli != nil {
			cli.Disconnect()
			if cli.Store != nil {
				if err := cli.Store.Delete(context.Background()); err != nil {
					log.Printf("wa: failed to delete local device store after external logout: %v", err)
				}
			}
		}
		if m.cache != nil {
			if err := m.cache.Clear(context.Background()); err != nil {
				log.Printf("wa: failed to clear cache after external logout: %v", err)
			}
		}
		if m.cb.OnClearMedia != nil {
			m.cb.OnClearMedia()
		}
		m.setQR(QREvent{Event: "idle"})
		m.setStatus(Status{
			State: StateLoggedOut,
			Error: "Session was unlinked from your phone.",
		})

	case *events.StreamReplaced:
		m.mu.Lock()
		phone, pushName := m.currentIdentityLocked()
		m.mu.Unlock()
		m.setStatus(Status{
			State:    StateOffline,
			Phone:    phone,
			PushName: pushName,
			Error:    "Connection replaced by another client using this session.",
		})

	case *events.ConnectFailure:
		m.mu.Lock()
		phone, pushName := m.currentIdentityLocked()
		m.mu.Unlock()
		m.setStatus(Status{
			State:    StateOffline,
			Phone:    phone,
			PushName: pushName,
			Error:    e.PermanentDisconnectDescription(),
		})

	case *events.Message:
		if e.Info.IsFromMe && e.Info.Sender.Device == 0 {
			response := e.Message.GetProtocolMessage().GetPeerDataOperationRequestResponseMessage()
			if response != nil && response.GetPeerDataOperationRequestType() == waE2E.PeerDataOperationRequestType_UPLOAD_STICKER {
				m.handleStickerRefresh(response)
			}
		}
		if notif := e.Message.GetProtocolMessage().GetHistorySyncNotification(); e.Info.IsFromMe && notif != nil {
			m.queueHistoryDownload(notif)
		} else {
			m.handleMessage(e)
		}

	case *events.Receipt:
		m.handleReceipt(e)

	case *events.Presence:
		m.handlePresence(e)

	case *events.ChatPresence:
		m.handleChatPresence(e)

	case *events.PushName:
		m.handlePushName(e)

	case *events.Contact:
		m.handleContact(e)

	case *events.Mute:
		m.handleMuteEvent(e)

	case *events.Archive:
		m.handleArchiveEvent(e)

	case *events.Pin:
		m.handlePinEvent(e)

	case *events.MarkChatAsRead:
		m.handleMarkChatAsRead(e)

	case *events.GroupInfo:
		m.forgetGroupParticipants(e.JID)
		m.handleGroupInfoEvent(e)

	case *events.JoinedGroup:
		m.handleJoinedGroupEvent(e)

	case *events.AppStateSyncComplete:
		m.mu.Lock()
		cli := m.client
		m.mu.Unlock()
		go m.syncContactsFromStore(cli)
		go m.syncChatSettingsFromStore(cli, false)
	}
}

// Reconnect attempts to reconnect an existing logged-in session.
func (m *Manager) Reconnect() error {
	m.mu.Lock()
	if m.closed || m.client == nil || m.client.Store == nil || m.client.Store.ID == nil {
		m.mu.Unlock()
		return errors.New("no active session to reconnect")
	}
	cli := m.client
	phone, pushName := m.currentIdentityLocked()
	m.mu.Unlock()

	m.setStatus(Status{State: StateConnecting, Phone: phone, PushName: pushName})
	cli.Disconnect()
	if err := cli.Connect(); err != nil {
		m.setStatus(Status{State: StateOffline, Phone: phone, PushName: pushName, Error: err.Error()})
		return err
	}
	return nil
}

// Logout unlinks the device from WhatsApp, clears local session data, and starts a fresh QR flow.
func (m *Manager) Logout(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	if m.qrCancel != nil {
		m.qrCancel()
		m.qrCancel = nil
	}
	cli := m.client
	m.client = nil
	m.mu.Unlock()

	m.resetSessionCtx()
	m.stopHistory()
	if cli != nil {
		if err := cli.Logout(ctx); err != nil {
			log.Printf("wa: server logout returned error (forcing local unlink): %v", err)
			cli.Disconnect()
			if cli.Store != nil {
				if delErr := cli.Store.Delete(ctx); delErr != nil {
					log.Printf("wa: local device store delete failed: %v", delErr)
				}
			}
		}
	}

	if m.cache != nil {
		if err := m.cache.Clear(ctx); err != nil {
			log.Printf("wa: clear local message cache on logout failed: %v", err)
		}
	}
	if m.cb.OnClearMedia != nil {
		m.cb.OnClearMedia()
	}

	m.setQR(QREvent{Event: "idle"})
	m.setStatus(Status{State: StateLoggedOut})

	return m.RequestNewQR(ctx)
}

// Status returns the current connection status snapshot.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// CurrentQR returns the latest QR event snapshot.
func (m *Manager) CurrentQR() QREvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastQR
}

// Close disconnects the WhatsApp client and closes the SQLite session store cleanly.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	if m.qrCancel != nil {
		m.qrCancel()
		m.qrCancel = nil
	}
	cli := m.client
	m.client = nil
	container := m.container
	m.container = nil
	if m.sessionCancel != nil {
		m.sessionCancel()
	}
	m.mu.Unlock()

	m.stopHistory()
	if cli != nil {
		cli.Disconnect()
	}
	if container != nil {
		if err := container.Close(); err != nil {
			log.Printf("wa: close session container: %v", err)
		}
	}
}

func (m *Manager) currentIdentityLocked() (string, string) {
	if m.client == nil || m.client.Store == nil {
		return "", ""
	}
	phone := ""
	if m.client.Store.ID != nil {
		phone = m.client.Store.ID.User
	}
	return phone, m.client.Store.PushName
}

func (m *Manager) setStatus(s Status) {
	m.updateStatus(func() {
		if s.State != StateOnline {
			m.offlineComplete = false
		} else {
			s.SyncError = m.status.SyncError
		}
		m.status = s
	})
}

// Serialize publication as the socket and the history worker can finish in either order.
func (m *Manager) updateStatus(change func()) {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	m.mu.Lock()
	before := m.status
	change()
	m.status.Syncing = m.status.State == StateOnline && (!m.offlineComplete || m.historyPending > 0)
	next := m.status
	m.mu.Unlock()
	if next != before && m.cb.OnStatus != nil {
		m.cb.OnStatus(next)
	}
}

func (m *Manager) setQR(q QREvent) {
	m.mu.Lock()
	m.lastQR = q
	cb := m.cb.OnQR
	m.mu.Unlock()
	if cb != nil {
		cb(q)
	}
}

func (m *Manager) getSessionCtx() context.Context {
	m.mu.Lock()
	ctx := m.sessionCtx
	m.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (m *Manager) resetSessionCtx() {
	m.mu.Lock()
	if m.sessionCancel != nil {
		m.sessionCancel()
	}
	m.sessionCtx, m.sessionCancel = context.WithCancel(context.Background())
	m.mu.Unlock()
}
