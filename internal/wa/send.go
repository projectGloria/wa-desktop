package wa

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

func isEditableType(msgType string) bool {
	return msgType == "text" || msgType == "video" || msgType == "image" || msgType == "document"
}

func validateEdit(msg *store.Message, text string, now time.Time) error {
	if msg == nil || !msg.FromMe || msg.Deleted || !isEditableType(msg.Type) || msg.Status == "pending" || msg.Status == "failed" {
		return errors.New("only your own sent text or media messages can be edited")
	}
	if now.Sub(time.Unix(msg.Timestamp, 0)) >= whatsmeow.EditWindow {
		return errors.New("the time limit for editing this message has passed")
	}
	if msg.Type == "text" && text == "" {
		return errors.New("enter new message text")
	}
	if text == msg.Body {
		return errors.New("enter new message text")
	}
	return nil
}

func (m *Manager) EditMessage(ctx context.Context, chatID, messageID, text, owner string) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil || m.cache == nil {
		return errors.New("not connected to WhatsApp")
	}
	if owner == "" || canonicalJID(*cli.Store.ID) != owner {
		return errors.New("account changed")
	}
	ctx, done, err := m.beginWork(ctx, cli)
	if err != nil {
		return err
	}
	defer done()
	jid, err := types.ParseJID(chatID)
	if err != nil {
		return err
	}
	msg, err := m.cache.GetMessage(ctx, chatID, messageID)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if err := validateEdit(msg, text, time.Now()); err != nil {
		return err
	}
	info := m.applyMentions(ctx, cli, jid, text, nil)
	var content *waE2E.Message
	var preview string
	if msg.Type == "text" {
		content = m.buildOutgoingTextMessage(ctx, text, info, false)
		preview = truncatePreview(text)
	} else {
		mw, err := m.cache.GetMedia(ctx, chatID, messageID)
		if err != nil || mw == nil {
			return errors.New("original media metadata not found")
		}
		rec := mw.Record
		up := whatsmeow.UploadResponse{
			URL:           rec.MediaURL,
			DirectPath:    rec.DirectPath,
			MediaKey:      rec.MediaKey,
			FileEncSHA256: rec.FileEncSHA256,
			FileSHA256:    rec.FileSHA256,
			FileLength:    uint64(max(0, rec.Size)),
		}
		content, preview = buildOutgoingMediaMessage(msg.Type, rec.Mime, rec.FileName, text, up, info)
		if msg.Type == "video" && content.VideoMessage != nil {
			if rec.Width > 0 {
				content.VideoMessage.Width = proto.Uint32(uint32(rec.Width))
			}
			if rec.Height > 0 {
				content.VideoMessage.Height = proto.Uint32(uint32(rec.Height))
			}
			if rec.Duration > 0 {
				content.VideoMessage.Seconds = proto.Uint32(uint32(rec.Duration))
			}
			if rec.IsAnimated {
				content.VideoMessage.GifPlayback = proto.Bool(true)
			}
		} else if msg.Type == "image" && content.ImageMessage != nil {
			if rec.Width > 0 {
				content.ImageMessage.Width = proto.Uint32(uint32(rec.Width))
			}
			if rec.Height > 0 {
				content.ImageMessage.Height = proto.Uint32(uint32(rec.Height))
			}
		}
	}
	if _, err := cli.SendMessage(ctx, jid, cli.BuildEdit(jid, messageID, content)); err != nil {
		return fmt.Errorf("edit message: %w", err)
	}
	msg.Body, msg.Edited = text, true
	if err := m.cache.UpsertMessage(ctx, *msg, nil, jid.Server == types.GroupServer, preview); err != nil {
		return fmt.Errorf("edit sent, but local history could not be updated: %w", err)
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: chatID, MessageID: messageID})
	}
	return nil
}

// TypingEvent is emitted when another participant starts or stops typing in a chat.
type TypingEvent struct {
	ChatID     string `json:"chatId"`
	SenderJID  string `json:"senderJid"`
	SenderName string `json:"senderName,omitempty"`
	Typing     bool   `json:"typing"`
	Media      string `json:"media,omitempty"`
}

