package wa

import (
	"context"
	"log"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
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
	if m.cache == nil || evt == nil || shouldIgnoreChat(evt.Info.Chat) {
		return
	}
	ctx := m.getSessionCtx()

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()

	if evt.Info.PushName != "" && !evt.Info.IsFromMe {
		for _, id := range m.chatIDCandidatesWithAlt(ctx, cli, evt.Info.Sender, evt.Info.SenderAlt) {
			if err := m.cache.UpdatePushName(ctx, id, evt.Info.PushName); err != nil {
				log.Printf("wa: update push name from message failed: %v", err)
			}
		}
	}

	if evt.Message != nil {
		if rxn := evt.Message.GetReactionMessage(); rxn != nil {
			m.handleReactionMessage(ctx, evt, rxn)
			return
		}
		if pm := evt.Message.GetProtocolMessage(); pm != nil && pm.GetType() == waE2E.ProtocolMessage_EPHEMERAL_SETTING {
			changed := pm.GetEphemeralSettingTimestamp()
			if changed <= 0 {
				changed = evt.Info.Timestamp.Unix()
			}
			alt := evt.Info.SenderAlt
			if evt.Info.IsFromMe {
				alt = evt.Info.RecipientAlt
			}
			if evt.Info.IsGroup {
				alt = types.EmptyJID
			}
			chat := m.resolveCanonicalChatID(ctx, cli, evt.Info.Chat, alt)
			if err := m.cache.SetTimer(ctx, chat, pm.GetEphemeralExpiration(), changed); err != nil {
				log.Printf("wa: save disappearing timer: %v", err)
			}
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
	var altChat types.JID
	if !evt.Info.IsGroup {
		if evt.Info.IsFromMe {
			altChat = evt.Info.RecipientAlt
		} else {
			altChat = evt.Info.SenderAlt
		}
	}
	resolvedChatID := m.resolveCanonicalChatID(ctx, cli, evt.Info.Chat, altChat)
	if resolvedChatID != "" && resolvedChatID != msg.ChatID {
		msg.ChatID = resolvedChatID
		if media != nil {
			media.ChatID = resolvedChatID
		}
	}
	if !evt.Info.IsFromMe && !evt.Info.SenderAlt.IsEmpty() && evt.Info.SenderAlt.Server == types.DefaultUserServer {
		msg.SenderJID = canonicalJID(evt.Info.SenderAlt)
	} else if !evt.Info.IsFromMe && evt.Info.Sender.Server == types.HiddenUserServer {
		if resolvedSender := m.resolveCanonicalChatID(ctx, cli, evt.Info.Sender, evt.Info.SenderAlt); resolvedSender != "" {
			msg.SenderJID = resolvedSender
		}
	}
	if gone, err := m.cache.Suppressed(ctx, msg.ChatID, msg.ID); err != nil || gone {
		return
	}
	existing, err := m.cache.GetMessage(ctx, msg.ChatID, msg.ID)
	if err != nil {
		log.Printf("wa: check existing message failed (chat=%s): %v", msg.ChatID, err)
		return
	}
	if existing != nil && !m.sentByAuthor(ctx, cli, evt, existing) {
		log.Printf("wa: ignored change to another sender's message (chat=%s id=%s)", msg.ChatID, msg.ID)
		return
	}
	if media != nil && len(thumb) > 0 && m.cb.SaveThumbnail != nil {
		if tp, err := m.cb.SaveThumbnail(msg.ChatID, msg.ID, thumb); err != nil {
			log.Printf("wa: save thumbnail failed (chat=%s id=%s): %v", msg.ChatID, msg.ID, err)
		} else {
			media.ThumbPath = tp
		}
	}
	if msg.ReplyToID != "" && msg.ExpiresAt == 0 && m.cb.SaveThumbnail != nil {
		if qThumb := extractMessageQuotedThumb(evt.Message); len(qThumb) > 0 {
			if allowed, err := m.cache.CanCacheQuote(ctx, msg.ChatID, msg.ReplyToID); err == nil && allowed {
				_, _ = m.cb.SaveThumbnail(msg.ChatID, "quote:"+msg.ID, qThumb)
			}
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
		notify := m.offlineComplete && !m.status.Syncing && !msg.Edited && !evt.Info.IsFromMe && evt.SourceWebMsg == nil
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
	if m.cache == nil || evt == nil || evt.Data == nil {
		return nil
	}
	data := evt.Data
	for _, sticker := range data.GetFavoriteStickers() {
		if err := m.saveFavorite(ctx, sticker.GetFileSHA256(), sticker); err != nil {
			log.Printf("wa: save favorite sticker from history failed: %v", err)
		}
	}
	for _, sticker := range data.GetRecentStickers() {
		if err := m.saveRecentSticker(ctx, sticker.GetFileSHA256(), sticker, sticker.GetLastStickerSentTS()); err != nil {
			log.Printf("wa: save recent sticker from history failed: %v", err)
		}
	}
	contacts := make([]store.Contact, 0, len(data.GetPushnames()))
	batchNames := make(map[string]string, len(data.GetPushnames()))
	for _, pn := range data.GetPushnames() {
		parsed, err := types.ParseJID(pn.GetID())
		if err != nil || shouldIgnoreChat(parsed) {
			continue
		}
		if name := pn.GetPushname(); name != "" {
			canon := canonicalJID(parsed)
			contacts = append(contacts, store.Contact{
				JID:      canon,
				PushName: name,
			})
			if parsed.User != "" {
				batchNames[parsed.User] = name
			}
		}
	}

	convs := data.GetConversations()
	chats := make([]store.Chat, 0, len(convs))
	messages := make([]store.Message, 0, len(convs)*8)
	var mediaRows []store.MediaRecord
	var reactionRows []store.HistoryReaction

	for _, conv := range convs {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil || shouldIgnoreChat(chatJID) {
			continue
		}

		chatID := m.resolveCanonicalChatID(ctx, cli, chatJID, types.EmptyJID)
		if chatID == "" {
			chatID = canonicalJID(chatJID)
		}
		if conv.EphemeralExpiration != nil {
			if err := m.cache.SetTimer(ctx, chatID, conv.GetEphemeralExpiration(), conv.GetEphemeralSettingTimestamp()); err != nil {
				return err
			}
		}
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
			Pinned:        int64(conv.GetPinned()),
			MuteUntil:     normalizeMuteEndTime(conv.GetMuteEndTime()),
		}

		var latestMsgTS int64
		for _, hMsg := range conv.GetMessages() {
			webMsg := hMsg.GetMessage()
			if webMsg == nil {
				continue
			}
			parsedEvt, err := cli.ParseWebMessage(chatJID, webMsg)
			if err != nil {
				continue
			}
			for _, rxn := range webMsg.GetReactions() {
				rk := rxn.GetKey()
				if rk == nil || rxn.GetText() == "" {
					continue
				}
				var sender string
				if rk.GetFromMe() {
					if self := m.SelfJID(); self != "" {
						sender = self
					}
				} else if p := rk.GetParticipant(); p != "" {
					if pj, pErr := types.ParseJID(p); pErr == nil {
						sender = m.resolveCanonicalChatID(ctx, cli, pj, types.EmptyJID)
					}
				} else if chatJID.Server != types.GroupServer {
					sender = chatID
				}
				if sender != "" {
					reactionRows = append(reactionRows, store.HistoryReaction{
						ChatID:    chatID,
						MessageID: webMsg.GetKey().GetID(),
						SenderJID: sender,
						Emoji:     rxn.GetText(),
						Timestamp: rxn.GetSenderTimestampMS() / 1000,
					})
				}
			}
			parsedEvt.SourceWebMsg = webMsg
			msg, media, thumb, preview, ok := parseMessageEvent(parsedEvt)
			if !ok {
				continue
			}
			msg.ChatID = chatID
			if media != nil && len(thumb) > 0 {
				if gone, err := m.cache.Suppressed(ctx, chatID, msg.ID); err != nil {
					return err
				} else if gone {
					continue
				}
			}
			if msg.FromMe {
				msg.Status = historyStatus(webMsg)
			}
			if media != nil {
				media.ChatID = chatID
			}
			messages = append(messages, msg)
			if media != nil {
				if len(thumb) > 0 && m.cb.SaveThumbnail != nil {
					if tp, err := m.cb.SaveThumbnail(msg.ChatID, msg.ID, thumb); err != nil {
						log.Printf("wa: save history thumbnail failed: %v", err)
					} else {
						media.ThumbPath = tp
					}
				}
				mediaRows = append(mediaRows, *media)
			}
			if msg.Timestamp >= latestMsgTS {
				latestMsgTS = msg.Timestamp
				ch.LastMessageTS = msg.Timestamp
				ch.LastMessageID = msg.ID
				if msg.Deleted {
					ch.LastMessagePreview = "This message was deleted"
				} else {
					resolvedPreview := mentionTokenRe.ReplaceAllStringFunc(preview, func(token string) string {
						if n := batchNames[token[1:]]; n != "" {
							return "@" + n
						}
						return token
					})
					ch.LastMessagePreview = m.ResolveMentionText(ctx, resolvedPreview)
				}
			}
		}

		chats = append(chats, ch)
	}

	if err := m.cache.UpsertHistoryBatch(ctx, chats, messages, contacts, mediaRows); err != nil {
		return err
	}
	if len(reactionRows) > 0 {
		if err := m.cache.UpsertReactionsBatch(ctx, reactionRows); err != nil {
			log.Printf("wa: persist history reactions failed: %v", err)
		}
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

// historyStatus maps the delivery state the phone recorded for one of our own messages.
func historyStatus(webMsg *waWeb.WebMessageInfo) string {
	if webMsg.Status == nil {
		return "sent"
	}
	switch webMsg.GetStatus() {
	case waWeb.WebMessageInfo_ERROR:
		return "failed"
	case waWeb.WebMessageInfo_DELIVERY_ACK:
		return "delivered"
	case waWeb.WebMessageInfo_READ:
		return "read"
	case waWeb.WebMessageInfo_PLAYED:
		return "played"
	default:
		return "sent"
	}
}

func (m *Manager) handleReceipt(evt *events.Receipt) {
	if m.cache == nil || shouldIgnoreChat(evt.Chat) || len(evt.MessageIDs) == 0 {
		return
	}

	var status string
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		status = "delivered"
	case types.ReceiptTypeRead, types.ReceiptTypeReadSelf:
		status = "read"
	case types.ReceiptTypePlayed:
		status = "played"
	default:
		return
	}
	// Our own other devices say nothing about the recipient; only their reads matter, to clear unread.
	ownDevice := evt.IsFromMe || evt.Type == types.ReceiptTypeReadSelf
	if ownDevice && status != "read" {
		return
	}

	ids := make([]string, len(evt.MessageIDs))
	for i, id := range evt.MessageIDs {
		ids[i] = string(id)
	}

	ctx := context.Background()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	chatID := m.resolveCanonicalChatID(ctx, cli, evt.Chat, types.EmptyJID)
	if chatID == "" {
		chatID = canonicalJID(evt.Chat)
	}
	receiptTS := evt.Timestamp.Unix()
	if receiptTS <= 0 {
		receiptTS = time.Now().Unix()
	}
	receiptUser := canonicalJID(evt.Sender)
	if receiptUser == "" && evt.Chat.Server != types.GroupServer {
		receiptUser = chatID
	}

	if ownDevice {
		if err := m.cache.MarkChatRead(ctx, chatID); err == nil && m.cb.OnChatUpdate != nil {
			m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: chatID})
		}
		return
	}

	if receiptUser != "" {
		if err := m.cache.UpsertMessageReceipts(ctx, chatID, ids, receiptUser, status, receiptTS); err != nil {
			log.Printf("wa: upsert message receipts failed (chat=%s): %v", chatID, err)
		}
	}
	if evt.Chat.Server == types.GroupServer {
		// One member's receipt doesn't speak for the group.
		m.queueGroupReceipts(cli, evt.Chat, chatID, ids)
		return
	}
	if err := m.cache.UpdateReceipts(ctx, chatID, ids, status); err != nil {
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
	ctx := context.Background()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	online := !evt.Unavailable
	var lastSeen int64
	if !evt.LastSeen.IsZero() {
		lastSeen = evt.LastSeen.Unix()
	}

	for _, jid := range m.chatIDCandidates(ctx, cli, evt.From) {
		if err := m.cache.UpdatePresence(ctx, jid, online, lastSeen); err != nil {
			log.Printf("wa: update presence failed: %v", err)
			continue
		}
		if m.cb.OnPresence != nil {
			m.cb.OnPresence(PresenceEvent{JID: jid, Online: online, LastSeen: lastSeen})
		}
	}
}

func (m *Manager) handleChatPresence(evt *events.ChatPresence) {
	if m.cb.OnTyping == nil || shouldIgnoreChat(evt.Chat) {
		return
	}
	ctx := context.Background()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	senderID := canonicalJID(evt.Sender)
	var senderName string
	if evt.IsGroup && m.cache != nil && senderID != "" {
		if resolved, err := m.cache.ResolveDisplayName(ctx, senderID); err == nil && resolved != "" {
			senderName = resolved
		}
	}
	for _, chatID := range m.chatIDCandidates(ctx, cli, evt.Chat) {
		m.cb.OnTyping(TypingEvent{
			ChatID:     chatID,
			SenderJID:  senderID,
			SenderName: senderName,
			Typing:     evt.State == types.ChatPresenceComposing,
			Media:      string(evt.Media),
		})
	}
}

func (m *Manager) handleMarkChatAsRead(evt *events.MarkChatAsRead) {
	if m.cache == nil || evt == nil || evt.Action == nil || shouldIgnoreChat(evt.JID) {
		return
	}
	ctx := context.Background()
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	markRead := evt.Action.GetRead()
	for _, chatID := range m.chatIDCandidates(ctx, cli, evt.JID) {
		var err error
		if markRead {
			err = m.cache.MarkChatRead(ctx, chatID)
		} else {
			err = m.cache.MarkChatUnread(ctx, chatID)
		}
		if err != nil {
			log.Printf("wa: mark chat read=%v from appstate failed (chat=%s): %v", markRead, chatID, err)
			continue
		}
		if !evt.FromFullSync && m.cb.OnChatUpdate != nil {
			m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: chatID})
		}
	}
}

func (m *Manager) handleGroupInfoEvent(evt *events.GroupInfo) {
	if m.cache != nil && evt != nil && evt.Ephemeral != nil {
		if err := m.cache.SetTimer(m.getSessionCtx(), canonicalJID(evt.JID), evt.Ephemeral.DisappearingTimer, evt.Timestamp.Unix()); err != nil {
			log.Printf("wa: save group timer: %v", err)
		}
	}
	if m.cache == nil || evt == nil || evt.Name == nil || evt.Name.Name == "" || shouldIgnoreChat(evt.JID) {
		return
	}
	chatID := canonicalJID(evt.JID)
	if err := m.cache.UpdateChatName(context.Background(), chatID, evt.Name.Name); err != nil {
		log.Printf("wa: update group name from event failed: %v", err)
		return
	}
	if m.cb.OnChatUpdate != nil {
		m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: chatID})
	}
}

