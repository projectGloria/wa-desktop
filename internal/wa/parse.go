package wa

import (
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-desktop/internal/store"
)

func shouldIgnoreChat(jid types.JID) bool {
	if jid.IsEmpty() {
		return true
	}
	// Out of scope: Status/Stories broadcasts and Channels/Newsletters.
	return jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer
}

func canonicalJID(jid types.JID) string {
	if jid.IsEmpty() {
		return ""
	}
	return jid.ToNonAD().String()
}

func parseMessageEvent(evt *events.Message) (store.Message, *store.MediaRecord, []byte, string, bool) {
	if evt == nil || evt.Message == nil || shouldIgnoreChat(evt.Info.Chat) {
		return store.Message{}, nil, nil, "", false
	}

	chatID := canonicalJID(evt.Info.Chat)
	senderID := canonicalJID(evt.Info.Sender)
	ts := evt.Info.Timestamp.Unix()
	if ts <= 0 {
		return store.Message{}, nil, nil, "", false
	}

	msg := store.Message{
		ID:        evt.Info.ID,
		ChatID:    chatID,
		SenderJID: senderID,
		FromMe:    evt.Info.IsFromMe,
		Timestamp: ts,
		Edited:    evt.IsEdit,
	}
	if msg.FromMe {
		msg.Status = "sent"
	}

	waMsg := evt.Message
	var (
		media   *store.MediaRecord
		thumb   []byte
		ctxInfo *waE2E.ContextInfo
		preview string
	)

	switch {
	case waMsg.GetConversation() != "":
		msg.Type = "text"
		msg.Body = waMsg.GetConversation()
		preview = truncatePreview(msg.Body)

	case waMsg.GetExtendedTextMessage() != nil:
		ext := waMsg.GetExtendedTextMessage()
		msg.Type = "text"
		msg.Body = ext.GetText()
		ctxInfo = ext.GetContextInfo()
		preview = truncatePreview(msg.Body)

	case waMsg.GetImageMessage() != nil:
		img := waMsg.GetImageMessage()
		msg.Type = "image"
		msg.Body = img.GetCaption()
		ctxInfo = img.GetContextInfo()
		thumb = img.GetJPEGThumbnail()
		media = &store.MediaRecord{
			MessageID:     msg.ID,
			ChatID:        msg.ChatID,
			Mime:          img.GetMimetype(),
			Size:          int64(img.GetFileLength()),
			Status:        "pending",
			DirectPath:    img.GetDirectPath(),
			MediaURL:      img.GetURL(),
			MediaKey:      img.GetMediaKey(),
			FileEncSHA256: img.GetFileEncSHA256(),
			FileSHA256:    img.GetFileSHA256(),
			Width:         int(img.GetWidth()),
			Height:        int(img.GetHeight()),
		}
		preview = mediaPreview("[Photo]", msg.Body)

	case waMsg.GetVideoMessage() != nil:
		vid := waMsg.GetVideoMessage()
		msg.Type = "video"
		msg.Body = vid.GetCaption()
		ctxInfo = vid.GetContextInfo()
		thumb = vid.GetJPEGThumbnail()
		media = &store.MediaRecord{
			MessageID:     msg.ID,
			ChatID:        msg.ChatID,
			Mime:          vid.GetMimetype(),
			Size:          int64(vid.GetFileLength()),
			Status:        "pending",
			DirectPath:    vid.GetDirectPath(),
			MediaURL:      vid.GetURL(),
			MediaKey:      vid.GetMediaKey(),
			FileEncSHA256: vid.GetFileEncSHA256(),
			FileSHA256:    vid.GetFileSHA256(),
			IsAnimated:    vid.GetGifPlayback(),
			Duration:      int(vid.GetSeconds()),
			Width:         int(vid.GetWidth()),
			Height:        int(vid.GetHeight()),
		}
		preview = videoPreview(vid)

	case waMsg.GetAudioMessage() != nil:
		aud := waMsg.GetAudioMessage()
		msg.Type = "audio"
		ctxInfo = aud.GetContextInfo()
		media = &store.MediaRecord{
			MessageID:     msg.ID,
			ChatID:        msg.ChatID,
			Mime:          aud.GetMimetype(),
			Size:          int64(aud.GetFileLength()),
			Status:        "pending",
			DirectPath:    aud.GetDirectPath(),
			MediaURL:      aud.GetURL(),
			MediaKey:      aud.GetMediaKey(),
			FileEncSHA256: aud.GetFileEncSHA256(),
			FileSHA256:    aud.GetFileSHA256(),
			Duration:      int(aud.GetSeconds()),
			IsPTT:         aud.GetPTT(),
		}
		if aud.GetPTT() {
			preview = "[Voice message]"
		} else {
			preview = "[Audio]"
		}

	case waMsg.GetDocumentMessage() != nil:
		doc := waMsg.GetDocumentMessage()
		msg.Type = "document"
		msg.Body = doc.GetCaption()
		if msg.Body == "" {
			msg.Body = doc.GetFileName()
		}
		ctxInfo = doc.GetContextInfo()
		thumb = doc.GetJPEGThumbnail()
		media = &store.MediaRecord{
			MessageID:     msg.ID,
			ChatID:        msg.ChatID,
			Mime:          doc.GetMimetype(),
			Size:          int64(doc.GetFileLength()),
			Status:        "pending",
			DirectPath:    doc.GetDirectPath(),
			MediaURL:      doc.GetURL(),
			MediaKey:      doc.GetMediaKey(),
			FileEncSHA256: doc.GetFileEncSHA256(),
			FileSHA256:    doc.GetFileSHA256(),
			FileName:      doc.GetFileName(),
		}
		preview = mediaPreview("[Document]", doc.GetFileName())

	case waMsg.GetStickerMessage() != nil:
		stk := waMsg.GetStickerMessage()
		msg.Type = "sticker"
		ctxInfo = stk.GetContextInfo()
		media = &store.MediaRecord{
			MessageID:     msg.ID,
			ChatID:        msg.ChatID,
			Mime:          stk.GetMimetype(),
			Size:          int64(stk.GetFileLength()),
			Status:        "pending",
			DirectPath:    stk.GetDirectPath(),
			MediaURL:      stk.GetURL(),
			MediaKey:      stk.GetMediaKey(),
			FileEncSHA256: stk.GetFileEncSHA256(),
			FileSHA256:    stk.GetFileSHA256(),
			Width:         int(stk.GetWidth()),
			Height:        int(stk.GetHeight()),
			IsAnimated:    stk.GetIsAnimated(),
		}
		preview = "[Sticker]"

	case waMsg.GetProtocolMessage() != nil:
		proto := waMsg.GetProtocolMessage()
		if proto.GetType() == waE2E.ProtocolMessage_REVOKE && proto.GetKey().GetID() != "" {
			msg.ID = proto.GetKey().GetID()
			msg.Type = "text"
			msg.Body = ""
			msg.Deleted = true
			preview = "This message was deleted"
		} else {
			return store.Message{}, nil, nil, "", false
		}

	default:
		return store.Message{}, nil, nil, "", false
	}

	if ctxInfo != nil && ctxInfo.GetStanzaID() != "" {
		msg.ReplyToID = ctxInfo.GetStanzaID()
		if p := ctxInfo.GetParticipant(); p != "" {
			if parsed, err := types.ParseJID(p); err == nil {
				msg.ReplyToSender = canonicalJID(parsed)
			} else {
				msg.ReplyToSender = p
			}
		}
		msg.ReplyToPreview = extractQuotedPreview(ctxInfo.GetQuotedMessage())
	}

	return msg, media, thumb, preview, true
}

