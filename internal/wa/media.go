package wa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

// DownloadMediaToFile decrypts and writes a WhatsApp attachment directly to dst using whatsmeow.
func (m *Manager) DownloadMediaToFile(ctx context.Context, msgType string, rec store.MediaRecord, dst *os.File) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}

	dl, err := buildDownloadable(msgType, rec)
	if err != nil {
		return err
	}
	return cli.DownloadToFile(ctx, dl, dst)
}

func buildDownloadable(msgType string, rec store.MediaRecord) (whatsmeow.DownloadableMessage, error) {
	fileLen := uint64(0)
	if rec.Size > 0 {
		fileLen = uint64(rec.Size)
	}
	switch msgType {
	case "image":
		return &waE2E.ImageMessage{
			URL:           proto.String(rec.MediaURL),
			DirectPath:    proto.String(rec.DirectPath),
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    proto.Uint64(fileLen),
			Mimetype:      proto.String(rec.Mime),
		}, nil
	case "video":
		return &waE2E.VideoMessage{
			URL:           proto.String(rec.MediaURL),
			DirectPath:    proto.String(rec.DirectPath),
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    proto.Uint64(fileLen),
			Mimetype:      proto.String(rec.Mime),
		}, nil
	case "audio":
		return &waE2E.AudioMessage{
			URL:           proto.String(rec.MediaURL),
			DirectPath:    proto.String(rec.DirectPath),
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    proto.Uint64(fileLen),
			Mimetype:      proto.String(rec.Mime),
			PTT:           proto.Bool(rec.IsPTT),
		}, nil
	case "document":
		return &waE2E.DocumentMessage{
			URL:           proto.String(rec.MediaURL),
			DirectPath:    proto.String(rec.DirectPath),
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    proto.Uint64(fileLen),
			Mimetype:      proto.String(rec.Mime),
			FileName:      proto.String(rec.FileName),
		}, nil
	case "sticker":
		return &waE2E.StickerMessage{
			URL:           proto.String(rec.MediaURL),
			DirectPath:    proto.String(rec.DirectPath),
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    proto.Uint64(fileLen),
			Mimetype:      proto.String(rec.Mime),
			IsAnimated:    proto.Bool(rec.IsAnimated),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported media type %q", msgType)
	}
}

// GetProfilePictureURL fetches the preview profile picture URL for a contact or group JID.
func (m *Manager) GetProfilePictureURL(ctx context.Context, jid string) (string, error) {
	return m.getProfilePictureURL(ctx, jid, true)
}

// GetFullProfilePictureURL fetches the full-resolution profile picture URL for a contact or group JID.
func (m *Manager) GetFullProfilePictureURL(ctx context.Context, jid string) (string, error) {
	return m.getProfilePictureURL(ctx, jid, false)
}

func (m *Manager) getProfilePictureURL(ctx context.Context, jid string, preview bool) (string, error) {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return "", errors.New("not connected to WhatsApp")
	}

	parsed, err := types.ParseJID(jid)
	if err != nil {
		return "", fmt.Errorf("invalid jid: %w", err)
	}
	info, err := cli.GetProfilePictureInfo(ctx, parsed, &whatsmeow.GetProfilePictureParams{
		Preview: preview,
	})
	if err != nil {
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
			return "", nil
		}
		return "", err
	}
	if info == nil {
		return "", nil
	}
	return info.URL, nil
}

// SendMediaFile uploads a local file (image, video, audio, or document) to WhatsApp,
// caches it locally, and sends the message.
func (m *Manager) SendMediaFile(
	ctx context.Context,
	chatID, filePath, origName, caption, replyToID string,
) (store.Message, error) {
	return m.sendFile(ctx, chatID, filePath, origName, caption, replyToID, "")
}

func (m *Manager) SendSticker(ctx context.Context, chatID, path, replyToID string) (store.Message, error) {
	return m.sendFile(ctx, chatID, path, filepath.Base(path), "", replyToID, "sticker")
}

