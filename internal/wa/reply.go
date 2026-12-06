package wa

import (
	"context"
	"errors"
	"fmt"
	"os"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

func (m *Manager) prepareReply(ctx context.Context, outgoing *store.Message, id, selfJID string) (*waE2E.ContextInfo, error) {
	if id == "" {
		return nil, nil
	}
	if m.cache == nil {
		return nil, errors.New("cannot reply while the message cache is unavailable")
	}
	target, err := m.cache.GetMessage(ctx, outgoing.ChatID, id)
	if err != nil {
		return nil, fmt.Errorf("load message to reply to: %w", err)
	}
	if target == nil || target.Deleted {
		return nil, errors.New("the message you are replying to is no longer available")
	}
	author := target.SenderJID
	if author == "" && target.FromMe {
		author = selfJID
	}
	var thumbnail []byte
	if target.Media != nil && target.Media.HasThumb {
		media, err := m.cache.GetMedia(ctx, outgoing.ChatID, id)
		if err != nil {
			return nil, err
		}
		if media != nil && media.Record.ThumbPath != "" {
			thumbnail, _ = os.ReadFile(media.Record.ThumbPath)
		}
	}
	quote := quotedContent(target, thumbnail)
	outgoing.ReplyToID = id
	outgoing.ReplyToSender = author
	outgoing.ReplyToPreview = extractQuotedPreview(quote)
	ci := &waE2E.ContextInfo{
		StanzaID: proto.String(id), QuotedMessage: quote,
	}
	if author != "" {
		ci.Participant = proto.String(author)
	}
	return ci, nil
}

func quotedContent(target *store.Message, thumbnail []byte) *waE2E.Message {
	md := target.Media
	if md == nil {
		md = &store.MessageMedia{}
	}
	switch target.Type {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			Caption: proto.String(target.Body), Mimetype: proto.String(md.Mime), JPEGThumbnail: thumbnail,
		}}
	case "video":
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
			Caption: proto.String(target.Body), Mimetype: proto.String(md.Mime), JPEGThumbnail: thumbnail, Seconds: proto.Uint32(uint32(md.Duration)),
		}}
	case "audio":
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			Mimetype: proto.String(md.Mime), PTT: proto.Bool(md.IsPTT), Seconds: proto.Uint32(uint32(md.Duration)),
		}}
	case "document":
		caption := target.Body
		if caption == md.FileName {
			caption = ""
		}
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			FileName: proto.String(md.FileName), Caption: proto.String(caption), Mimetype: proto.String(md.Mime), JPEGThumbnail: thumbnail,
		}}
	case "sticker":
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{
			Mimetype: proto.String(md.Mime), IsAnimated: proto.Bool(md.IsAnimated), PngThumbnail: thumbnail,
		}}
	default:
		return &waE2E.Message{Conversation: proto.String(target.Body)}
	}
}