// SendText persists an optimistic outgoing text message (optionally replying to replyToID),
// sends it over WhatsApp, and updates its delivery status.
func (m *Manager) SendText(ctx context.Context, chatID, text, replyToID, owner string, preview bool) (store.Message, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return store.Message{}, errors.New("message text is empty")
	}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return store.Message{}, errors.New("not connected to WhatsApp")
	}

	toJID, err := types.ParseJID(chatID)
	if err != nil {
		return store.Message{}, fmt.Errorf("invalid chat jid: %w", err)
	}

	msgID := string(cli.GenerateMessageID())
	canonChat := canonicalJID(toJID)
	now := m.nextOutgoingTS(ctx, canonChat)
	selfJID := canonicalJID(*cli.Store.ID)
	if owner == "" || selfJID != owner {
		return store.Message{}, errors.New("account changed")
	}
	ctx, done, err := m.beginWork(ctx, cli)
	if err != nil {
		return store.Message{}, err
	}
	defer done()

	localMsg := store.Message{
		ID:        msgID,
		ChatID:    canonChat,
		SenderJID: selfJID,
		FromMe:    true,
		Timestamp: now,
		Type:      "text",
		Body:      text,
		Status:    "pending",
	}

	ctxInfo, err := m.prepareReply(ctx, &localMsg, replyToID, selfJID)
	if err != nil {
		return store.Message{}, err
	}

	ctxInfo, err = m.applyTimer(ctx, &localMsg, ctxInfo)
	if err != nil {
		return store.Message{}, err
	}
	ctxInfo = m.applyMentions(ctx, cli, toJID, text, ctxInfo)
	if m.cache != nil {
		isGroup := toJID.Server == types.GroupServer
		if err := m.cache.UpsertMessage(ctx, localMsg, nil, isGroup, truncatePreview(text)); err != nil {
			log.Printf("wa: persist optimistic message failed: %v", err)
		}
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: localMsg.ChatID, MessageID: localMsg.ID})
	}

	waMsg := m.buildOutgoingTextMessage(ctx, text, ctxInfo, preview)

	resp, err := cli.SendMessage(ctx, toJID, waMsg, whatsmeow.SendRequestExtra{ID: types.MessageID(msgID)})
	if err != nil {
		log.Printf("wa: send message failed (chat=%s): %v", localMsg.ChatID, err)
		localMsg.Status = "failed"
		if m.cache != nil {
			updCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if uErr := m.cache.UpdateMessageStatus(updCtx, localMsg.ChatID, localMsg.ID, "failed", 0); uErr != nil {
				log.Printf("wa: update failed message status failed: %v", uErr)
			}
			cancel()
		}
		if m.cb.OnReceipt != nil {
			m.cb.OnReceipt(ReceiptEvent{ChatID: localMsg.ChatID, MessageIDs: []string{localMsg.ID}, Status: "failed"})
		}
		return localMsg, fmt.Errorf("send message: %w", err)
	}

	serverTS := resp.Timestamp.Unix()
	tsChanged := serverTS > 0 && serverTS != localMsg.Timestamp
	if serverTS > 0 {
		localMsg.Timestamp = serverTS
	}
	localMsg.Status = "sent"
	if m.cache != nil {
		updCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := m.cache.UpdateMessageStatus(updCtx, localMsg.ChatID, localMsg.ID, "sent", serverTS); err != nil {
			log.Printf("wa: update sent message status failed: %v", err)
		}
		cancel()
	}
	if tsChanged && m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: localMsg.ChatID, MessageID: localMsg.ID})
	}
	if m.cb.OnReceipt != nil {
		m.cb.OnReceipt(ReceiptEvent{ChatID: localMsg.ChatID, MessageIDs: []string{localMsg.ID}, Status: "sent"})
	}
	return localMsg, nil
}

func (m *Manager) nextOutgoingTS(ctx context.Context, chatID string) int64 {
	now := time.Now().Unix()
	if m.cache != nil && chatID != "" {
		if ch, err := m.cache.GetChat(ctx, chatID); err == nil && ch != nil && ch.LastMessageTS > now {
			return ch.LastMessageTS
		}
	}
	return now
}

// SendTyping notifies WhatsApp that the user started or stopped typing in chatID.
func (m *Manager) SendTyping(ctx context.Context, chatID string, typing bool) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return nil
	}
	toJID, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}
	state := types.ChatPresencePaused
	if typing {
		state = types.ChatPresenceComposing
	}
	return cli.SendChatPresence(ctx, toJID, state, types.ChatPresenceMediaText)
}

