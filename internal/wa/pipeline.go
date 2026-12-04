package wa

import (
	"context"
	"log"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-desktop/internal/store"
)

// Small event payloads emitted to the UI after SQLite persistence.
type MessageEvent struct {
	Notify    bool   `json:"-"`
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
}

type ReceiptEvent struct {
	ChatID     string   `json:"chatId"`
	MessageIDs []string `json:"messageIds"`
	Status     string   `json:"status"`
}

type PresenceEvent struct {
	JID      string `json:"jid"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"lastSeen"`
}

type ContactEvent struct {
	JID string `json:"jid"`
}

type SyncEvent struct {
	SyncType      string `json:"syncType"`
	Progress      uint32 `json:"progress"`
	ChatsAdded    int    `json:"chatsAdded"`
	MessagesAdded int    `json:"messagesAdded"`
}

func (m *Manager) handleMessage(evt *events.Message) {
	if m.cache == nil {
		return
	}
	ctx := context.Background()

	if evt.Info.PushName != "" && !evt.Info.IsFromMe {
		senderJID := canonicalJID(evt.Info.Sender)
		if senderJID != "" {
			if err := m.cache.UpdatePushName(ctx, senderJID, evt.Info.PushName); err != nil {
				log.Printf("wa: update push name from message failed: %v", err)
			}
		}
	}

	if evt.Message != nil {
		if rxn := evt.Message.GetReactionMessage(); rxn != nil {
			m.handleReactionMessage(ctx, evt, rxn)
			return
		}
		if pm := evt.Message.GetProtocolMessage(); pm != nil && pm.GetType() == waE2E.ProtocolMessage_REVOKE {
			m.handleRevokeMessage(ctx, evt, pm)
			return
		}
	}

	msg, media, thumb, preview, ok := parseMessageEvent(evt)
	if !ok {
		return
	}
	if media != nil && len(thumb) > 0 && m.cb.SaveThumbnail != nil {
		if tp, err := m.cb.SaveThumbnail(msg.ChatID, msg.ID, thumb); err == nil {
			media.ThumbPath = tp
		}
	}

	preview = m.ResolveMentionText(ctx, preview)

	if err := m.cache.UpsertMessage(ctx, msg, media, evt.Info.IsGroup, preview); err != nil {
		log.Printf("wa: persist message failed (chat=%s): %v", msg.ChatID, err)
		m.updateStatus(func() {
			if !m.offlineComplete {
				m.status.SyncError = "Some messages could not be saved."
			}
		})
		return
	}

	if m.cb.OnMessage != nil {
		m.mu.Lock()
		notify := m.offlineComplete && !m.status.Syncing && !evt.IsEdit && !evt.Info.IsFromMe && evt.SourceWebMsg == nil
		m.mu.Unlock()
		m.cb.OnMessage(MessageEvent{ChatID: msg.ChatID, MessageID: msg.ID, Notify: notify})
	}
}

// Register each history download before the socket can announce the end of offline delivery.
func (m *Manager) queueHistoryDownload(notif *waE2E.HistorySyncNotification) {
	var cli *whatsmeow.Client
	var ctx context.Context
	var previous chan struct{}
	done := make(chan struct{})
	m.updateStatus(func() {
		cli = m.client
		ctx = m.historyCtx
		if cli == nil || ctx == nil || ctx.Err() != nil || m.closed {
			cli = nil
			return
		}
		previous, m.historyTail = m.historyTail, done
		m.historyPending++
	})
	if cli == nil {
		return
	}
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		err := ctx.Err()
		if err == nil {
			data, downloadErr := cli.DownloadHistorySync(ctx, notif, true)
			err = downloadErr
			if err == nil {
				err = m.processHistorySync(ctx, cli, &events.HistorySync{Data: data})
			}
		}
		m.updateStatus(func() {
			m.historyPending--
			if err != nil && ctx.Err() == nil && m.client == cli {
				log.Printf("wa: history sync failed: %v", err)
				m.status.SyncError = "Some message history could not be downloaded or saved."
			}
		})
		if err == nil {
			if err := cli.DeleteMedia(ctx, whatsmeow.MediaHistory, notif.GetDirectPath(), notif.GetFileEncSHA256(), notif.GetEncHandle()); err != nil {
				log.Printf("wa: delete processed history download: %v", err)
			}
		}
	}()
}

// Drain queued writes before clearing the account cache or closing its database.
func (m *Manager) stopHistory() {
	m.mu.Lock()
	if m.cancelHistory != nil {
		m.cancelHistory()
	}
	tail := m.historyTail
	m.mu.Unlock()
	if tail != nil {
		<-tail
	}
}

