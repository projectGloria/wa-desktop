package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"wa-desktop/internal/store"
)

const (
	// DefaultMaxBytes caps the on-disk media cache at 250 MB.
	DefaultMaxBytes int64 = 250 << 20
	// MaxUploadBytes caps incoming drag/paste uploads at 64 MB.
	MaxUploadBytes int64 = 64 << 20
	// avatarNegTTL prevents re-querying WhatsApp for contacts without a profile picture.
	avatarNegTTL = 6 * time.Hour
	// avatarCacheTTL refreshes cached avatars lazily after 24 hours.
	avatarCacheTTL = 24 * time.Hour
	// maxAvatarConcurrency bounds concurrent profile picture requests so scrolling never spams WhatsApp.
	maxAvatarConcurrency = 4
)

// MediaEvent is the small payload emitted to the frontend when a media item changes state.
type MediaEvent struct {
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
	Status    string `json:"status"` // pending, downloading, ready, error
	Error     string `json:"error,omitempty"`
}

// CacheStats summarizes current media disk cache usage.
type CacheStats struct {
	UsedBytes int64 `json:"usedBytes"`
	MaxBytes  int64 `json:"maxBytes"`
	FileCount int   `json:"fileCount"`
}

// Backend abstracts the WhatsApp client operations needed by the media manager.
type Backend interface {
	DownloadMediaToFile(ctx context.Context, msgType string, rec store.MediaRecord, dst *os.File) error
	GetProfilePictureURL(ctx context.Context, jid string) (string, error)
	SendVoice(ctx context.Context, chatID, path, replyToID string) (store.Message, error)
	SendMediaFile(ctx context.Context, chatID, filePath, origName, caption, replyToID string) (store.Message, error)
}

// Manager owns the on-disk media cache (files, thumbnails, avatars) and lazy downloads.
type Manager struct {
	baseDir         string
	filesDir        string
	thumbsDir       string
	avatarDir       string
	customAvatarDir string
	maxBytes        int64

	store       *store.Store
	backend     Backend
	onEvent     func(MediaEvent)
	httpCli     *http.Client
	linkHTTPCli *http.Client
	handler     http.Handler

	lifeCtx    context.Context
	lifeCancel context.CancelFunc
	workCtx    context.Context // Child of lifeCtx for downloads; renewed by ClearAll. Guarded by mu.
	workCancel context.CancelFunc

	mu           sync.Mutex
	workers      sync.WaitGroup
	linkSem      chan struct{}
	evictMu      sync.Mutex
	inFlight     map[string]*inFlightCall
	linkInFlight map[string]*linkInFlightCall
	avatarNeg    map[string]time.Time
	avatarSem    chan struct{}
	evictTrigger chan struct{}
}

type linkInFlightCall struct {
	done chan struct{}
	lp   *store.LinkPreview
	err  error
}

type inFlightCall struct {
	done chan struct{}
	path string
	err  error
}

// NewManager creates the media cache directories and returns a ready Manager.
func NewManager(baseDir string, st *store.Store, maxBytes int64, onEvent func(MediaEvent)) (*Manager, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	filesDir := filepath.Join(baseDir, "files")
	thumbsDir := filepath.Join(baseDir, "thumbs")
	avatarDir := filepath.Join(baseDir, "avatars")
	customAvatarDir := filepath.Join(baseDir, "custom-avatars")
	for _, d := range []string{filesDir, thumbsDir, avatarDir, customAvatarDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("create media cache dir %s: %w", d, err)
		}
	}
	if st != nil {
		if err := st.ResetInterruptedDownloads(context.Background()); err != nil {
			return nil, err
		}
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	workCtx, workCancel := context.WithCancel(lifeCtx)
	m := &Manager{
		baseDir:         baseDir,
		filesDir:        filesDir,
		thumbsDir:       thumbsDir,
		avatarDir:       avatarDir,
		customAvatarDir: customAvatarDir,
		maxBytes:        maxBytes,
		store:           st,
		onEvent:         onEvent,
		httpCli:         &http.Client{Timeout: 15 * time.Second},
		linkHTTPCli:     safeLinkHTTPClient(),
		lifeCtx:         lifeCtx,
		lifeCancel:      lifeCancel,
		workCtx:         workCtx,
		workCancel:      workCancel,
		inFlight:        make(map[string]*inFlightCall),
		linkInFlight:    make(map[string]*linkInFlightCall),
		avatarNeg:       make(map[string]time.Time),
		linkSem:         make(chan struct{}, 6),
		avatarSem:       make(chan struct{}, maxAvatarConcurrency),
		evictTrigger:    make(chan struct{}, 1),
	}
	m.handler = m.buildHandler()
	go m.evictLoop()
	return m, nil
}