func extractQuotedPreview(q *waE2E.Message) string {
	if q == nil {
		return ""
	}
	switch {
	case q.GetConversation() != "":
		return truncatePreview(q.GetConversation())
	case q.GetExtendedTextMessage() != nil:
		return truncatePreview(q.GetExtendedTextMessage().GetText())
	case q.GetImageMessage() != nil:
		return mediaPreview("[Photo]", q.GetImageMessage().GetCaption())
	case q.GetVideoMessage() != nil:
		return videoPreview(q.GetVideoMessage())
	case q.GetAudioMessage() != nil:
		if q.GetAudioMessage().GetPTT() {
			return "[Voice message]"
		}
		return "[Audio]"
	case q.GetDocumentMessage() != nil:
		return mediaPreview("[Document]", q.GetDocumentMessage().GetFileName())
	case q.GetStickerMessage() != nil:
		return "[Sticker]"
	default:
		return ""
	}
}

func mediaPreview(tag, caption string) string {
	caption = strings.TrimSpace(caption)
	if caption == "" {
		return tag
	}
	return truncatePreview(tag + " " + caption)
}

func truncatePreview(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	runes := []rune(s)
	if len(runes) <= 120 {
		return s
	}
	return string(runes[:119]) + "…"
}

func videoPreview(video *waE2E.VideoMessage) string {
	if video.GetGifPlayback() {
		return mediaPreview("[GIF]", video.GetCaption())
	}
	return mediaPreview("[Video]", video.GetCaption())
}