// MarkChatRead sends read receipts for unread incoming messages in chatID and resets unread_count.
func (m *Manager) MarkChatRead(ctx context.Context, chatID string) error {
	if m.cache == nil || chatID == "" {
		return nil
	}

	ch, err := m.cache.GetChat(ctx, chatID)
	if err != nil || ch == nil || ch.UnreadCount == 0 {
		return err
	}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()

	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}

	chatJID, parseErr := types.ParseJID(chatID)
	if parseErr != nil {
		return fmt.Errorf("invalid chat jid: %w", parseErr)
	}

	incoming, listErr := m.cache.ListRecentIncoming(ctx, chatID, ch.UnreadCount)
	if listErr != nil {
		return listErr
	}
	if len(incoming) > 0 {
		// Group by sender JID as required by whatsmeow.Client.MarkRead for groups.
		bySender := make(map[string][]types.MessageID)
		for _, msg := range incoming {
			bySender[msg.SenderJID] = append(bySender[msg.SenderJID], types.MessageID(msg.ID))
		}
		now := time.Now()
		for senderStr, ids := range bySender {
			var senderJID types.JID
			if chatJID.Server == types.GroupServer {
				if senderStr == "" {
					return errors.New("missing group sender")
				}
				var sErr error
				senderJID, sErr = types.ParseJID(senderStr)
				if sErr != nil {
					return sErr
				}
			}
			for batch := range slices.Chunk(ids, 50) {
				if err := cli.MarkRead(ctx, batch, now, chatJID, senderJID); err != nil {
					log.Printf("wa: mark read failed (chat=%s): %v", chatID, err)
					return fmt.Errorf("mark read: %w", err)
				}
			}
		}
	}
	return m.cache.MarkReadThrough(ctx, ch)
}

var sendURLRe = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"'\)\]]+`)

func (m *Manager) buildOutgoingTextMessage(ctx context.Context, text string, ctxInfo *waE2E.ContextInfo, preview bool) *waE2E.Message {
	rawURL := strings.TrimRight(sendURLRe.FindString(text), ".,;:!?")
	var lp *store.LinkPreview
	var thumb []byte
	if preview && rawURL != "" && m.cb.FetchLinkPreview != nil {
		lpCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		lp, thumb = m.cb.FetchLinkPreview(lpCtx, rawURL)
		cancel()
	}

	if lp != nil && (lp.Title != "" || lp.Description != "") {
		ext := &waE2E.ExtendedTextMessage{
			Text:        proto.String(text),
			MatchedText: proto.String(lp.URL),
			Title:       proto.String(lp.Title),
			PreviewType: waE2E.ExtendedTextMessage_NONE.Enum(),
			ContextInfo: ctxInfo,
		}
		if lp.Description != "" {
			ext.Description = proto.String(lp.Description)
		}
		if len(thumb) > 0 {
			ext.JPEGThumbnail = thumb
		}
		return &waE2E.Message{ExtendedTextMessage: ext}
	}

	if ctxInfo != nil {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(text), ContextInfo: ctxInfo,
		}}
	}
	return &waE2E.Message{Conversation: proto.String(text)}
}

func (m *Manager) applyTimer(ctx context.Context, msg *store.Message, info *waE2E.ContextInfo) (*waE2E.ContextInfo, error) {
	if m.cache == nil {
		return info, nil
	}
	seconds, changed, err := m.cache.Timer(ctx, msg.ChatID)
	if err != nil || seconds == 0 {
		return info, err
	}
	if info == nil {
		info = &waE2E.ContextInfo{}
	} else {
		info = proto.Clone(info).(*waE2E.ContextInfo)
	}
	info.Expiration = proto.Uint32(seconds)
	if changed > 0 {
		info.EphemeralSettingTimestamp = proto.Int64(changed)
	}
	msg.ExpiresAt = time.Now().Unix() + int64(seconds)
	return info, nil
}

func (m *Manager) applyMentions(ctx context.Context, cli *whatsmeow.Client, toJID types.JID, text string, info *waE2E.ContextInfo) *waE2E.ContextInfo {
	if toJID.Server != types.GroupServer || !strings.Contains(text, "@") {
		return info
	}
	matches := mentionTokenRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return info
	}
	participants, err := m.groupParticipants(ctx, cli, toJID)
	if err != nil || len(participants) == 0 {
		return info
	}
	byUser := make(map[string]string, len(participants)*2)
	for _, p := range participants {
		canon := canonicalJID(p.JID)
		if canon == "" {
			continue
		}
		if p.JID.User != "" {
			byUser[p.JID.User] = canon
		}
		if p.PhoneNumber.User != "" {
			if _, ok := byUser[p.PhoneNumber.User]; !ok {
				byUser[p.PhoneNumber.User] = canon
			}
		}
		if p.LID.User != "" {
			if _, ok := byUser[p.LID.User]; !ok {
				byUser[p.LID.User] = canon
			}
		}
	}
	seen := make(map[string]bool, len(matches))
	var mentioned []string
	for _, match := range matches {
		if jid := byUser[match[1]]; jid != "" && !seen[jid] {
			seen[jid] = true
			mentioned = append(mentioned, jid)
		}
	}
	if len(mentioned) == 0 {
		return info
	}
	if info == nil {
		info = &waE2E.ContextInfo{}
	} else {
		info = proto.Clone(info).(*waE2E.ContextInfo)
	}
	info.MentionedJID = mentioned
	return info
}