// Close cancels any in-flight background media or avatar fetches.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.lifeCancel != nil {
		m.lifeCancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
	if m.httpCli != nil {
		m.httpCli.CloseIdleConnections()
	}
	if m.linkHTTPCli != nil {
		m.linkHTTPCli.CloseIdleConnections()
	}
}

func (m *Manager) ScheduleEviction() {
	if m.evictTrigger == nil {
		return
	}
	select {
	case m.evictTrigger <- struct{}{}:
	default:
	}
}

func (m *Manager) evictLoop() {
	for {
		select {
		case <-m.lifeCtx.Done():
			return
		case <-m.evictTrigger:
			select {
			case <-m.lifeCtx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			if m.store != nil {
				m.evictIfNeeded()
			}
		}
	}
}

// SetBackend attaches the WhatsApp backend once initialized.
func (m *Manager) SetBackend(b Backend) {
	m.mu.Lock()
	m.backend = b
	m.mu.Unlock()
}

func (m *Manager) getBackend() Backend {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.backend
}

// SaveThumbnail writes a JPEG thumbnail blob to disk and returns its absolute path.
func (m *Manager) SaveThumbnail(chatID, msgID string, jpegBytes []byte) (string, error) {
	if len(jpegBytes) == 0 || chatID == "" || msgID == "" {
		return "", nil
	}
	dst := filepath.Join(m.thumbsDir, mediaHash(chatID, msgID)+".jpg")
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	tmpFile, err := os.CreateTemp(m.thumbsDir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create thumbnail temp: %w", err)
	}
	tmp := tmpFile.Name()
	_, writeErr := tmpFile.Write(jpegBytes)
	closeErr := tmpFile.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if writeErr != nil {
			return "", fmt.Errorf("write thumbnail temp: %w", writeErr)
		}
		return "", fmt.Errorf("close thumbnail temp: %w", closeErr)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("rename thumbnail: %w", err)
	}
	m.ScheduleEviction()
	return dst, nil
}

// StoreLocalFile copies a user-selected/sent file into the media cache so outgoing media
// renders immediately without re-downloading from WhatsApp.
func (m *Manager) StoreLocalFile(chatID, msgID, srcPath, mimeType string) (string, int64, error) {
	dst := m.filePathFor(chatID, msgID, mimeType)
	src, err := os.Open(srcPath)
	if err != nil {
		return "", 0, fmt.Errorf("open source file: %w", err)
	}
	defer func() { _ = src.Close() }()

	out, err := os.CreateTemp(m.filesDir, ".tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("create cached file: %w", err)
	}
	tmp := out.Name()
	n, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("copy into cache: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("close cached file: %w", closeErr)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("commit cached file: %w", err)
	}
	m.ScheduleEviction()
	return dst, n, nil
}