func (m *Manager) handleJoinedGroupEvent(evt *events.JoinedGroup) {
	if m.cache == nil || evt == nil || evt.Name == "" || shouldIgnoreChat(evt.JID) {
		return
	}
	chatID := canonicalJID(evt.JID)
	if err := m.cache.UpdateChatName(context.Background(), chatID, evt.Name); err != nil {
		log.Printf("wa: update joined group name failed: %v", err)
		return
	}
	if m.cb.OnChatUpdate != nil {
		m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: chatID})
	}
}

func (m *Manager) chatIDCandidatesWithAlt(ctx context.Context, cli *whatsmeow.Client, primary, alt types.JID) []string {
	ids := m.chatIDCandidates(ctx, cli, primary)
	if !alt.IsEmpty() {
		altID := canonicalJID(alt)
		found := false
		for _, id := range ids {
			if id == altID {
				found = true
				break
			}
		}
		if !found && altID != "" {
			ids = append(ids, altID)
		}
	}
	return ids
}

func (m *Manager) resolveCanonicalChatID(ctx context.Context, cli *whatsmeow.Client, chatJID, altJID types.JID) string {
	candidates := m.chatIDCandidatesWithAlt(ctx, cli, chatJID, altJID)
	if len(candidates) == 0 {
		return ""
	}
	if m.cache != nil {
		for _, id := range candidates {
			if ch, err := m.cache.GetChat(ctx, id); err == nil && ch != nil {
				return id
			}
		}
	}
	// Prefer PN JID over LID when creating a new 1:1 chat if both are known.
	for _, id := range candidates {
		if len(id) > len("@s.whatsapp.net") && id[len(id)-len("@s.whatsapp.net"):] == "@s.whatsapp.net" {
			return id
		}
	}
	return candidates[0]
}