func (m *Manager) SendVoice(ctx context.Context, chatID, path, replyToID string) (store.Message, error) {
	return m.sendFile(ctx, chatID, path, "voice.ogg", "", replyToID, "voice")
}

func (m *Manager) sendFile(ctx context.Context, chatID, filePath, origName, caption, replyToID, kind string) (store.Message, error) {
	return m.sendFileWithContext(ctx, chatID, filePath, origName, caption, replyToID, kind, nil)
}

func (m *Manager) sendFileWithContext(ctx context.Context, chatID, filePath, origName, caption, replyToID, kind string, extraCtx *waE2E.ContextInfo) (store.Message, error) {
	return m.sendMedia(ctx, chatID, filePath, origName, caption, replyToID, kind, extraCtx, nil)
}

// SendPreparedMedia sends the previously uploaded bytes after the user confirms.
func (m *Manager) SendPreparedMedia(ctx context.Context, chatID, path, name, caption, reply string, prepared PreparedMedia) (store.Message, error) {
	return m.sendMedia(ctx, chatID, path, name, caption, reply, "", nil, &prepared)
}

func (m *Manager) sendMedia(ctx context.Context, chatID, filePath, origName, caption, replyToID, kind string, extraCtx *waE2E.ContextInfo, prepared *PreparedMedia) (store.Message, error) {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return store.Message{}, errors.New("not connected to WhatsApp")
	}

	ctx, done, err := m.beginWork(ctx, cli)
	if err != nil {
		return store.Message{}, err
	}
	defer done()
	if prepared != nil && prepared.owner != canonicalJID(*cli.Store.ID) {
		return store.Message{}, errors.New("attachment account changed")
	}
	toJID, err := types.ParseJID(chatID)
	if err != nil {
		return store.Message{}, fmt.Errorf("invalid chat jid: %w", err)
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return store.Message{}, fmt.Errorf("stat file: %w", err)
	}
	const maxMediaSendBytes = 64 << 20
	if info.Size() <= 0 {
		return store.Message{}, errors.New("cannot send empty file")
	}
	if info.Size() > maxMediaSendBytes {
		return store.Message{}, fmt.Errorf("file exceeds %d MB limit", maxMediaSendBytes>>20)
	}
	var data []byte
	if prepared != nil && kind != "voice" {
		f, fErr := os.Open(filePath)
		if fErr != nil {
			return store.Message{}, fmt.Errorf("open file: %w", fErr)
		}
		var buf [512]byte
		n, rErr := f.Read(buf[:])
		_ = f.Close()
		if rErr != nil && rErr.Error() != "EOF" {
			return store.Message{}, fmt.Errorf("read file header: %w", rErr)
		}
		data = buf[:n]
	} else {
		data, err = os.ReadFile(filePath)
		if err != nil {
			return store.Message{}, fmt.Errorf("read file: %w", err)
		}
	}

	if origName == "" {
		origName = filepath.Base(filePath)
	}
	mimeType := detectMimeType(origName, data)
	msgType, waMediaType := classifyMedia(mimeType)
	if kind == "sticker" {
		if http.DetectContentType(data) != "image/webp" {
			return store.Message{}, errors.New("select a WebP sticker file")
		}
		msgType, mimeType, waMediaType = "sticker", "image/webp", whatsmeow.MediaImage
	}
	var duration uint32
	if kind == "voice" {
		d, ok := oggOpusDurationSec(data)
		if !ok {
			return store.Message{}, errors.New("invalid Ogg Opus recording")
		}
		duration = d
		msgType, mimeType, waMediaType = "audio", "audio/ogg; codecs=opus", whatsmeow.MediaAudio
	}
	caption = strings.TrimSpace(caption)

	var msgID string
	if prepared != nil {
		msgID = prepared.MessageID
	} else {
		msgID = string(cli.GenerateMessageID())
	}
	canonChat := canonicalJID(toJID)
	now := m.nextOutgoingTS(ctx, canonChat)
	selfJID := canonicalJID(*cli.Store.ID)

	body := caption
	if msgType == "document" && body == "" {
		body = origName
	}

	localMsg := store.Message{
		ID:        msgID,
		ChatID:    canonChat,
		SenderJID: selfJID,
		FromMe:    true,
		Timestamp: now,
		Type:      msgType,
		Body:      body,
		Status:    "pending",
	}

	ctxInfo, err := m.prepareReply(ctx, &localMsg, replyToID, selfJID)
	if err != nil {
		return store.Message{}, err
	}
	if ctxInfo == nil && extraCtx != nil {
		ctxInfo = extraCtx
	} else if ctxInfo != nil && extraCtx != nil && extraCtx.GetIsForwarded() {
		ctxInfo.IsForwarded = extraCtx.IsForwarded
		ctxInfo.ForwardingScore = extraCtx.ForwardingScore
	}
	var upResp whatsmeow.UploadResponse
	if prepared != nil {
		upResp = prepared.Upload
	} else {
		upResp, err = cli.Upload(ctx, data, waMediaType)
		if err != nil {
			return store.Message{}, fmt.Errorf("upload media: %w", err)
		}
	}

	ctxInfo, err = m.applyTimer(ctx, &localMsg, ctxInfo)
	if err != nil {
		return store.Message{}, err
	}
	ctxInfo = m.applyMentions(ctx, cli, toJID, caption, ctxInfo)
	waMsg, preview := buildOutgoingMediaMessage(msgType, mimeType, origName, caption, upResp, ctxInfo)

	var videoMeta VideoMeta
	if msgType == "video" {
		if prepared != nil {
			videoMeta = prepared.Video
		}
		if videoMeta.Width == 0 || videoMeta.Height == 0 || videoMeta.Duration == 0 {
			probed := probeVideoMetadata(ctx, filePath)
			if videoMeta.Width == 0 {
				videoMeta.Width = probed.Width
			}
			if videoMeta.Height == 0 {
				videoMeta.Height = probed.Height
			}
			if videoMeta.Duration == 0 {
				videoMeta.Duration = probed.Duration
			}
		}
		if videoMeta.Width > 0 {
			waMsg.VideoMessage.Width = proto.Uint32(videoMeta.Width)
		}
		if videoMeta.Height > 0 {
			waMsg.VideoMessage.Height = proto.Uint32(videoMeta.Height)
		}
		if videoMeta.Duration > 0 {
			waMsg.VideoMessage.Seconds = proto.Uint32(videoMeta.Duration)
			duration = videoMeta.Duration
		}
		if videoMeta.GifPlayback {
			waMsg.VideoMessage.GifPlayback = proto.Bool(true)
			preview = mediaPreview("[GIF]", caption)
		}
		if len(videoMeta.Thumbnail) > 0 {
			waMsg.VideoMessage.JPEGThumbnail = videoMeta.Thumbnail
		}
	}

	if kind == "voice" {
		waMsg.AudioMessage.PTT = proto.Bool(true)
		waMsg.AudioMessage.Seconds = proto.Uint32(duration)
		preview = "[Voice message]"
	}
	animated := (kind == "sticker" && len(data) >= 21 && string(data[12:16]) == "VP8X" && data[20]&2 != 0) || videoMeta.GifPlayback
	if kind == "sticker" {
		waMsg.StickerMessage.IsAnimated = proto.Bool(animated)
	}
	cachedPath := ""
	fileSize := info.Size()
	if m.cb.StoreLocalFile != nil {
		if p, n, cErr := m.cb.StoreLocalFile(canonChat, msgID, filePath, mimeType); cErr != nil {
			log.Printf("wa: store local outgoing file failed (chat=%s id=%s): %v", canonChat, msgID, cErr)
		} else {
			cachedPath = p
			if n > 0 {
				fileSize = n
			}
		}
	}

	thumbPath := ""
	if len(videoMeta.Thumbnail) > 0 && m.cb.SaveThumbnail != nil {
		if tp, tErr := m.cb.SaveThumbnail(canonChat, msgID, videoMeta.Thumbnail); tErr == nil {
			thumbPath = tp
		}
	}

	mediaStatus := "pending"
	if cachedPath != "" {
		mediaStatus = "ready"
	}
	mediaRec := &store.MediaRecord{
		MessageID:     msgID,
		ChatID:        canonChat,
		Path:          cachedPath,
		ThumbPath:     thumbPath,
		Mime:          mimeType,
		Size:          fileSize,
		Status:        mediaStatus,
		DirectPath:    upResp.DirectPath,
		MediaURL:      upResp.URL,
		MediaKey:      upResp.MediaKey,
		FileEncSHA256: upResp.FileEncSHA256,
		FileSHA256:    upResp.FileSHA256,
		FileName:      origName,
		LastAccessed:  now,
		IsAnimated:    animated,
		IsPTT:         kind == "voice",
		Duration:      int(duration),
		Width:         int(videoMeta.Width),
		Height:        int(videoMeta.Height),
	}
	localMsg.Media = &store.MessageMedia{
		IsAnimated: animated,
		IsPTT:      kind == "voice",
		Duration:   int(duration),
		Width:      int(videoMeta.Width),
		Height:     int(videoMeta.Height),
		HasThumb:   thumbPath != "",
		Mime:       mimeType,
		Size:       fileSize,
		Status:     mediaStatus,
		FileName:   origName,
	}

	if m.cache != nil {
		isGroup := toJID.Server == types.GroupServer
		if err := m.cache.UpsertMessage(ctx, localMsg, mediaRec, isGroup, preview); err != nil {
			log.Printf("wa: persist optimistic media message failed: %v", err)
		}
	}
	if m.cb.OnMediaSaved != nil {
		m.cb.OnMediaSaved()
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: canonChat, MessageID: msgID})
	}

	resp, err := cli.SendMessage(ctx, toJID, waMsg, whatsmeow.SendRequestExtra{ID: types.MessageID(msgID)})
	if err != nil {
		log.Printf("wa: send media message failed (chat=%s): %v", canonChat, err)
		localMsg.Status = "failed"
		if m.cache != nil {
			updCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if uErr := m.cache.UpdateMessageStatus(updCtx, canonChat, msgID, "failed", 0); uErr != nil {
				log.Printf("wa: update failed media status failed: %v", uErr)
			}
			cancel()
		}
		if m.cb.OnReceipt != nil {
			m.cb.OnReceipt(ReceiptEvent{ChatID: canonChat, MessageIDs: []string{msgID}, Status: "failed"})
		}
		return localMsg, fmt.Errorf("send media message: %w", err)
	}

	serverTS := resp.Timestamp.Unix()
	if serverTS > 0 {
		localMsg.Timestamp = serverTS
	}
	localMsg.Status = "sent"
	if m.cache != nil {
		updCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if uErr := m.cache.UpdateMessageStatus(updCtx, canonChat, msgID, "sent", serverTS); uErr != nil {
			log.Printf("wa: update sent media status failed: %v", uErr)
		}
		cancel()
	}
	if m.cb.OnReceipt != nil {
		m.cb.OnReceipt(ReceiptEvent{ChatID: canonChat, MessageIDs: []string{msgID}, Status: "sent"})
	}
	return localMsg, nil
}

