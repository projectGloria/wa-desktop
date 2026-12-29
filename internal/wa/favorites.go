package wa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

type favoriteMedia interface {
	GetURL() string
	GetDirectPath() string
	GetMimetype() string
	GetFileEncSHA256() []byte
	GetMediaKey() []byte
	GetFileLength() uint64
	GetIsLottie() bool
}

func decodeStickerIndexHash(raw string) []byte {
	hash, _ := hex.DecodeString(raw)
	if len(hash) == 32 {
		return hash
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := encoding.DecodeString(raw)
		if err == nil && len(decoded) == 32 {
			return decoded
		}
	}
	return nil
}

func marshalStickerPayload(hash []byte, s favoriteMedia) ([]byte, error) {
	msg := &waE2E.StickerMessage{
		URL:           proto.String(s.GetURL()),
		DirectPath:    proto.String(s.GetDirectPath()),
		MediaKey:      s.GetMediaKey(),
		FileSHA256:    hash,
		FileEncSHA256: s.GetFileEncSHA256(),
		FileLength:    proto.Uint64(s.GetFileLength()),
		Mimetype:      proto.String(s.GetMimetype()),
	}
	return proto.Marshal(msg)
}

func (m *Manager) saveFavorite(ctx context.Context, hash []byte, s favoriteMedia) error {
	if m.cache == nil || len(hash) != 32 || s.GetIsLottie() {
		return nil
	}
	data, err := marshalStickerPayload(hash, s)
	if err != nil {
		return err
	}
	return m.cache.SetFavoriteSticker(ctx, hex.EncodeToString(hash), data)
}

func (m *Manager) saveRecentSticker(ctx context.Context, hash []byte, s favoriteMedia, lastSentTS int64) error {
	if m.cache == nil || len(hash) != 32 || s.GetIsLottie() {
		return nil
	}
	data, err := marshalStickerPayload(hash, s)
	if err != nil {
		return err
	}
	return m.cache.SetRecentSticker(ctx, hex.EncodeToString(hash), data, lastSentTS)
}

func (m *Manager) applyFavoriteAction(ctx context.Context, e *events.AppState) error {
	if m.cache == nil || len(e.Index) == 0 {
		return nil
	}
	switch e.Index[0] {
	case appstate.IndexFavoriteSticker:
		if len(e.Index) < 2 {
			return nil
		}
		action := e.SyncActionValue.GetStickerAction()
		if action == nil {
			return nil
		}
		hash := decodeStickerIndexHash(e.Index[1])
		if len(hash) != 32 {
			return nil
		}
		if !action.GetIsFavorite() {
			return m.cache.SetFavoriteSticker(ctx, hex.EncodeToString(hash), nil)
		}
		return m.saveFavorite(ctx, hash, action)

	case appstate.IndexRemoveRecentSticker:
		if len(e.Index) < 2 {
			return nil
		}
		hash := decodeStickerIndexHash(e.Index[1])
		if len(hash) != 32 {
			return nil
		}
		return m.cache.SetRecentSticker(ctx, hex.EncodeToString(hash), nil, 0)

	case appstate.IndexAvatarUpdatedAction:
		avatar := e.SyncActionValue.GetAvatarUpdatedAction()
		if avatar == nil {
			return nil
		}
		now := time.Now().Unix()
		for _, s := range avatar.GetRecentAvatarStickers() {
			if s == nil || s.GetIsLottie() {
				continue
			}
			hash := s.GetFileEncSHA256()
			if len(hash) != 32 {
				continue
			}
			_ = m.saveRecentSticker(ctx, hash, s, now)
		}
		return nil
	}
	return nil
}

func (m *Manager) ListFavoriteStickers(ctx context.Context) ([]string, error) {
	return m.syncAndListFavoriteStickers(ctx, false)
}

// SyncFavoriteStickers forces a full app-state snapshot sync so stickers added on mobile appear.
func (m *Manager) SyncFavoriteStickers(ctx context.Context) ([]string, error) {
	return m.syncAndListFavoriteStickers(ctx, true)
}

func (m *Manager) syncAndListFavoriteStickers(ctx context.Context, forceFull bool) ([]string, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	m.favoriteSyncMu.Lock()
	defer m.favoriteSyncMu.Unlock()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli != nil && cli.IsConnected() && (forceFull || m.favoritesSynced != cli) {
		existing, _ := m.cache.FavoriteStickerIDs(ctx)
		// If we have never stored any favorites yet, request a full snapshot of regular_low
		// so previously favorited stickers from before this session are emitted.
		fullLow := forceFull || len(existing) == 0
		for _, col := range []struct {
			name appstate.WAPatchName
			full bool
		}{
			{appstate.WAPatchRegularLow, fullLow},
			{appstate.WAPatchRegular, forceFull},
		} {
			if err := cli.FetchAppState(ctx, col.name, col.full, false); err != nil {
				// If a full sync fails, fall back to incremental before giving up.
				if col.full {
					if incErr := cli.FetchAppState(ctx, col.name, false, false); incErr == nil {
						continue
					}
				}
				ids, listErr := m.cache.FavoriteStickerIDs(ctx)
				if listErr == nil && len(ids) > 0 {
					return ids, nil
				}
				return nil, err
			}
		}
		m.favoritesSynced = cli
	}
	return m.cache.FavoriteStickerIDs(ctx)
}

