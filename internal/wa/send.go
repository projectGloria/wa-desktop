package wa

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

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
func (m *Manager) SendText(ctx context.Context, chatID, text, replyToID string) (store.Message, error) {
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

	if m.cache != nil {
		isGroup := toJID.Server == types.GroupServer
		if err := m.cache.UpsertMessage(ctx, localMsg, nil, isGroup, truncatePreview(text)); err != nil {
			log.Printf("wa: persist optimistic message failed: %v", err)
		}
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: localMsg.ChatID, MessageID: localMsg.ID})
	}

	waMsg := m.buildOutgoingTextMessage(ctx, text, ctxInfo)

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

	limit := ch.UnreadCount
	if limit > 50 {
		limit = 50
	}
	incoming, listErr := m.cache.ListRecentIncoming(ctx, chatID, limit)
	if listErr == nil && len(incoming) > 0 {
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
					continue
				}
				var sErr error
				senderJID, sErr = types.ParseJID(senderStr)
				if sErr != nil {
					continue
				}
			}
			if err := cli.MarkRead(ctx, ids, now, chatJID, senderJID); err != nil {
				log.Printf("wa: mark read failed (chat=%s): %v", chatID, err)
				return fmt.Errorf("mark read: %w", err)
			}
		}
	}

	if latest, lErr := m.cache.GetChat(ctx, chatID); lErr == nil && latest != nil && ch.LastMessageID != "" && latest.LastMessageID != ch.LastMessageID {
		return nil
	}
	return m.cache.MarkChatRead(ctx, chatID)
}

var sendURLRe = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"'\)\]]+`)

func (m *Manager) buildOutgoingTextMessage(ctx context.Context, text string, ctxInfo *waE2E.ContextInfo) *waE2E.Message {
	rawURL := strings.TrimRight(sendURLRe.FindString(text), ".,;:!?")
	var lp *store.LinkPreview
	var thumb []byte
	if rawURL != "" && m.cb.FetchLinkPreview != nil {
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
