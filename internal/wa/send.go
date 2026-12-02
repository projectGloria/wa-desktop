package wa

import (
	"context"
	"errors"
	"fmt"
	"log"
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
	now := time.Now().Unix()
	selfJID := canonicalJID(*cli.Store.ID)

	localMsg := store.Message{
		ID:        msgID,
		ChatID:    canonicalJID(toJID),
		SenderJID: selfJID,
		FromMe:    true,
		Timestamp: now,
		Type:      "text",
		Body:      text,
		Status:    "pending",
	}

	waMsg := &waE2E.Message{}
	if replyToID != "" && m.cache != nil {
		quoted, qErr := m.cache.GetMessage(ctx, localMsg.ChatID, replyToID)
		if qErr != nil {
			log.Printf("wa: lookup reply target failed: %v", qErr)
		}
		if quoted != nil {
			localMsg.ReplyToID = quoted.ID
			localMsg.ReplyToSender = quoted.SenderJID
			localMsg.ReplyToPreview = truncatePreview(quoted.Body)
			if localMsg.ReplyToPreview == "" && quoted.Type != "text" {
				localMsg.ReplyToPreview = "[" + quoted.Type + "]"
			}
			participant := quoted.SenderJID
			if participant == "" && quoted.FromMe {
				participant = selfJID
			}
			waMsg.ExtendedTextMessage = &waE2E.ExtendedTextMessage{
				Text: proto.String(text),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID:    proto.String(quoted.ID),
					Participant: proto.String(participant),
					QuotedMessage: &waE2E.Message{
						Conversation: proto.String(localMsg.ReplyToPreview),
					},
				},
			}
		} else {
			waMsg.Conversation = proto.String(text)
		}
	} else {
		waMsg.Conversation = proto.String(text)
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

	resp, err := cli.SendMessage(ctx, toJID, waMsg, whatsmeow.SendRequestExtra{ID: types.MessageID(msgID)})
	if err != nil {
		log.Printf("wa: send message failed (chat=%s): %v", localMsg.ChatID, err)
		localMsg.Status = "failed"
		if m.cache != nil {
			_ = m.cache.UpdateMessageStatus(ctx, localMsg.ChatID, localMsg.ID, "failed", 0)
		}
		if m.cb.OnReceipt != nil {
			m.cb.OnReceipt(ReceiptEvent{ChatID: localMsg.ChatID, MessageIDs: []string{localMsg.ID}, Status: "failed"})
		}
		return localMsg, fmt.Errorf("send message: %w", err)
	}

	serverTS := resp.Timestamp.Unix()
	if serverTS > 0 {
		localMsg.Timestamp = serverTS
	}
	localMsg.Status = "sent"
	if m.cache != nil {
		if err := m.cache.UpdateMessageStatus(ctx, localMsg.ChatID, localMsg.ID, "sent", serverTS); err != nil {
			log.Printf("wa: update sent message status failed: %v", err)
		}
	}
	if m.cb.OnReceipt != nil {
		m.cb.OnReceipt(ReceiptEvent{ChatID: localMsg.ChatID, MessageIDs: []string{localMsg.ID}, Status: "sent"})
	}
	return localMsg, nil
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

	if cli != nil && cli.IsConnected() {
		chatJID, parseErr := types.ParseJID(chatID)
		if parseErr == nil {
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
					if chatJID.Server == types.GroupServer && senderStr != "" {
						senderJID, _ = types.ParseJID(senderStr)
					}
					if err := cli.MarkRead(ctx, ids, now, chatJID, senderJID); err != nil {
						log.Printf("wa: mark read failed (chat=%s): %v", chatID, err)
					}
				}
			}
		}
	}

	return m.cache.MarkChatRead(ctx, chatID)
}