func (m *Manager) processHistorySync(ctx context.Context, cli *whatsmeow.Client, evt *events.HistorySync) error {
	data := evt.Data
	for _, sticker := range data.GetFavoriteStickers() {
		if err := m.saveFavorite(ctx, sticker.GetFileSHA256(), sticker); err != nil {
			return err
		}
	}
	contacts := make([]store.Contact, 0, len(data.GetPushnames()))
	for _, pn := range data.GetPushnames() {
		parsed, err := types.ParseJID(pn.GetID())
		if err != nil || shouldIgnoreChat(parsed) {
			continue
		}
		if name := pn.GetPushname(); name != "" {
			contacts = append(contacts, store.Contact{
				JID:      canonicalJID(parsed),
				PushName: name,
			})
		}
	}

	convs := data.GetConversations()
	chats := make([]store.Chat, 0, len(convs))
	messages := make([]store.Message, 0, len(convs)*8)
	var mediaRows []store.MediaRecord

	for _, conv := range convs {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil || shouldIgnoreChat(chatJID) {
			continue
		}

		chatID := canonicalJID(chatJID)
		name := conv.GetName()
		if name == "" {
			name = conv.GetDisplayName()
		}
		ch := store.Chat{
			ID:            chatID,
			Name:          name,
			IsGroup:       chatJID.Server == types.GroupServer,
			UnreadCount:   int(conv.GetUnreadCount()),
			LastMessageTS: int64(conv.GetConversationTimestamp()),
			Archived:      conv.GetArchived(),
			Pinned:        int(conv.GetPinned()),
			MuteUntil:     int64(conv.GetMuteEndTime()),
		}

		for _, hMsg := range conv.GetMessages() {
			webMsg := hMsg.GetMessage()
			if webMsg == nil {
				continue
			}
			parsedEvt, err := cli.ParseWebMessage(chatJID, webMsg)
			if err != nil {
				continue
			}
			msg, media, thumb, preview, ok := parseMessageEvent(parsedEvt)
			if !ok {
				continue
			}
			messages = append(messages, msg)
			if media != nil {
				if len(thumb) > 0 && m.cb.SaveThumbnail != nil {
					if tp, err := m.cb.SaveThumbnail(msg.ChatID, msg.ID, thumb); err == nil {
						media.ThumbPath = tp
					}
				}
				mediaRows = append(mediaRows, *media)
			}
			if msg.Timestamp >= ch.LastMessageTS {
				ch.LastMessageTS = msg.Timestamp
				ch.LastMessageID = msg.ID
				ch.LastMessagePreview = preview
			}
		}

		chats = append(chats, ch)
	}

	if err := m.cache.UpsertHistoryBatch(ctx, chats, messages, contacts, mediaRows); err != nil {
		return err
	}

	if m.cb.OnSync != nil {
		m.cb.OnSync(SyncEvent{
			SyncType:      data.GetSyncType().String(),
			Progress:      data.GetProgress(),
			ChatsAdded:    len(chats),
			MessagesAdded: len(messages),
		})
	}
	return nil
}

func (m *Manager) handleReceipt(evt *events.Receipt) {
	if m.cache == nil || shouldIgnoreChat(evt.Chat) || len(evt.MessageIDs) == 0 {
		return
	}

	var status string
	switch evt.Type {
	case types.ReceiptTypeDelivered, types.ReceiptTypeSender:
		status = "delivered"
	case types.ReceiptTypeRead, types.ReceiptTypeReadSelf:
		status = "read"
	case types.ReceiptTypePlayed, types.ReceiptTypePlayedSelf:
		status = "played"
	default:
		return
	}

	chatID := canonicalJID(evt.Chat)
	ids := make([]string, len(evt.MessageIDs))
	for i, id := range evt.MessageIDs {
		ids[i] = string(id)
	}

	if err := m.cache.UpdateReceipts(context.Background(), chatID, ids, status); err != nil {
		log.Printf("wa: update receipts failed (chat=%s): %v", chatID, err)
		return
	}

	if m.cb.OnReceipt != nil {
		m.cb.OnReceipt(ReceiptEvent{ChatID: chatID, MessageIDs: ids, Status: status})
	}
}

func (m *Manager) handlePresence(evt *events.Presence) {
	if m.cache == nil || shouldIgnoreChat(evt.From) {
		return
	}
	jid := canonicalJID(evt.From)
	online := !evt.Unavailable
	var lastSeen int64
	if !evt.LastSeen.IsZero() {
		lastSeen = evt.LastSeen.Unix()
	}

	if err := m.cache.UpdatePresence(context.Background(), jid, online, lastSeen); err != nil {
		log.Printf("wa: update presence failed: %v", err)
		return
	}

	if m.cb.OnPresence != nil {
		m.cb.OnPresence(PresenceEvent{JID: jid, Online: online, LastSeen: lastSeen})
	}
}

func (m *Manager) handleChatPresence(evt *events.ChatPresence) {
	if m.cb.OnTyping == nil || shouldIgnoreChat(evt.Chat) {
		return
	}
	chatID := canonicalJID(evt.Chat)
	senderID := canonicalJID(evt.Sender)
	var senderName string
	if evt.IsGroup && m.cache != nil && senderID != "" {
		if resolved, err := m.cache.ResolveDisplayName(context.Background(), senderID); err == nil && resolved != "" {
			senderName = resolved
		}
	}
	m.cb.OnTyping(TypingEvent{
		ChatID:     chatID,
		SenderJID:  senderID,
		SenderName: senderName,
		Typing:     evt.State == types.ChatPresenceComposing,
		Media:      string(evt.Media),
	})
}