var commonExtMimes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".gif":  "image/gif",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".ogg":  "audio/ogg",
	".mp3":  "audio/mpeg",
	".pdf":  "application/pdf",
}

func detectMimeType(fileName string, data []byte) string {
	if ext := strings.ToLower(filepath.Ext(fileName)); ext != "" {
		if m, ok := commonExtMimes[ext]; ok {
			return m
		}
		if byExt := mime.TypeByExtension(ext); byExt != "" {
			norm := strings.ToLower(strings.TrimSpace(strings.Split(byExt, ";")[0]))
			switch norm {
			case "image/pjpeg":
				return "image/jpeg"
			case "image/x-png":
				return "image/png"
			case "", "application/octet-stream":
				// Fall through to content sniffing
			default:
				return norm
			}
		}
	}
	detected := http.DetectContentType(data)
	return strings.TrimSpace(strings.Split(detected, ";")[0])
}

func classifyMedia(mimeType string) (msgType string, waType whatsmeow.MediaType) {
	lower := strings.ToLower(mimeType)
	switch {
	case lower == "image/jpeg" || lower == "image/png" || lower == "image/webp":
		return "image", whatsmeow.MediaImage
	case strings.HasPrefix(lower, "video/"):
		return "video", whatsmeow.MediaVideo
	case strings.HasPrefix(lower, "audio/"):
		return "audio", whatsmeow.MediaAudio
	default:
		return "document", whatsmeow.MediaDocument
	}
}

