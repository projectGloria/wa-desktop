package wa

import (
	"strings"
	"time"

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
	if evt.IsViewOnce {
		tag := "[View-once message]"
		switch {
		case waMsg.GetImageMessage() != nil:
			tag = "[View-once photo]"
		case waMsg.GetVideoMessage() != nil, waMsg.GetPtvMessage() != nil:
			tag = "[View-once video]"
		case waMsg.GetAudioMessage() != nil:
			tag = "[View-once audio]"
		}
		msg.Type = "text"
		msg.Body = tag
		return msg, nil, nil, tag, true
	}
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

	case waMsg.GetVideoMessage() != nil, waMsg.GetPtvMessage() != nil:
		vid := waMsg.GetVideoMessage()
		if vid == nil {
			vid = waMsg.GetPtvMessage()
		}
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
		ctxInfo = stk.GetContextInfo()
		if evt.IsLottieSticker || stk.GetIsLottie() {
			msg.Type = "text"
			msg.Body = "[Sticker]"
			preview = "[Sticker]"
			break
		}
		msg.Type = "sticker"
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

	case waMsg.GetPollCreationMessage() != nil, waMsg.GetPollCreationMessageV2() != nil, waMsg.GetPollCreationMessageV3() != nil:
		poll := waMsg.GetPollCreationMessage()
		if poll == nil {
			poll = waMsg.GetPollCreationMessageV2()
		}
		if poll == nil {
			poll = waMsg.GetPollCreationMessageV3()
		}
		msg.Type = "text"
		msg.Body = mediaPreview("[Poll]", poll.GetName())
		ctxInfo = poll.GetContextInfo()
		preview = msg.Body

	case waMsg.GetLocationMessage() != nil:
		loc := waMsg.GetLocationMessage()
		msg.Type = "text"
		msg.Body = mediaPreview("[Location]", loc.GetName())
		ctxInfo = loc.GetContextInfo()
		preview = msg.Body

	case waMsg.GetContactMessage() != nil:
		ct := waMsg.GetContactMessage()
		msg.Type = "text"
		msg.Body = mediaPreview("[Contact]", ct.GetDisplayName())
		ctxInfo = ct.GetContextInfo()
		preview = msg.Body

	case waMsg.GetProtocolMessage() != nil:
		proto := waMsg.GetProtocolMessage()
		switch proto.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			if proto.GetKey().GetID() == "" {
				return store.Message{}, nil, nil, "", false
			}
			msg.ID = proto.GetKey().GetID()
			msg.Type = "text"
			msg.Body = ""
			msg.Deleted = true
			preview = "This message was deleted"
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			// evt.IsEdit is already set here: whatsmeow unwraps the EditedMessage container first.
			if proto.GetKey().GetID() == "" || proto.GetEditedMessage() == nil {
				return store.Message{}, nil, nil, "", false
			}
			unwrappedEdit := unwrapQuotedMessage(proto.GetEditedMessage())
			if unwrappedEdit == nil || unwrappedEdit.GetProtocolMessage() != nil {
				return store.Message{}, nil, nil, "", false
			}
			editedEvt := *evt
			editedEvt.Info.ID = types.MessageID(proto.GetKey().GetID())
			editedEvt.IsEdit = true
			editedEvt.Message = unwrappedEdit
			return parseMessageEvent(&editedEvt)
		default:
			return store.Message{}, nil, nil, "", false
		}

	default:
		return store.Message{}, nil, nil, "", false
	}

	web := evt.SourceWebMsg
	seconds := ctxInfo.GetExpiration()
	if seconds == 0 {
		seconds = web.GetEphemeralDuration()
	}
	if seconds > 0 {
		start := int64(web.GetEphemeralStartTimestamp())
		if start <= 0 {
			start = ts
		}
		msg.ExpiresAt = start + int64(seconds)
	}
	if end := int64(web.GetEphemeralExpirationTimestamp()); end > 0 && (msg.ExpiresAt == 0 || end < msg.ExpiresAt) {
		msg.ExpiresAt = end
	}
	if msg.ExpiresAt > 0 {
		if msg.ExpiresAt <= time.Now().Unix() {
			return store.Message{}, nil, nil, "", false
		}
	} else if evt.IsEphemeral && !msg.Deleted {
		// The device did not supply a reliable retention deadline.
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

func unwrapQuotedMessage(q *waE2E.Message) *waE2E.Message {
	for i := 0; i < 4 && q != nil; i++ {
		switch {
		case q.GetEphemeralMessage() != nil:
			q = q.GetEphemeralMessage().GetMessage()
		case q.GetViewOnceMessage() != nil:
			q = q.GetViewOnceMessage().GetMessage()
		case q.GetViewOnceMessageV2() != nil:
			q = q.GetViewOnceMessageV2().GetMessage()
		case q.GetViewOnceMessageV2Extension() != nil:
			q = q.GetViewOnceMessageV2Extension().GetMessage()
		case q.GetDocumentWithCaptionMessage() != nil:
			q = q.GetDocumentWithCaptionMessage().GetMessage()
		default:
			return q
		}
	}
	return q
}

func extractQuotedPreview(q *waE2E.Message) string {
	q = unwrapQuotedMessage(q)
	if q == nil {
		return ""
	}
	switch {
	case q.GetConversation() != "":
		return truncateQuoteText(q.GetConversation())
	case q.GetExtendedTextMessage() != nil:
		return truncateQuoteText(q.GetExtendedTextMessage().GetText())
	case q.GetImageMessage() != nil:
		return mediaPreview("[Photo]", q.GetImageMessage().GetCaption())
	case q.GetVideoMessage() != nil:
		return videoPreview(q.GetVideoMessage())
	case q.GetPtvMessage() != nil:
		return videoPreview(q.GetPtvMessage())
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

func extractQuotedThumbnail(q *waE2E.Message) []byte {
	q = unwrapQuotedMessage(q)
	if q == nil {
		return nil
	}
	switch {
	case q.GetImageMessage() != nil:
		return q.GetImageMessage().GetJPEGThumbnail()
	case q.GetVideoMessage() != nil:
		return q.GetVideoMessage().GetJPEGThumbnail()
	case q.GetPtvMessage() != nil:
		return q.GetPtvMessage().GetJPEGThumbnail()
	case q.GetDocumentMessage() != nil:
		return q.GetDocumentMessage().GetJPEGThumbnail()
	case q.GetStickerMessage() != nil:
		return q.GetStickerMessage().GetPngThumbnail()
	default:
		return nil
	}
}

func mediaPreview(tag, caption string) string {
	caption = strings.TrimSpace(caption)
	if caption == "" {
		return tag
	}
	return truncatePreview(tag + " " + caption)
}

func truncateQuoteText(s string) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= 240 {
		return s
	}
	return string(runes[:239]) + "…"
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