// ListRecentStickers returns synced recent stickers plus distinct stickers from local chat history.
// Chat-backed entries are returned with a "msg:<chatID>|<messageID>" key.
func (m *Manager) ListRecentStickers(ctx context.Context) ([]string, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	recentIDs, err := m.cache.RecentStickerIDs(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(recentIDs)+40)
	out := make([]string, 0, len(recentIDs)+40)
	for _, id := range recentIDs {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	// Also include distinct stickers from local chat messages so users immediately see stickers
	// they have sent or received on mobile even if HistorySync predates this feature.
	if chatStickers, err := m.cache.RecentChatStickers(ctx, 40); err == nil {
		for _, ref := range chatStickers {
			hashHex := hex.EncodeToString(ref.FileSHA256)
			if hashHex != "" && seen[hashHex] {
				continue
			}
			if hashHex != "" {
				seen[hashHex] = true
			}
			out = append(out, "msg:"+ref.ChatID+"|"+ref.MessageID)
		}
	}
	return out, nil
}

var errStickerUnavailable = errors.New("this sticker is no longer on WhatsApp's servers and your phone did not send it again. Open WhatsApp on your phone, then retry")

// verifiedSticker accepts a sticker whose bytes differ from its favorite ID.
// Some favorites sync with the hash of an earlier encoding, so the plaintext
// hash never matches. whatsmeow compares that hash last, after the encrypted
// file's hash and its MAC have proved the content is what the sender uploaded.
func verifiedSticker(data []byte, err error) ([]byte, error) {
	if errors.Is(err, whatsmeow.ErrInvalidMediaSHA256) && isWebP(data) {
		return data, nil
	}
	return data, err
}

func isWebP(data []byte) bool {
	return len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

func (m *Manager) FavoriteStickerData(ctx context.Context, id string) ([]byte, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	data, err := m.cache.FavoriteSticker(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.loadStoredSticker(ctx, id, data, m.cache.UpdateFavoritePayload)
}

func (m *Manager) RecentStickerData(ctx context.Context, id string) ([]byte, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	if strings.HasPrefix(id, "msg:") {
		chatID, msgID, ok := strings.Cut(strings.TrimPrefix(id, "msg:"), "|")
		if !ok || chatID == "" || msgID == "" {
			return nil, errors.New("invalid sticker reference")
		}
		return m.chatStickerData(ctx, chatID, msgID)
	}
	data, err := m.cache.RecentSticker(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.loadStoredSticker(ctx, id, data, m.cache.UpdateRecentPayload)
}

func (m *Manager) chatStickerData(ctx context.Context, chatID, msgID string) ([]byte, error) {
	if m.cb.EnsureDownloaded != nil {
		path, err := m.cb.EnsureDownloaded(ctx, chatID, msgID)
		if err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	}
	mw, err := m.cache.GetMedia(ctx, chatID, msgID)
	if err != nil || mw == nil {
		return nil, errors.New("sticker not found")
	}
	if mw.Record.Path != "" {
		if data, err := os.ReadFile(mw.Record.Path); err == nil {
			return data, nil
		}
	}
	return nil, errors.New("sticker unavailable")
}

func (m *Manager) loadStoredSticker(ctx context.Context, id string, rawPayload []byte, updatePayload func(context.Context, string, []byte) error) ([]byte, error) {
	var sticker waE2E.StickerMessage
	if err := proto.Unmarshal(rawPayload, &sticker); err != nil {
		return nil, err
	}
	paths, err := m.cache.CachedMediaPaths(ctx, sticker.GetFileSHA256())
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if data, err := os.ReadFile(path); err == nil {
			sum := sha256.Sum256(data)
			if bytes.Equal(sum[:], sticker.GetFileSHA256()) {
				return data, nil
			}
		}
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return nil, errors.New("WhatsApp is offline")
	}
	data, err := verifiedSticker(cli.Download(ctx, &sticker))
	if err == nil || ctx.Err() != nil {
		return data, err
	}
	return m.refreshSticker(ctx, cli, id, &sticker, updatePayload)
}

func (m *Manager) handleStickerRefresh(response *waE2E.PeerDataOperationRequestResponseMessage) {
	m.favoriteRefreshMu.Lock()
	defer m.favoriteRefreshMu.Unlock()

	delivered := false
	for _, result := range response.GetPeerDataOperationResult() {
		sticker := result.GetStickerMessage()
		if sticker == nil {
			continue
		}
		id := hex.EncodeToString(sticker.GetFileSHA256())
		if waiters := m.favoriteWaiters[id]; len(waiters) > 0 {
			delivered = true
			for _, ch := range waiters {
				select {
				case ch <- sticker:
				default:
				}
			}
			delete(m.favoriteWaiters, id)
		}
		// Also deliver to the stanza waiter in case the phone re-encoded the sticker with a different SHA256.
		if stanza := response.GetStanzaID(); stanza != "" {
			if targetID, ok := m.favoriteStanzaMap[stanza]; ok {
				delete(m.favoriteStanzaMap, stanza)
				if waiters := m.favoriteWaiters[targetID]; len(waiters) > 0 {
					delivered = true
					for _, ch := range waiters {
						select {
						case ch <- sticker:
						default:
						}
					}
					delete(m.favoriteWaiters, targetID)
				}
			}
		}
	}
	// If this specific peer request returned no sticker, wake only its own waiter — never unrelated ones.
	if !delivered {
		if stanza := response.GetStanzaID(); stanza != "" {
			if targetID, ok := m.favoriteStanzaMap[stanza]; ok {
				delete(m.favoriteStanzaMap, stanza)
				for _, ch := range m.favoriteWaiters[targetID] {
					select {
					case ch <- nil:
					default:
					}
				}
				delete(m.favoriteWaiters, targetID)
			}
		}
	}
}

func (m *Manager) refreshSticker(ctx context.Context, cli *whatsmeow.Client, id string, old *waE2E.StickerMessage, updatePayload func(context.Context, string, []byte) error) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ch := make(chan *waE2E.StickerMessage, 1)
	m.favoriteRefreshMu.Lock()
	if m.favoriteWaiters == nil {
		m.favoriteWaiters = make(map[string][]chan *waE2E.StickerMessage)
	}
	if m.favoriteStanzaMap == nil {
		m.favoriteStanzaMap = make(map[string]string)
	}
	alreadyInFlight := len(m.favoriteWaiters[id]) > 0
	m.favoriteWaiters[id] = append(m.favoriteWaiters[id], ch)
	m.favoriteRefreshMu.Unlock()
	var stanzaID string
	defer func() {
		m.favoriteRefreshMu.Lock()
		waiters := m.favoriteWaiters[id]
		for i, w := range waiters {
			if w == ch {
				m.favoriteWaiters[id] = append(waiters[:i], waiters[i+1:]...)
				break
			}
		}
		if len(m.favoriteWaiters[id]) == 0 {
			delete(m.favoriteWaiters, id)
		}
		if stanzaID != "" {
			delete(m.favoriteStanzaMap, stanzaID)
		}
		m.favoriteRefreshMu.Unlock()
	}()
	if !alreadyInFlight {
		resp, err := cli.SendPeerMessage(ctx, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE.Enum(),
			PeerDataOperationRequestMessage: &waE2E.PeerDataOperationRequestMessage{
				PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_UPLOAD_STICKER.Enum(),
				RequestStickerReupload: []*waE2E.PeerDataOperationRequestMessage_RequestStickerReupload{
					{FileSHA256: proto.String(base64.StdEncoding.EncodeToString(old.GetFileSHA256()))},
				},
			},
		}})
		if err != nil {
			return nil, err
		}
		if resp.ID != "" {
			stanzaID = string(resp.ID)
			m.favoriteRefreshMu.Lock()
			m.favoriteStanzaMap[stanzaID] = id
			m.favoriteRefreshMu.Unlock()
		}
	}
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errStickerUnavailable
		}
		return nil, ctx.Err()
	case sticker := <-ch:
		if sticker == nil {
			return nil, errStickerUnavailable
		}
		data, err := verifiedSticker(cli.Download(ctx, sticker))
		if err != nil {
			return nil, err
		}
		payload, err := proto.Marshal(sticker)
		if err != nil {
			return nil, err
		}
		if updatePayload != nil {
			if err := updatePayload(ctx, id, payload); err != nil {
				return data, err
			}
		}
		return data, nil
	}
}

func (m *Manager) SendFavoriteSticker(ctx context.Context, chat, id, reply string) error {
	data, err := m.FavoriteStickerData(ctx, id)
	if err != nil {
		return err
	}
	return m.SendStickerData(ctx, chat, data, reply)
}

func (m *Manager) SendRecentSticker(ctx context.Context, chat, id, reply string) error {
	data, err := m.RecentStickerData(ctx, id)
	if err != nil {
		return err
	}
	return m.SendStickerData(ctx, chat, data, reply)
}

// SendStickerData sends WebP image data as a sticker.
func (m *Manager) SendStickerData(ctx context.Context, chat string, data []byte, reply string) error {
	f, err := os.CreateTemp("", "sticker-*.webp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = m.SendSticker(ctx, chat, f.Name(), reply)
	return err
}