// oggOpusDurationSec walks Ogg page headers sequentially to extract the last valid granule position.
func oggOpusDurationSec(data []byte) (uint32, bool) {
	if !bytes.HasPrefix(data, []byte("OggS")) || !bytes.Contains(data[:min(len(data), 100)], []byte("OpusHead")) {
		return 0, false
	}
	const invalidGranule = ^uint64(0)
	var lastGranule uint64
	var hasValidPage bool
	off := 0
	for off+27 <= len(data) {
		if string(data[off:off+4]) != "OggS" {
			break
		}
		granule := binary.LittleEndian.Uint64(data[off+6 : off+14])
		nSegs := int(data[off+26])
		hdrLen := 27 + nSegs
		if off+hdrLen > len(data) {
			break
		}
		bodyLen := 0
		for i := 0; i < nSegs; i++ {
			bodyLen += int(data[off+27+i])
		}
		if off+hdrLen+bodyLen > len(data) {
			break
		}
		hasValidPage = true
		if granule != invalidGranule {
			lastGranule = granule
		}
		off += hdrLen + bodyLen
	}
	if !hasValidPage {
		return 0, false
	}
	sec := lastGranule / 48000
	if sec > uint64(^uint32(0)) {
		sec = uint64(^uint32(0))
	}
	return max(1, uint32(sec)), true
}

