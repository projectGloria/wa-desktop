package wa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"os"
	"time"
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

func (m *Manager) saveFavorite(ctx context.Context, hash []byte, s favoriteMedia) error {
	if m.cache == nil || len(hash) != 32 || s.GetIsLottie() {
		return nil
	}
	msg := &waE2E.StickerMessage{URL: proto.String(s.GetURL()), DirectPath: proto.String(s.GetDirectPath()), MediaKey: s.GetMediaKey(), FileSHA256: hash, FileEncSHA256: s.GetFileEncSHA256(), FileLength: proto.Uint64(s.GetFileLength()), Mimetype: proto.String(s.GetMimetype())}
	data, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	return m.cache.SetFavoriteSticker(ctx, hex.EncodeToString(hash), data)
}
func (m *Manager) applyFavoriteAction(ctx context.Context, e *events.AppState) error {
	if len(e.Index) < 2 || e.Index[0] != appstate.IndexFavoriteSticker {
		return nil
	}
	action := e.SyncActionValue.GetStickerAction()
	if action == nil {
		return nil
	}
	hash, _ := hex.DecodeString(e.Index[1])
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := encoding.DecodeString(e.Index[1])
		if err == nil && len(decoded) == 32 {
			hash = decoded
			break
		}
	}
	if len(hash) != 32 {
		return nil
	}
	if m.cache == nil {
		return nil
	}
	if !action.GetIsFavorite() {
		return m.cache.SetFavoriteSticker(ctx, hex.EncodeToString(hash), nil)
	}
	return m.saveFavorite(ctx, hash, action)
}
func (m *Manager) ListFavoriteStickers(ctx context.Context) ([]string, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	m.favoriteSyncMu.Lock()
	defer m.favoriteSyncMu.Unlock()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli != nil && cli.IsConnected() && m.favoritesSynced != cli {
		for _, collection := range []appstate.WAPatchName{appstate.WAPatchRegular, appstate.WAPatchRegularLow} {
			if err := cli.FetchAppState(ctx, collection, false, false); err != nil {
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
func (m *Manager) FavoriteStickerData(ctx context.Context, id string) ([]byte, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	data, err := m.cache.FavoriteSticker(ctx, id)
	if err != nil {
		return nil, err
	}
	var sticker waE2E.StickerMessage
	if err = proto.Unmarshal(data, &sticker); err != nil {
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
	data, err = cli.Download(ctx, &sticker)
	if err == nil || ctx.Err() != nil {
		return data, err
	}
	return m.refreshFavorite(ctx, cli, &sticker)
}

func (m *Manager) handleStickerRefresh(response *waE2E.PeerDataOperationRequestResponseMessage) {
	m.favoriteRefreshMu.Lock()
	defer m.favoriteRefreshMu.Unlock()
	for _, result := range response.GetPeerDataOperationResult() {
		sticker := result.GetStickerMessage()
		if sticker == nil {
			continue
		}
		id := hex.EncodeToString(sticker.GetFileSHA256())
		for _, ch := range m.favoriteWaiters[id] {
			select {
			case ch <- sticker:
			default:
			}
		}
		delete(m.favoriteWaiters, id)
	}
	if len(response.GetPeerDataOperationResult()) > 0 && len(m.favoriteWaiters) > 0 {
		for id, waiters := range m.favoriteWaiters {
			for _, ch := range waiters {
				select {
				case ch <- nil:
				default:
				}
			}
			delete(m.favoriteWaiters, id)
		}
	}
}

func (m *Manager) refreshFavorite(ctx context.Context, cli *whatsmeow.Client, old *waE2E.StickerMessage) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	id := hex.EncodeToString(old.GetFileSHA256())
	ch := make(chan *waE2E.StickerMessage, 1)
	m.favoriteRefreshMu.Lock()
	if m.favoriteWaiters == nil {
		m.favoriteWaiters = make(map[string][]chan *waE2E.StickerMessage)
	}
	alreadyInFlight := len(m.favoriteWaiters[id]) > 0
	m.favoriteWaiters[id] = append(m.favoriteWaiters[id], ch)
	m.favoriteRefreshMu.Unlock()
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
		m.favoriteRefreshMu.Unlock()
	}()
	if !alreadyInFlight {
		_, err := cli.SendPeerMessage(ctx, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE.Enum(),
			PeerDataOperationRequestMessage: &waE2E.PeerDataOperationRequestMessage{
				PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_UPLOAD_STICKER.Enum(),
				RequestStickerReupload:       []*waE2E.PeerDataOperationRequestMessage_RequestStickerReupload{{FileSHA256: proto.String(base64.StdEncoding.EncodeToString(old.GetFileSHA256()))}},
			},
		}})
		if err != nil {
			return nil, err
		}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case sticker := <-ch:
		if sticker == nil {
			return nil, errors.New("sticker reupload unavailable")
		}
		data, err := cli.Download(ctx, sticker)
		if err != nil {
			return nil, err
		}
		payload, err := proto.Marshal(sticker)
		if err != nil {
			return nil, err
		}
		if m.cache == nil {
			return nil, errors.New("cache unavailable")
		}
		return data, m.cache.UpdateFavoritePayload(ctx, id, payload)
	}
}
func (m *Manager) SendFavoriteSticker(ctx context.Context, chat, id, reply string) error {
	data, err := m.FavoriteStickerData(ctx, id)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "favorite-*.webp")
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