// EnsureDownloaded downloads and decrypts the attachment for (chatID, msgID) on demand,
// deduplicating concurrent requests and enforcing the disk cache size limit.
func (m *Manager) EnsureDownloaded(ctx context.Context, chatID, msgID string) (string, error) {
	if chatID == "" || msgID == "" {
		return "", errors.New("missing chatId or messageId")
	}

	item, err := m.store.GetMedia(ctx, chatID, msgID)
	if err != nil {
		return "", err
	}
	if item == nil {
		return "", errors.New("media record not found")
	}

	if item.Record.Status == "ready" && item.Record.Path != "" {
		if _, statErr := os.Stat(item.Record.Path); statErr == nil {
			_ = m.store.TouchMedia(ctx, chatID, msgID)
			return item.Record.Path, nil
		}
	}

	key := chatID + "\x00" + msgID
	m.mu.Lock()
	if existing, ok := m.inFlight[key]; ok {
		m.mu.Unlock()
		select {
		case <-existing.done:
			return existing.path, existing.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &inFlightCall{done: make(chan struct{})}
	work := m.workCtx
	if work.Err() != nil {
		m.mu.Unlock()
		return "", work.Err()
	}
	m.workers.Add(1)
	m.inFlight[key] = call
	m.mu.Unlock()
	go func() {
		defer m.workers.Done()
		dlCtx, cancel := context.WithTimeout(work, 60*time.Second)
		defer cancel()
		path, dlErr := m.downloadOnce(dlCtx, item)

		m.mu.Lock()
		call.path = path
		call.err = dlErr
		close(call.done)
		delete(m.inFlight, key)
		m.mu.Unlock()

		if dlErr == nil {
			m.ScheduleEviction()
		}
	}()

	select {
	case <-call.done:
		return call.path, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (m *Manager) downloadOnce(ctx context.Context, item *store.MediaWithType) (string, error) {
	backend := m.getBackend()
	if backend == nil {
		return "", errors.New("whatsapp client not ready")
	}
	rec := item.Record
	if rec.DirectPath == "" && rec.MediaURL == "" {
		return "", errors.New("media download info unavailable (older cached message)")
	}

	_ = m.store.UpdateMediaState(ctx, rec.ChatID, rec.MessageID, "", 0, "downloading")
	m.emit(MediaEvent{ChatID: rec.ChatID, MessageID: rec.MessageID, Status: "downloading"})

	dst := m.filePathFor(rec.ChatID, rec.MessageID, rec.Mime)
	f, err := os.CreateTemp(m.filesDir, ".part-*")
	if err != nil {
		return "", m.failDownload(ctx, rec, fmt.Errorf("create temp media file: %w", err))
	}
	tmp := f.Name()

	dlErr := backend.DownloadMediaToFile(ctx, item.MsgType, rec, f)
	info, statErr := f.Stat()
	closeErr := f.Close()
	if dlErr != nil {
		_ = os.Remove(tmp)
		return "", m.failDownload(ctx, rec, dlErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", m.failDownload(ctx, rec, closeErr)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", m.failDownload(ctx, rec, fmt.Errorf("commit media file: %w", err))
	}
	ApplyMOTW(dst)

	var size int64
	if statErr == nil && info != nil {
		size = info.Size()
	}
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := m.store.UpdateMediaState(dbCtx, rec.ChatID, rec.MessageID, dst, size, "ready"); err != nil {
		dbCancel()
		_ = os.Remove(dst)
		return "", fmt.Errorf("publish downloaded file: %w", err)
	}
	dbCancel()
	m.emit(MediaEvent{ChatID: rec.ChatID, MessageID: rec.MessageID, Status: "ready"})
	return dst, nil
}

func (m *Manager) failDownload(_ context.Context, rec store.MediaRecord, err error) error {
	log.Printf("media: download failed (chat=%s id=%s): %v", rec.ChatID, rec.MessageID, err)
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = m.store.UpdateMediaState(dbCtx, rec.ChatID, rec.MessageID, "", 0, "error")
	dbCancel()
	m.emit(MediaEvent{
		ChatID:    rec.ChatID,
		MessageID: rec.MessageID,
		Status:    "error",
		Error:     err.Error(),
	})
	return err
}

// EnsureAvatar returns the local path of a contact/group profile picture, fetching lazily if needed.
// Local custom avatars take precedence over WhatsApp avatars.
// Returns ("", nil) when the contact has no profile picture or privacy hides it.
func (m *Manager) EnsureAvatar(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil
	}
	if m.store != nil {
		if lo, err := m.store.GetLocalOverride(ctx, jid); err == nil && lo != nil && lo.AvatarPath != "" {
			if info, statErr := os.Stat(lo.AvatarPath); statErr == nil && info.Size() > 0 {
				return lo.AvatarPath, nil
			}
		}
	}
	dst := filepath.Join(m.avatarDir, mediaHash("avatar", jid)+".jpg")
	if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
		if time.Since(info.ModTime()) < avatarCacheTTL {
			return dst, nil
		}
	}

	m.mu.Lock()
	if negUntil, ok := m.avatarNeg[jid]; ok && time.Now().Before(negUntil) {
		m.mu.Unlock()
		if _, err := os.Stat(dst); err == nil {
			return dst, nil
		}
		return "", nil
	}
	key := "avatar\x00" + jid
	if existing, ok := m.inFlight[key]; ok {
		m.mu.Unlock()
		select {
		case <-existing.done:
			return existing.path, existing.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &inFlightCall{done: make(chan struct{})}
	work := m.workCtx
	if work.Err() != nil {
		m.mu.Unlock()
		return "", work.Err()
	}
	m.workers.Add(1)
	m.inFlight[key] = call
	m.mu.Unlock()
	go func() {
		defer m.workers.Done()
		avCtx, cancel := context.WithTimeout(work, 20*time.Second)
		defer cancel()
		path, err := m.fetchAvatarOnce(avCtx, jid, dst)

		m.mu.Lock()
		call.path = path
		call.err = err
		close(call.done)
		delete(m.inFlight, key)
		m.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.path, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

type fullAvatarBackend interface {
	GetFullProfilePictureURL(ctx context.Context, jid string) (string, error)
}

// EnsureAvatarFull returns a local path to the full-resolution profile picture for jid,
// preferring local custom avatars and falling back to the preview avatar if unavailable.
func (m *Manager) EnsureAvatarFull(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil
	}
	if m.store != nil {
		if lo, err := m.store.GetLocalOverride(ctx, jid); err == nil && lo != nil && lo.AvatarPath != "" {
			if info, statErr := os.Stat(lo.AvatarPath); statErr == nil && info.Size() > 0 {
				return lo.AvatarPath, nil
			}
		}
	}
	dst := filepath.Join(m.avatarDir, mediaHash("avatar-full", jid)+".jpg")
	if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
		if time.Since(info.ModTime()) < avatarCacheTTL {
			return dst, nil
		}
	}

	m.mu.Lock()
	if negUntil, ok := m.avatarNeg[jid]; ok && time.Now().Before(negUntil) {
		m.mu.Unlock()
		return m.EnsureAvatar(ctx, jid)
	}
	m.mu.Unlock()

	backend := m.getBackend()
	fb, ok := backend.(fullAvatarBackend)
	if !ok || fb == nil {
		return m.EnsureAvatar(ctx, jid)
	}

	key := "avatar-full\x00" + jid
	m.mu.Lock()
	if existing, found := m.inFlight[key]; found {
		m.mu.Unlock()
		select {
		case <-existing.done:
			if existing.path != "" {
				return existing.path, existing.err
			}
			return m.EnsureAvatar(ctx, jid)
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &inFlightCall{done: make(chan struct{})}
	work := m.workCtx
	if work.Err() != nil {
		m.mu.Unlock()
		return "", work.Err()
	}
	m.workers.Add(1)
	m.inFlight[key] = call
	m.mu.Unlock()
	go func() {
		defer m.workers.Done()
		avCtx, cancel := context.WithTimeout(work, 20*time.Second)
		defer cancel()
		path, err := m.fetchAvatarURLToFile(avCtx, fb.GetFullProfilePictureURL, jid, dst, false)

		m.mu.Lock()
		call.path = path
		call.err = err
		close(call.done)
		delete(m.inFlight, key)
		m.mu.Unlock()
	}()

	var (
		path string
		err  error
	)
	select {
	case <-call.done:
		path, err = call.path, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}

	if err == nil && path != "" {
		return path, nil
	}
	return m.EnsureAvatar(ctx, jid)
}

func (m *Manager) fetchAvatarOnce(ctx context.Context, jid, dst string) (string, error) {
	backend := m.getBackend()
	if backend == nil {
		return "", nil
	}
	return m.fetchAvatarURLToFile(ctx, backend.GetProfilePictureURL, jid, dst, true)
}

func (m *Manager) fetchAvatarURLToFile(
	ctx context.Context,
	getURL func(context.Context, string) (string, error),
	jid, dst string,
	cacheNeg bool,
) (string, error) {
	select {
	case m.avatarSem <- struct{}{}:
		defer func() { <-m.avatarSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	url, err := getURL(ctx, jid)
	if err != nil {
		return "", err
	}
	if url == "" {
		if cacheNeg {
			m.mu.Lock()
			m.avatarNeg[jid] = time.Now().Add(avatarNegTTL)
			m.mu.Unlock()
		}
		_ = os.Remove(dst)
		return "", nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := m.httpCli.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		if cacheNeg {
			m.mu.Lock()
			m.avatarNeg[jid] = time.Now().Add(avatarNegTTL)
			m.mu.Unlock()
		}
		_ = os.Remove(dst)
		return "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("avatar fetch http %d", resp.StatusCode)
	}

	const maxAvatarBytes = 4 << 20
	f, err := os.CreateTemp(m.avatarDir, ".tmp-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxAvatarBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	if n > maxAvatarBytes {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("avatar image exceeds %d bytes", maxAvatarBytes)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	m.ScheduleEviction()
	return dst, nil
}

// SetCustomAvatar copies a user-selected image into the persistent custom-avatars directory
// and records the local override in SQLite.
func (m *Manager) SetCustomAvatar(ctx context.Context, jid, srcPath string) (string, error) {
	if jid == "" || srcPath == "" {
		return "", errors.New("missing jid or source path")
	}
	ext := strings.ToLower(filepath.Ext(srcPath))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
	default:
		ext = ".jpg"
	}

	var prevPath string
	if m.store != nil {
		if prev, err := m.store.GetLocalOverride(ctx, jid); err == nil && prev != nil && prev.AvatarPath != "" {
			prevPath = prev.AvatarPath
		}
	}

	dst := filepath.Join(m.customAvatarDir, mediaHash("custom-avatar", jid)+ext)
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open custom avatar: %w", err)
	}
	defer func() { _ = src.Close() }()

	const maxCustomAvatarBytes = 10 << 20
	out, err := os.CreateTemp(m.customAvatarDir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create custom avatar: %w", err)
	}
	tmp := out.Name()
	n, copyErr := io.Copy(out, io.LimitReader(src, maxCustomAvatarBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", fmt.Errorf("copy custom avatar: %w", copyErr)
		}
		return "", fmt.Errorf("close custom avatar: %w", closeErr)
	}
	if n > maxCustomAvatarBytes {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("custom avatar exceeds %d MB limit", maxCustomAvatarBytes>>20)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("commit custom avatar: %w", err)
	}
	if m.store != nil {
		if err := m.store.SetLocalAvatarPath(ctx, jid, dst); err != nil {
			return "", err
		}
	}
	if prevPath != "" && prevPath != dst {
		_ = os.Remove(prevPath)
	}
	return dst, nil
}

// ClearCustomAvatar removes any local custom avatar override for jid.
func (m *Manager) ClearCustomAvatar(ctx context.Context, jid string) error {
	if jid == "" {
		return nil
	}
	if m.store != nil {
		if prev, err := m.store.GetLocalOverride(ctx, jid); err == nil && prev != nil && prev.AvatarPath != "" {
			_ = os.Remove(prev.AvatarPath)
		}
		if err := m.store.SetLocalAvatarPath(ctx, jid, ""); err != nil {
			return err
		}
	}
	return nil
}

// InvalidateAvatar removes the cached WhatsApp profile picture for jid so the next request re-fetches it.
func (m *Manager) InvalidateAvatar(jid string) {
	if jid == "" {
		return
	}
	_ = os.Remove(filepath.Join(m.avatarDir, mediaHash("avatar", jid)+".jpg"))
	_ = os.Remove(filepath.Join(m.avatarDir, mediaHash("avatar-full", jid)+".jpg"))
	m.mu.Lock()
	delete(m.avatarNeg, jid)
	m.mu.Unlock()
}

// CacheAvatarBytes immediately writes new avatar bytes to the avatar cache for jid.
func (m *Manager) CacheAvatarBytes(jid string, data []byte) {
	if jid == "" || len(data) == 0 {
		return
	}
	for _, prefix := range []string{"avatar", "avatar-full"} {
		dst := filepath.Join(m.avatarDir, mediaHash(prefix, jid)+".jpg")
		tmpFile, err := os.CreateTemp(m.avatarDir, ".tmp-*")
		if err != nil {
			continue
		}
		tmp := tmpFile.Name()
		_, wErr := tmpFile.Write(data)
		cErr := tmpFile.Close()
		if wErr != nil || cErr != nil {
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
		}
	}
	m.mu.Lock()
	delete(m.avatarNeg, jid)
	m.mu.Unlock()
	m.ScheduleEviction()
}

// SetMaxBytes updates the disk cache size cap and triggers LRU eviction if needed.
func (m *Manager) SetMaxBytes(maxBytes int64) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	m.mu.Lock()
	m.maxBytes = maxBytes
	m.mu.Unlock()
	m.ScheduleEviction()
}

func (m *Manager) currentMaxBytes() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maxBytes
}

// evictIfNeeded removes least-recently-used media files when total cache size exceeds maxBytes.
func (m *Manager) evictIfNeeded() {
	m.evictMu.Lock()
	defer m.evictMu.Unlock()

	ctx, cancel := context.WithTimeout(m.opCtx(), 15*time.Second)
	defer cancel()

	records, err := m.store.ListReadyMediaLRU(ctx)
	if err != nil {
		log.Printf("media: list lru failed: %v", err)
		return
	}

	maxBytes := m.currentMaxBytes()
	var filesTotal int64
	for _, r := range records {
		filesTotal += r.Size
	}
	auxTotal := dirSizeBytes(m.thumbsDir) + dirSizeBytes(m.avatarDir)
	total := filesTotal + auxTotal
	if total <= maxBytes {
		return
	}

	target := (maxBytes * 85) / 100
	for _, r := range records {
		if total <= target {
			break
		}
		if r.Path != "" {
			if err := os.Remove(r.Path); err != nil && !os.IsNotExist(err) {
				log.Printf("media: remove evicted file failed: %v", err)
				continue
			}
		}
		if err := m.store.MarkMediaEvicted(ctx, r.ChatID, r.MessageID); err != nil {
			log.Printf("media: mark evicted failed: %v", err)
			continue
		}
		total -= r.Size
	}

	if total > target {
		freed, _ := evictOldestFiles(m.avatarDir, total-target)
		total -= freed
	}
	if total > target {
		_, removed := evictOldestFiles(m.thumbsDir, total-target)
		if err := m.store.ClearThumbPaths(ctx, removed); err != nil {
			log.Printf("media: forget evicted thumbnails failed: %v", err)
		}
	}
}

// Stats computes current disk usage across files, thumbs, and avatars.
func (m *Manager) Stats() CacheStats {
	var used int64
	var count int
	for _, dir := range []string{m.filesDir, m.thumbsDir, m.avatarDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if info, err := e.Info(); err == nil {
				used += info.Size()
				count++
			}
		}
	}
	return CacheStats{
		UsedBytes: used,
		MaxBytes:  m.currentMaxBytes(),
		FileCount: count,
	}
}

// Clear removes all cached media files and avatars from disk while preserving embedded thumbnails
// and skipping active temporary files.
func (m *Manager) Clear() error {
	m.evictMu.Lock()
	defer m.evictMu.Unlock()

	for _, dir := range []string{m.filesDir, m.avatarDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".part-") || strings.HasPrefix(name, ".tmp-") {
				continue
			}
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	m.mu.Lock()
	m.avatarNeg = make(map[string]time.Time)
	m.mu.Unlock()
	return nil
}

// ClearAll cancels running downloads and removes everything stored for the account, including
// thumbnails and custom avatars. Used on logout.
func (m *Manager) ClearAll() error {
	m.mu.Lock()
	m.workCancel()
	m.mu.Unlock()
	m.workers.Wait()
	defer func() {
		m.mu.Lock()
		m.workCtx, m.workCancel = context.WithCancel(m.lifeCtx)
		m.mu.Unlock()
	}()
	m.mu.Lock()
	m.avatarNeg = make(map[string]time.Time)
	m.mu.Unlock()

	m.evictMu.Lock()
	defer m.evictMu.Unlock()
	var errs []error
	for _, dir := range []string{m.filesDir, m.thumbsDir, m.avatarDir, m.customAvatarDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			// A cancelled download removes its own open temp file.
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) && !strings.HasPrefix(e.Name(), ".") {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// ClearCache removes all cached media files from disk and resets SQLite media rows to pending.
func (m *Manager) ClearCache(ctx context.Context) error {
	if err := m.Clear(); err != nil {
		return err
	}
	if m.store == nil {
		return nil
	}
	records, err := m.store.ListReadyMediaLRU(ctx)
	if err != nil {
		return err
	}
	for _, r := range records {
		_ = m.store.MarkMediaEvicted(ctx, r.ChatID, r.MessageID)
	}
	return nil
}

func (m *Manager) filePathFor(chatID, msgID, mimeType string) string {
	ext := extFromMime(mimeType)
	return filepath.Join(m.filesDir, mediaHash(chatID, msgID)+ext)
}

func (m *Manager) emit(evt MediaEvent) {
	if m.onEvent != nil {
		m.onEvent(evt)
	}
}

func mediaHash(a, b string) string {
	h := sha256.Sum256([]byte(a + "\x00" + b))
	return hex.EncodeToString(h[:16])
}

var safeExtensions = map[string]string{
	"image/jpeg":         ".jpg",
	"image/jpg":          ".jpg",
	"image/png":          ".png",
	"image/webp":         ".webp",
	"image/gif":          ".gif",
	"image/bmp":          ".bmp",
	"image/heic":         ".heic",
	"image/heif":         ".heif",
	"video/mp4":          ".mp4",
	"video/webm":         ".webm",
	"video/quicktime":    ".mov",
	"video/3gpp":         ".3gp",
	"audio/ogg":          ".ogg",
	"audio/opus":         ".opus",
	"audio/mpeg":         ".mp3",
	"audio/mp4":          ".m4a",
	"audio/aac":          ".aac",
	"audio/wav":          ".wav",
	"audio/x-wav":        ".wav",
	"audio/amr":          ".amr",
	"application/pdf":    ".pdf",
	"text/plain":         ".txt",
	"text/csv":           ".csv",
	"application/json":   ".json",
	"application/zip":    ".zip",
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
	"application/vnd.ms-excel": ".xls",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.ms-powerpoint":                                             ".ppt",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
}

func extFromMime(mimeType string) string {
	base := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if ext, ok := safeExtensions[base]; ok {
		return ext
	}
	return ".bin"
}

func (m *Manager) opCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.workCtx != nil {
		return m.workCtx
	}
	return context.Background()
}

// RemoveFiles best-effort deletes orphaned media/thumbnail files from disk.
func RemoveFiles(paths ...string) {
	for _, p := range paths {
		if p != "" {
			_ = os.Remove(p)
		}
	}
}

// ApplyMOTW writes a Windows Mark-of-the-Web Zone.Identifier ADS so OS launches treat cached downloads as internet-originated.
func ApplyMOTW(path string) {
	if goruntime.GOOS != "windows" || path == "" {
		return
	}
	_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}

func dirSizeBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var sum int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			sum += info.Size()
		}
	}
	return sum
}

func evictOldestFiles(dir string, needed int64) (freed int64, removed []string) {
	if needed <= 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, nil
	}
	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	files := make([]fileEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, fileEntry{
				path:    filepath.Join(dir, e.Name()),
				size:    info.Size(),
				modTime: info.ModTime(),
			})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	for _, f := range files {
		if freed >= needed {
			break
		}
		if err := os.Remove(f.path); err == nil {
			freed += f.size
			removed = append(removed, f.path)
		}
	}
	return freed, removed
}