func buildOutgoingMediaMessage(
	msgType, mimeType, fileName, caption string,
	up whatsmeow.UploadResponse,
	ctxInfo *waE2E.ContextInfo,
) (*waE2E.Message, string) {
	switch msgType {
	case "sticker":
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
			Mimetype: proto.String(mimeType), URL: proto.String(up.URL), DirectPath: proto.String(up.DirectPath),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256,
			FileLength: proto.Uint64(up.FileLength), ContextInfo: ctxInfo,
		}}, "[Sticker]"
	case "image":
		return &waE2E.Message{
			ImageMessage: &waE2E.ImageMessage{
				Caption:       proto.String(caption),
				Mimetype:      proto.String(mimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}, mediaPreview("[Photo]", caption)
	case "video":
		return &waE2E.Message{
			VideoMessage: &waE2E.VideoMessage{
				Caption:       proto.String(caption),
				Mimetype:      proto.String(mimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}, mediaPreview("[Video]", caption)
	case "audio":
		return &waE2E.Message{
			AudioMessage: &waE2E.AudioMessage{
				Mimetype:      proto.String(mimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}, "[Audio]"
	default:
		return &waE2E.Message{
			DocumentMessage: &waE2E.DocumentMessage{
				Title:         proto.String(fileName),
				FileName:      proto.String(fileName),
				Caption:       proto.String(caption),
				Mimetype:      proto.String(mimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(up.FileLength),
				ContextInfo:   ctxInfo,
			},
		}, mediaPreview("[Document]", fileName)
	}
}
