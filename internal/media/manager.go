package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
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

	store   *store.Store
	backend Backend
	onEvent func(MediaEvent)
	httpCli *http.Client

	mu        sync.Mutex
	inFlight  map[string]*inFlightCall
	avatarNeg map[string]time.Time
	avatarSem chan struct{}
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
	return &Manager{
		baseDir:         baseDir,
		filesDir:        filesDir,
		thumbsDir:       thumbsDir,
		avatarDir:       avatarDir,
		customAvatarDir: customAvatarDir,
		maxBytes:        maxBytes,
		store:           st,
		onEvent:         onEvent,
		httpCli:         &http.Client{Timeout: 15 * time.Second},
		inFlight:        make(map[string]*inFlightCall),
		avatarNeg:       make(map[string]time.Time),
		avatarSem:       make(chan struct{}, maxAvatarConcurrency),
	}, nil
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
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, jpegBytes, 0o600); err != nil {
		return "", fmt.Errorf("write thumbnail temp: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("rename thumbnail: %w", err)
	}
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

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, fmt.Errorf("create cached file: %w", err)
	}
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
	m.inFlight[key] = call
	m.mu.Unlock()

	path, dlErr := m.downloadOnce(ctx, item)

	m.mu.Lock()
	call.path = path
	call.err = dlErr
	close(call.done)
	delete(m.inFlight, key)
	m.mu.Unlock()

	if dlErr == nil {
		go m.evictIfNeeded()
	}
	return path, dlErr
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
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return "", m.failDownload(ctx, rec, fmt.Errorf("create temp media file: %w", err))
	}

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

	var size int64
	if statErr == nil && info != nil {
		size = info.Size()
	}
	if err := m.store.UpdateMediaState(ctx, rec.ChatID, rec.MessageID, dst, size, "ready"); err != nil {
		log.Printf("media: update ready state failed: %v", err)
	}
	m.emit(MediaEvent{ChatID: rec.ChatID, MessageID: rec.MessageID, Status: "ready"})
	return dst, nil
}

func (m *Manager) failDownload(ctx context.Context, rec store.MediaRecord, err error) error {
	log.Printf("media: download failed (chat=%s id=%s): %v", rec.ChatID, rec.MessageID, err)
	_ = m.store.UpdateMediaState(ctx, rec.ChatID, rec.MessageID, "", 0, "error")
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
	m.inFlight[key] = call
	m.mu.Unlock()

	path, err := m.fetchAvatarOnce(ctx, jid, dst)

	m.mu.Lock()
	call.path = path
	call.err = err
	close(call.done)
	delete(m.inFlight, key)
	m.mu.Unlock()

	return path, err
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
	m.inFlight[key] = call
	m.mu.Unlock()

	path, err := m.fetchAvatarURLToFile(ctx, fb.GetFullProfilePictureURL, jid, dst, false)

	m.mu.Lock()
	call.path = path
	call.err = err
	close(call.done)
	delete(m.inFlight, key)
	m.mu.Unlock()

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
	if err != nil || url == "" {
		if cacheNeg {
			m.mu.Lock()
			m.avatarNeg[jid] = time.Now().Add(avatarNegTTL)
			m.mu.Unlock()
		}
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
	if resp.StatusCode != http.StatusOK {
		if cacheNeg {
			m.mu.Lock()
			m.avatarNeg[jid] = time.Now().Add(avatarNegTTL)
			m.mu.Unlock()
		}
		return "", nil
	}

	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(f, io.LimitReader(resp.Body, 4<<20))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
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

	if m.store != nil {
		if prev, err := m.store.GetLocalOverride(ctx, jid); err == nil && prev != nil && prev.AvatarPath != "" {
			_ = os.Remove(prev.AvatarPath)
		}
	}

	dst := filepath.Join(m.customAvatarDir, mediaHash("custom-avatar", jid)+ext)
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open custom avatar: %w", err)
	}
	defer func() { _ = src.Close() }()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create custom avatar: %w", err)
	}
	_, copyErr := io.Copy(out, io.LimitReader(src, 10<<20))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", fmt.Errorf("copy custom avatar: %w", copyErr)
		}
		return "", fmt.Errorf("close custom avatar: %w", closeErr)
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
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err == nil {
			_ = os.Rename(tmp, dst)
		}
	}
	m.mu.Lock()
	delete(m.avatarNeg, jid)
	m.mu.Unlock()
}

// SetMaxBytes updates the disk cache size cap and triggers LRU eviction if needed.
func (m *Manager) SetMaxBytes(maxBytes int64) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	m.mu.Lock()
	m.maxBytes = maxBytes
	m.mu.Unlock()
	go m.evictIfNeeded()
}

func (m *Manager) currentMaxBytes() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maxBytes
}

// evictIfNeeded removes least-recently-used media files when total cache size exceeds maxBytes.
func (m *Manager) evictIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	records, err := m.store.ListReadyMediaLRU(ctx)
	if err != nil {
		log.Printf("media: list lru failed: %v", err)
		return
	}

	maxBytes := m.currentMaxBytes()
	var total int64
	for _, r := range records {
		total += r.Size
	}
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

// Clear removes all cached media files, thumbnails, and avatars from disk.
func (m *Manager) Clear() error {
	for _, dir := range []string{m.filesDir, m.thumbsDir, m.avatarDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	m.mu.Lock()
	m.avatarNeg = make(map[string]time.Time)
	m.mu.Unlock()
	return nil
}

// ClearCache removes all cached media files from disk and resets SQLite media rows to pending.
func (m *Manager) ClearCache(ctx context.Context) error {
	if err := m.Clear(); err != nil {
		return err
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

func extFromMime(mimeType string) string {
	base := strings.TrimSpace(strings.Split(mimeType, ";")[0])
	switch strings.ToLower(base) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4":
		return ".m4a"
	case "application/pdf":
		return ".pdf"
	}
	if exts, err := mime.ExtensionsByType(base); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}