func extractMessageQuotedThumb(waMsg *waE2E.Message) []byte {
	if waMsg == nil {
		return nil
	}
	var ctxInfo *waE2E.ContextInfo
	switch {
	case waMsg.GetExtendedTextMessage() != nil:
		ctxInfo = waMsg.GetExtendedTextMessage().GetContextInfo()
	case waMsg.GetImageMessage() != nil:
		ctxInfo = waMsg.GetImageMessage().GetContextInfo()
	case waMsg.GetVideoMessage() != nil:
		ctxInfo = waMsg.GetVideoMessage().GetContextInfo()
	case waMsg.GetPtvMessage() != nil:
		ctxInfo = waMsg.GetPtvMessage().GetContextInfo()
	case waMsg.GetAudioMessage() != nil:
		ctxInfo = waMsg.GetAudioMessage().GetContextInfo()
	case waMsg.GetDocumentMessage() != nil:
		ctxInfo = waMsg.GetDocumentMessage().GetContextInfo()
	case waMsg.GetStickerMessage() != nil:
		ctxInfo = waMsg.GetStickerMessage().GetContextInfo()
	}
	if ctxInfo == nil {
		return nil
	}
	return extractQuotedThumbnail(ctxInfo.GetQuotedMessage())
}

func normalizeMuteEndTime(raw uint64) int64 {
	if raw == 0 {
		return 0
	}
	if raw > 1e14 || raw == ^uint64(0) {
		return -1
	}
	if raw > 1e11 {
		return int64(raw / 1000)
	}
	return int64(raw)
}
