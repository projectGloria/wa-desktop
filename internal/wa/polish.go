package wa

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-desktop/internal/store"
)

var mentionTokenRe = regexp.MustCompile(`@(\d{7,20})`)

// ReactionEvent is emitted when a reaction is added, updated, or removed on a message.
type ReactionEvent struct {
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
	SenderJID string `json:"senderJid"`
	Emoji     string `json:"emoji"`
}

// ChatUpdateEvent is emitted when chat metadata (pin/archive/mute) changes.
type ChatUpdateEvent struct {
	ChatID string `json:"chatId"`
}

// GroupParticipantInfo is a UI-friendly summary of a group participant.
type GroupParticipantInfo struct {
	JID          string `json:"jid"`
	Name         string `json:"name"`
	Phone        string `json:"phone,omitempty"`
	IsAdmin      bool   `json:"isAdmin"`
	IsSuperAdmin bool   `json:"isSuperAdmin"`
}

// GroupInfo is a UI-friendly summary of a WhatsApp group chat.
type GroupInfo struct {
	JID              string                 `json:"jid"`
	Name             string                 `json:"name"`
	Topic            string                 `json:"topic"`
	CreatedAt        int64                  `json:"createdAt"`
	ParticipantCount int                    `json:"participantCount"`
	Participants     []GroupParticipantInfo `json:"participants"`
	IsLocked         bool                   `json:"isLocked"`
	SelfIsAdmin      bool                   `json:"selfIsAdmin"`
	CanEditInfo      bool                   `json:"canEditInfo"`
}

// SelfJID returns the canonical JID of the currently logged-in account, or "".
func (m *Manager) SelfJID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client == nil || m.client.Store == nil || m.client.Store.ID == nil {
		return ""
	}
	return canonicalJID(*m.client.Store.ID)
}

// SelfLID returns the canonical LID of the currently logged-in account, or "".
func (m *Manager) SelfLID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client == nil || m.client.Store == nil || m.client.Store.LID.IsEmpty() {
		return ""
	}
	return canonicalJID(m.client.Store.LID)
}

// SelfPushName returns the push name of the logged-in account, or "".
func (m *Manager) SelfPushName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client == nil || m.client.Store == nil {
		return ""
	}
	return strings.TrimSpace(m.client.Store.PushName)
}

// GetGroupInfo fetches group metadata and participants from WhatsApp and resolves cached names.
func (m *Manager) GetGroupInfo(ctx context.Context, chatID string) (*GroupInfo, error) {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return nil, errors.New("not connected to WhatsApp")
	}

	jid, err := types.ParseJID(chatID)
	if err != nil {
		return nil, fmt.Errorf("invalid group jid: %w", err)
	}
	if jid.Server != types.GroupServer {
		return nil, errors.New("chat is not a group")
	}

	info, err := cli.GetGroupInfo(ctx, jid)
	if err != nil {
		return nil, fmt.Errorf("fetch group info: %w", err)
	}

	selfJID := m.SelfJID()
	selfLID := m.SelfLID()
	selfIsAdmin := false
	participants := make([]GroupParticipantInfo, 0, len(info.Participants))
	for _, p := range info.Participants {
		pj := canonicalJID(p.JID)
		phone := ""
		if !p.PhoneNumber.IsEmpty() {
			phone = "+" + p.PhoneNumber.User
		} else if p.JID.Server == types.DefaultUserServer {
			phone = "+" + p.JID.User
		}

		name := ""
		if m.cache != nil {
			if resolved, err := m.cache.ResolveDisplayName(ctx, pj); err == nil && resolved != "" {
				name = resolved
			}
			if name == "" && !p.PhoneNumber.IsEmpty() {
				if resolved, err := m.cache.ResolveDisplayName(ctx, canonicalJID(p.PhoneNumber)); err == nil && resolved != "" {
					name = resolved
				}
			}
		}
		if name == "" {
			name = strings.TrimSpace(p.DisplayName)
		}

		isSelf := (selfJID != "" && (pj == selfJID || (!p.PhoneNumber.IsEmpty() && canonicalJID(p.PhoneNumber) == selfJID))) ||
			(selfLID != "" && pj == selfLID)
		if isSelf {
			if p.IsAdmin || p.IsSuperAdmin {
				selfIsAdmin = true
			}
			if name == "" {
				if push := m.SelfPushName(); push != "" {
					name = push + " (You)"
				} else {
					name = "You"
				}
			} else {
				name += " (You)"
			}
		}
		if name == "" {
			if phone != "" {
				name = phone
			} else {
				name = pj
			}
		}

		participants = append(participants, GroupParticipantInfo{
			JID:          pj,
			Name:         name,
			Phone:        phone,
			IsAdmin:      p.IsAdmin,
			IsSuperAdmin: p.IsSuperAdmin,
		})
	}

	// Sort owners first, then admins, then alphabetically.
	sort.Slice(participants, func(i, j int) bool {
		if participants[i].IsSuperAdmin != participants[j].IsSuperAdmin {
			return participants[i].IsSuperAdmin
		}
		if participants[i].IsAdmin != participants[j].IsAdmin {
			return participants[i].IsAdmin
		}
		return strings.ToLower(participants[i].Name) < strings.ToLower(participants[j].Name)
	})

	count := info.ParticipantCount
	if count == 0 {
		count = len(participants)
	}

	return &GroupInfo{
		JID:              canonicalJID(info.JID),
		Name:             info.Name,
		Topic:            info.Topic,
		CreatedAt:        info.GroupCreated.Unix(),
		ParticipantCount: count,
		Participants:     participants,
		IsLocked:         info.IsLocked,
		SelfIsAdmin:      selfIsAdmin,
		CanEditInfo:      !info.IsLocked || selfIsAdmin,
	}, nil
}

// UpdateGroupName updates a group's subject on WhatsApp and in the local cache.
func (m *Manager) UpdateGroupName(ctx context.Context, chatID, name string) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil || jid.Server != types.GroupServer {
		return errors.New("invalid group jid")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("group name cannot be empty")
	}
	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := cli.SetGroupName(opCtx, jid, name); err != nil {
		return fmt.Errorf("update group name: %w", err)
	}
	canon := canonicalJID(jid)
	if m.cache != nil {
		if err := m.cache.UpdateChatName(opCtx, canon, name); err != nil {
			log.Printf("wa: update cached group name failed: %v", err)
		}
	}
	if m.cb.OnChatUpdate != nil {
		m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: canon})
	}
	return nil
}

// UpdateGroupTopic updates a group's description on WhatsApp.
func (m *Manager) UpdateGroupTopic(ctx context.Context, chatID, topic string) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil || jid.Server != types.GroupServer {
		return errors.New("invalid group jid")
	}
	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := cli.SetGroupTopic(opCtx, jid, "", "", strings.TrimSpace(topic)); err != nil {
		return fmt.Errorf("update group description: %w", err)
	}
	return nil
}

// UpdateGroupPhoto sets (or removes when jpegBytes is nil) a group's icon on WhatsApp.
func (m *Manager) UpdateGroupPhoto(ctx context.Context, chatID string, jpegBytes []byte) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil || jid.Server != types.GroupServer {
		return errors.New("invalid group jid")
	}
	opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := cli.SetGroupPhoto(opCtx, jid, jpegBytes); err != nil {
		return fmt.Errorf("update group photo: %w", err)
	}
	if m.cb.OnChatUpdate != nil {
		m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: canonicalJID(jid)})
	}
	return nil
}

// ResolveMessageNames fills display names for senders, quoted authors and mentions.
func (m *Manager) ResolveMessageNames(ctx context.Context, msgs []store.Message) {
	if len(msgs) == 0 {
		return
	}
	resolved := make(map[string]string)
	resolve := func(digits string) string {
		if name, ok := resolved[digits]; ok {
			return name
		}
		name := m.resolveMentionDigits(ctx, digits)
		resolved[digits] = name
		return name
	}
	senderName := func(jid string) string {
		parsed, err := types.ParseJID(jid)
		if err != nil || (parsed.Server != types.DefaultUserServer && parsed.Server != types.HiddenUserServer) {
			return ""
		}
		return resolve(parsed.User)
	}
	for i := range msgs {
		if msgs[i].SenderName == "" && !msgs[i].FromMe {
			msgs[i].SenderName = senderName(msgs[i].SenderJID)
		}
		if msgs[i].ReplyToSender != "" {
			msgs[i].ReplyToSenderName = senderName(msgs[i].ReplyToSender)
		}
		var matches [][]string
		if strings.Contains(msgs[i].Body, "@") {
			matches = append(matches, mentionTokenRe.FindAllStringSubmatch(msgs[i].Body, -1)...)
		}
		if strings.Contains(msgs[i].ReplyToPreview, "@") {
			matches = append(matches, mentionTokenRe.FindAllStringSubmatch(msgs[i].ReplyToPreview, -1)...)
		}
		if len(matches) == 0 {
			continue
		}
		for _, match := range matches {
			digits := match[1]
			name := resolve(digits)
			if name != "" {
				if msgs[i].Mentions == nil {
					msgs[i].Mentions = make(map[string]string)
				}
				msgs[i].Mentions[digits] = name
			}
		}
	}
}

// ResolvePhoneNumber returns a formatted "+<digits>" phone number for a direct chat JID,
// resolving @lid JIDs via whatsmeow's LID store when available. Returns "" for groups or
// unresolved LIDs so raw internal LIDs are never displayed as fake phone numbers.
func (m *Manager) ResolvePhoneNumber(ctx context.Context, jid string) string {
	parsed, err := types.ParseJID(jid)
	if err != nil || parsed.User == "" {
		return ""
	}
	if parsed.Server == types.DefaultUserServer {
		return "+" + parsed.User
	}
	if parsed.Server != types.HiddenUserServer {
		return ""
	}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || cli.Store == nil {
		return ""
	}
	if !cli.Store.LID.IsEmpty() && cli.Store.LID.User == parsed.User && cli.Store.ID != nil && cli.Store.ID.User != "" {
		return "+" + cli.Store.ID.User
	}
	if cli.Store.LIDs != nil {
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, parsed); err == nil && !pn.IsEmpty() && pn.User != "" {
			return "+" + pn.User
		}
	}
	return ""
}

// ResolveMentionText replaces @<digits> tokens in a short preview string with resolved display names.
func (m *Manager) ResolveMentionText(ctx context.Context, text string) string {
	if !strings.Contains(text, "@") {
		return text
	}
	return mentionTokenRe.ReplaceAllStringFunc(text, func(token string) string {
		digits := token[1:]
		if name := m.resolveMentionDigits(ctx, digits); name != "" {
			return "@" + name
		}
		return token
	})
}

// ResolveJIDName resolves a JID's best display name using local overrides, contacts, and LID->PN mappings.
func (m *Manager) ResolveJIDName(ctx context.Context, jid string) string {
	if m.cache != nil && jid != "" {
		if name, err := m.cache.ResolveDisplayName(ctx, jid); err == nil && name != "" {
			return name
		}
	}
	digits := jid
	if at := strings.IndexByte(jid, '@'); at > 0 {
		digits = jid[:at]
	}
	if name := m.resolveMentionDigits(ctx, digits); name != "" {
		return name
	}
	return jid
}

func (m *Manager) resolveMentionDigits(ctx context.Context, digits string) string {
	if digits == "" {
		return ""
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()

	// 1. Check if digits match our own phone JID or LID.
	if cli != nil && cli.Store != nil {
		isSelf := false
		if cli.Store.ID != nil && cli.Store.ID.User == digits {
			isSelf = true
		}
		if !cli.Store.LID.IsEmpty() && cli.Store.LID.User == digits {
			isSelf = true
		}
		if isSelf {
			if push := strings.TrimSpace(cli.Store.PushName); push != "" {
				return push
			}
			return "You"
		}
	}

	// 2. Check local cache (local_overrides -> contacts -> chats) for both @lid and @s.whatsapp.net.
	lidStr := digits + "@" + types.HiddenUserServer
	pnStr := digits + "@" + types.DefaultUserServer
	if m.cache != nil {
		if name, err := m.cache.ResolveDisplayName(ctx, lidStr); err == nil && name != "" {
			return name
		}
		if name, err := m.cache.ResolveDisplayName(ctx, pnStr); err == nil && name != "" {
			return name
		}
	}

	// 3. Resolve LID -> PN via whatsmeow's LID store, then look up name in cache or session contacts.
	if cli != nil && cli.Store != nil {
		if cli.Store.LIDs != nil {
			lidJID := types.NewJID(digits, types.HiddenUserServer)
			if pn, err := cli.Store.LIDs.GetPNForLID(ctx, lidJID); err == nil && !pn.IsEmpty() {
				pnCanon := canonicalJID(pn)
				if m.cache != nil {
					if name, err := m.cache.ResolveDisplayName(ctx, pnCanon); err == nil && name != "" {
						return name
					}
				}
				if cli.Store.Contacts != nil {
					if info, err := cli.Store.Contacts.GetContact(ctx, pn.ToNonAD()); err == nil && info.Found {
						if name := bestContactInfoName(info); name != "" {
							return name
						}
					}
				}
				if pn.User != "" {
					return "+" + pn.User
				}
			}
		}
		if cli.Store.Contacts != nil {
			pnJID := types.NewJID(digits, types.DefaultUserServer)
			if info, err := cli.Store.Contacts.GetContact(ctx, pnJID); err == nil && info.Found {
				if name := bestContactInfoName(info); name != "" {
					return name
				}
			}
		}
	}

	return ""
}

func bestContactInfoName(info types.ContactInfo) string {
	if s := strings.TrimSpace(info.FullName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.FirstName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.BusinessName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.PushName); s != "" {
		return s
	}
	return ""
}

// SendReaction sends (or removes when emoji == "") a reaction on targetMessageID and persists it locally.
func (m *Manager) SendReaction(ctx context.Context, chatID, targetMsgID, targetSenderJID, emoji string) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return errors.New("not connected to WhatsApp")
	}

	chatJID, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}
	var senderJID types.JID
	if targetSenderJID != "" {
		if parsed, err := types.ParseJID(targetSenderJID); err == nil {
			senderJID = parsed
		}
	}

	rxnMsg := cli.BuildReaction(chatJID, senderJID, types.MessageID(targetMsgID), emoji)
	resp, err := cli.SendMessage(ctx, chatJID, rxnMsg)
	if err != nil {
		return fmt.Errorf("send reaction: %w", err)
	}

	selfJID := canonicalJID(*cli.Store.ID)
	canonChat := canonicalJID(chatJID)
	if m.cache != nil {
		var ts int64
		if strings.TrimSpace(emoji) != "" {
			ts = resp.Timestamp.Unix()
			if ts <= 0 {
				ts = time.Now().Unix()
			}
		}
		if err := m.cache.UpsertReaction(ctx, canonChat, targetMsgID, selfJID, emoji, ts); err != nil {
			log.Printf("wa: persist sent reaction failed: %v", err)
		}
	}
	if m.cb.OnReaction != nil {
		m.cb.OnReaction(ReactionEvent{
			ChatID:    canonChat,
			MessageID: targetMsgID,
			SenderJID: selfJID,
			Emoji:     emoji,
		})
	}
	return nil
}

// DeleteMessage deletes a message locally ("delete for me") or revokes it for everyone.
func (m *Manager) DeleteMessage(ctx context.Context, chatID, messageID string, forEveryone bool) error {
	if m.cache == nil {
		return errors.New("cache unavailable")
	}
	if !forEveryone {
		if err := m.cache.DeleteMessageForMe(ctx, chatID, messageID); err != nil {
			return err
		}
		if m.cb.OnMessage != nil {
			m.cb.OnMessage(MessageEvent{ChatID: chatID, MessageID: messageID})
		}
		return nil
	}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}

	chatJID, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}
	targetSender := types.EmptyJID
	if target, gErr := m.cache.GetMessage(ctx, chatID, messageID); gErr == nil && target != nil && !target.FromMe && target.SenderJID != "" {
		if parsed, pErr := types.ParseJID(target.SenderJID); pErr == nil {
			targetSender = parsed
		}
	}
	revokeMsg := cli.BuildRevoke(chatJID, targetSender, types.MessageID(messageID))
	if _, err := cli.SendMessage(ctx, chatJID, revokeMsg); err != nil {
		return fmt.Errorf("revoke message: %w", err)
	}
	if err := m.cache.MarkMessageDeleted(ctx, canonicalJID(chatJID), messageID); err != nil {
		log.Printf("wa: mark revoked message deleted failed: %v", err)
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: canonicalJID(chatJID), MessageID: messageID})
	}
	return nil
}

// SetChatPin pins or unpins a chat via WhatsApp app state and updates local cache.
func (m *Manager) SetChatPin(ctx context.Context, chatID string, pinned bool) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}

	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	patch := appstate.BuildPin(jid.ToNonAD(), pinned)
	if err := sendAppStateWithSync(opCtx, cli, patch); err != nil {
		log.Printf("wa: send pin state failed (chat=%s): %v", chatID, err)
		return fmt.Errorf("pin chat: %w", err)
	}
	var pinTS int64
	if pinned {
		pinTS = time.Now().Unix()
	}
	m.applyChatPinCache(opCtx, cli, jid, pinTS, true)
	return nil
}

// SetChatArchive archives or unarchives a chat via WhatsApp app state and updates local cache.
func (m *Manager) SetChatArchive(ctx context.Context, chatID string, archived bool) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}

	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	patch := appstate.BuildArchive(jid.ToNonAD(), archived, time.Time{}, nil)
	if err := sendAppStateWithSync(opCtx, cli, patch); err != nil {
		log.Printf("wa: send archive state failed (chat=%s): %v", chatID, err)
		return fmt.Errorf("archive chat: %w", err)
	}
	m.applyChatArchiveCache(opCtx, cli, jid, archived, true)
	return nil
}

// SetChatMute mutes (durationSec == 0 means forever) or unmutes a chat via WhatsApp app state.
func (m *Manager) SetChatMute(ctx context.Context, chatID string, mute bool, durationSec int64) error {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return errors.New("not connected to WhatsApp")
	}
	jid, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("invalid chat jid: %w", err)
	}

	opCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	dur := time.Duration(durationSec) * time.Second
	patch := appstate.BuildMute(jid.ToNonAD(), mute, dur)
	if err := sendAppStateWithSync(opCtx, cli, patch); err != nil {
		log.Printf("wa: send mute state failed (chat=%s): %v", chatID, err)
		return fmt.Errorf("mute chat: %w", err)
	}
	var muteUntil int64
	if mute {
		if durationSec <= 0 {
			muteUntil = -1
		} else {
			muteUntil = time.Now().Unix() + durationSec
		}
	}
	m.applyChatMuteCache(opCtx, cli, jid, muteUntil, true)
	return nil
}

func sendAppStateWithSync(ctx context.Context, cli *whatsmeow.Client, patch appstate.PatchInfo) error {
	// Sync incremental patches first so local version/hash matches server.
	if err := cli.FetchAppState(ctx, patch.Type, false, false); err != nil {
		log.Printf("wa: pre-send fetch appstate %s: %v", patch.Type, err)
	}
	if err := cli.SendAppState(ctx, patch); err != nil {
		// Retry once after an explicit incremental fetch in case another device raced us.
		if fetchErr := cli.FetchAppState(ctx, patch.Type, false, false); fetchErr == nil {
			if retryErr := cli.SendAppState(ctx, patch); retryErr == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

func alternateChatJID(ctx context.Context, cli *whatsmeow.Client, jid types.JID) types.JID {
	if cli == nil || cli.Store == nil || cli.Store.LIDs == nil {
		return types.EmptyJID
	}
	switch jid.Server {
	case types.HiddenUserServer:
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	case types.DefaultUserServer:
		if lid, err := cli.Store.LIDs.GetLIDForPN(ctx, jid); err == nil && !lid.IsEmpty() {
			return lid.ToNonAD()
		}
	}
	return types.EmptyJID
}

func (m *Manager) chatIDCandidates(ctx context.Context, cli *whatsmeow.Client, jid types.JID) []string {
	primary := canonicalJID(jid)
	if primary == "" {
		return nil
	}
	ids := []string{primary}
	if alt := alternateChatJID(ctx, cli, jid); !alt.IsEmpty() {
		if altID := canonicalJID(alt); altID != "" && altID != primary {
			ids = append(ids, altID)
		}
	}
	return ids
}

func (m *Manager) applyChatPinCache(ctx context.Context, cli *whatsmeow.Client, jid types.JID, pinTS int64, emit bool) {
	if m.cache == nil {
		return
	}
	for _, id := range m.chatIDCandidates(ctx, cli, jid) {
		if err := m.cache.SetChatPinned(ctx, id, pinTS); err != nil {
			log.Printf("wa: set chat pinned cache (%s): %v", id, err)
			continue
		}
		if emit && m.cb.OnChatUpdate != nil {
			m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: id})
		}
	}
}

func (m *Manager) applyChatArchiveCache(ctx context.Context, cli *whatsmeow.Client, jid types.JID, archived bool, emit bool) {
	if m.cache == nil {
		return
	}
	for _, id := range m.chatIDCandidates(ctx, cli, jid) {
		if err := m.cache.SetChatArchived(ctx, id, archived); err != nil {
			log.Printf("wa: set chat archived cache (%s): %v", id, err)
			continue
		}
		if emit && m.cb.OnChatUpdate != nil {
			m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: id})
		}
	}
}

func (m *Manager) applyChatMuteCache(ctx context.Context, cli *whatsmeow.Client, jid types.JID, muteUntil int64, emit bool) {
	if m.cache == nil {
		return
	}
	for _, id := range m.chatIDCandidates(ctx, cli, jid) {
		if err := m.cache.SetChatMuted(ctx, id, muteUntil); err != nil {
			log.Printf("wa: set chat muted cache (%s): %v", id, err)
			continue
		}
		if emit && m.cb.OnChatUpdate != nil {
			m.cb.OnChatUpdate(ChatUpdateEvent{ChatID: id})
		}
	}
}

// syncChatSettingsFromStore fetches incremental appstate updates for regular_low/regular_high
// (when fetchRemote is true) and mirrors whatsmeow's ChatSettings into our local cache DB.
func (m *Manager) syncChatSettingsFromStore(cli *whatsmeow.Client, fetchRemote bool) {
	if cli == nil || cli.Store == nil || cli.Store.ChatSettings == nil || m.cache == nil {
		return
	}
	m.chatSettingsSyncMu.Lock()
	defer m.chatSettingsSyncMu.Unlock()
	session, done, err := m.beginWork(context.Background(), cli)
	if err != nil {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(session, 25*time.Second)
	defer cancel()

	if fetchRemote && cli.IsConnected() {
		for _, name := range []appstate.WAPatchName{appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh} {
			if err := cli.FetchAppState(ctx, name, false, false); err != nil {
				log.Printf("wa: fetch appstate %s: %v", name, err)
			}
		}
	}

	chatIDs, err := m.cache.ListAllChatIDs(ctx)
	if err != nil {
		log.Printf("wa: list chats for settings sync: %v", err)
		return
	}

	changed := false
	now := time.Now().Unix()
	for _, chatID := range chatIDs {
		jid, err := types.ParseJID(chatID)
		if err != nil {
			continue
		}
		cs, err := cli.Store.ChatSettings.GetChatSettings(ctx, jid)
		if err != nil || !cs.Found {
			if alt := alternateChatJID(ctx, cli, jid); !alt.IsEmpty() {
				cs, err = cli.Store.ChatSettings.GetChatSettings(ctx, alt)
			}
		}
		if err != nil || !cs.Found {
			continue
		}

		var muteUntil int64
		if !cs.MutedUntil.IsZero() {
			if cs.MutedUntil.Equal(waStore.MutedForever) || cs.MutedUntil.Unix() < 0 {
				muteUntil = -1
			} else if u := cs.MutedUntil.Unix(); u > now {
				muteUntil = u
			}
		}
		existing, getErr := m.cache.GetChat(ctx, chatID)
		if existing == nil || existing.MuteUntil != muteUntil {
			if err := m.cache.SetChatMuted(ctx, chatID, muteUntil); err == nil {
				changed = true
			} else {
				log.Printf("wa: sync chat mute (%s): %v", chatID, err)
			}
		}
		if existing == nil || existing.Archived != cs.Archived {
			if err := m.cache.SetChatArchived(ctx, chatID, cs.Archived); err == nil {
				changed = true
			} else {
				log.Printf("wa: sync chat archive (%s): %v", chatID, err)
			}
		}
		if cs.Pinned {
			// Preserve existing pinned timestamp if already pinned so sort order stays stable.
			if getErr != nil || existing == nil || existing.Pinned == 0 {
				if err := m.cache.SetChatPinned(ctx, chatID, now); err == nil {
					changed = true
				} else {
					log.Printf("wa: sync chat pin (%s): %v", chatID, err)
				}
			}
		} else if existing != nil && existing.Pinned != 0 {
			if err := m.cache.SetChatPinned(ctx, chatID, 0); err == nil {
				changed = true
			} else {
				log.Printf("wa: sync chat unpin (%s): %v", chatID, err)
			}
		}
	}

	if changed && m.cb.OnSync != nil {
		m.cb.OnSync(SyncEvent{SyncType: "chat_settings"})
	}
}

func (m *Manager) handleReactionMessage(ctx context.Context, evt *events.Message, rxn *waE2E.ReactionMessage) {
	if m.cache == nil || rxn == nil || rxn.GetKey() == nil {
		return
	}
	targetID := rxn.GetKey().GetID()
	if targetID == "" {
		return
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	altChat := evt.Info.SenderAlt
	if evt.Info.IsFromMe {
		altChat = evt.Info.RecipientAlt
	}
	chatID := canonicalJID(evt.Info.Chat)
	for _, cand := range m.chatIDCandidatesWithAlt(ctx, cli, evt.Info.Chat, altChat) {
		if msg, gErr := m.cache.GetMessage(ctx, cand, targetID); gErr == nil && msg != nil {
			if msg.Deleted {
				return
			}
			chatID = cand
			break
		}
	}
	senderJID := canonicalJID(evt.Info.Sender)
	if evt.Info.IsFromMe {
		if self := m.SelfJID(); self != "" {
			senderJID = self
		}
	} else if !evt.Info.SenderAlt.IsEmpty() && evt.Info.SenderAlt.Server == types.DefaultUserServer {
		senderJID = canonicalJID(evt.Info.SenderAlt)
	}
	emoji := rxn.GetText()
	ts := evt.Info.Timestamp.Unix()
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	if err := m.cache.UpsertReaction(ctx, chatID, targetID, senderJID, emoji, ts); err != nil {
		log.Printf("wa: persist incoming reaction failed: %v", err)
		return
	}
	if m.cb.OnReaction != nil {
		m.cb.OnReaction(ReactionEvent{
			ChatID:    chatID,
			MessageID: targetID,
			SenderJID: senderJID,
			Emoji:     emoji,
		})
	}
}

func (m *Manager) handleRevokeMessage(ctx context.Context, evt *events.Message, protoMsg *waE2E.ProtocolMessage) {
	if m.cache == nil || protoMsg == nil || protoMsg.GetKey() == nil {
		return
	}
	targetID := protoMsg.GetKey().GetID()
	if targetID == "" {
		return
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	altChat := evt.Info.SenderAlt
	if evt.Info.IsFromMe {
		altChat = evt.Info.RecipientAlt
	}
	for _, chatID := range m.chatIDCandidatesWithAlt(ctx, cli, evt.Info.Chat, altChat) {
		target, err := m.cache.GetMessage(ctx, chatID, targetID)
		if err != nil {
			log.Printf("wa: load revoked message failed (chat=%s): %v", chatID, err)
			continue
		}
		if target == nil {
			continue
		}
		if evt.Info.IsFromMe || m.sentByAuthor(ctx, cli, evt, target) {
			m.applyRevoke(ctx, chatID, targetID)
			continue
		}
		if evt.Info.Chat.Server != types.GroupServer {
			continue
		}
		// Group admins may delete other members' messages. The lookup can hit the network.
		m.mu.Lock()
		if m.closed || m.client != cli {
			m.mu.Unlock()
			return
		}
		m.jobs.Add(1)
		m.mu.Unlock()
		go func() {
			defer m.jobs.Done()
			lookupCtx, cancel := context.WithTimeout(m.getSessionCtx(), groupLookupTimeout)
			defer cancel()
			admin, err := m.isGroupAdmin(lookupCtx, cli, evt)
			if err != nil {
				log.Printf("wa: ignored unverified revoke (chat=%s): %v", chatID, err)
			} else if admin {
				m.applyRevoke(lookupCtx, chatID, targetID)
			}
		}()
	}
}

func (m *Manager) applyRevoke(ctx context.Context, chatID, targetID string) {
	if err := m.cache.MarkMessageDeleted(ctx, chatID, targetID); err != nil {
		log.Printf("wa: mark incoming revoke failed (chat=%s): %v", chatID, err)
		return
	}
	if m.cb.OnMessage != nil {
		m.cb.OnMessage(MessageEvent{ChatID: chatID, MessageID: targetID})
	}
}

func (m *Manager) handleMuteEvent(evt *events.Mute) {
	if m.cache == nil || evt == nil || evt.Action == nil {
		return
	}
	var muteUntil int64
	if evt.Action.GetMuted() {
		raw := evt.Action.GetMuteEndTimestamp()
		if raw <= 0 {
			muteUntil = -1
		} else if raw > 1e11 {
			// WhatsApp MuteAction timestamps are in milliseconds.
			muteUntil = raw / 1000
		} else {
			muteUntil = raw
		}
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	m.applyChatMuteCache(context.Background(), cli, evt.JID, muteUntil, !evt.FromFullSync)
}

func (m *Manager) handleArchiveEvent(evt *events.Archive) {
	if m.cache == nil || evt == nil || evt.Action == nil {
		return
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	m.applyChatArchiveCache(context.Background(), cli, evt.JID, evt.Action.GetArchived(), !evt.FromFullSync)
}

func (m *Manager) handlePinEvent(evt *events.Pin) {
	if m.cache == nil || evt == nil || evt.Action == nil {
		return
	}
	var pinTS int64
	if evt.Action.GetPinned() {
		pinTS = evt.Timestamp.Unix()
		if pinTS <= 0 {
			pinTS = time.Now().Unix()
		}
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	m.applyChatPinCache(context.Background(), cli, evt.JID, pinTS, !evt.FromFullSync)
}

// ForwardMessage forwards a cached text or media message to every target chat and returns the
// chats it could not be sent to. The error is set only when nothing could be attempted.
func (m *Manager) ForwardMessage(ctx context.Context, fromChatID, messageID string, toChatIDs []string) ([]string, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	if len(toChatIDs) == 0 {
		return nil, errors.New("no target chats selected")
	}
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return nil, errors.New("not connected to WhatsApp")
	}

	ctx, done, err := m.beginWork(ctx, cli)
	if err != nil {
		return nil, err
	}
	defer done()
	src, err := m.cache.GetMessage(ctx, fromChatID, messageID)
	if err != nil {
		return nil, err
	}
	if src == nil || src.Deleted {
		return nil, errors.New("message not found or deleted")
	}

	fwdCtx := &waE2E.ContextInfo{
		IsForwarded:     proto.Bool(true),
		ForwardingScore: proto.Uint32(1),
	}

	if src.Type == "text" || src.Media == nil {
		text := strings.TrimSpace(src.Body)
		if text == "" {
			return nil, errors.New("cannot forward empty message")
		}
		selfJID := canonicalJID(*cli.Store.ID)

		return forwardEach(toChatIDs, func(targetID string) error {
			toJID, pErr := types.ParseJID(targetID)
			if pErr != nil {
				return fmt.Errorf("invalid target chat %q: %w", targetID, pErr)
			}
			msgID := string(cli.GenerateMessageID())
			canonChat := canonicalJID(toJID)
			now := m.nextOutgoingTS(ctx, canonChat)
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
			info, err := m.applyTimer(ctx, &localMsg, fwdCtx)
			if err != nil {
				return err
			}
			waMsg := m.buildOutgoingTextMessage(ctx, text, info, true)
			if err := m.cache.UpsertMessage(ctx, localMsg, nil, toJID.Server == types.GroupServer, truncatePreview(text)); err != nil {
				log.Printf("wa: persist forwarded message failed: %v", err)
			}
			if m.cb.OnMessage != nil {
				m.cb.OnMessage(MessageEvent{ChatID: canonChat, MessageID: msgID})
			}

			resp, sErr := cli.SendMessage(ctx, toJID, waMsg, whatsmeow.SendRequestExtra{ID: types.MessageID(msgID)})
			updCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if sErr != nil {
				_ = m.cache.UpdateMessageStatus(updCtx, canonChat, msgID, "failed", 0)
				cancel()
				if m.cb.OnReceipt != nil {
					m.cb.OnReceipt(ReceiptEvent{ChatID: canonChat, MessageIDs: []string{msgID}, Status: "failed"})
				}
				return fmt.Errorf("forward message: %w", sErr)
			}
			_ = m.cache.UpdateMessageStatus(updCtx, canonChat, msgID, "sent", resp.Timestamp.Unix())
			cancel()
			if m.cb.OnReceipt != nil {
				m.cb.OnReceipt(ReceiptEvent{ChatID: canonChat, MessageIDs: []string{msgID}, Status: "sent"})
			}
			return nil
		}), nil
	}

	if m.cb.EnsureDownloaded == nil {
		return nil, errors.New("media downloader unavailable")
	}
	localPath, err := m.cb.EnsureDownloaded(ctx, fromChatID, messageID)
	if err != nil {
		return nil, fmt.Errorf("download media to forward: %w", err)
	}
	origName := src.Media.FileName
	caption := src.Body
	if src.Type == "document" && caption == origName {
		caption = ""
	}
	kind := ""
	switch {
	case src.Type == "sticker":
		kind = "sticker"
	case src.Type == "audio" && src.Media.IsPTT:
		kind = "voice"
	}
	return forwardEach(toChatIDs, func(targetID string) error {
		_, err := m.sendFileWithContext(ctx, targetID, localPath, origName, caption, "", kind, fwdCtx)
		return err
	}), nil
}

// forwardEach sends to every target even when some fail, and returns the failed ones (never nil).
func forwardEach(targets []string, send func(string) error) []string {
	failed := []string{}
	for _, target := range targets {
		if err := send(target); err != nil {
			log.Printf("wa: forward failed (chat=%s): %v", target, err)
			failed = append(failed, target)
		}
	}
	return failed
}

// ContactInfo holds rich profile details for the Contact Info drawer.
type ContactInfo struct {
	JID             string       `json:"jid"`
	DisplayName     string       `json:"displayName"`
	CustomName      string       `json:"customName,omitempty"`
	PushName        string       `json:"pushName,omitempty"`
	Phone           string       `json:"phone,omitempty"`
	About           string       `json:"about,omitempty"`
	VerifiedName    string       `json:"verifiedName,omitempty"`
	HasCustomAvatar bool         `json:"hasCustomAvatar,omitempty"`
	IsMuted         bool         `json:"isMuted,omitempty"`
	MuteUntil       int64        `json:"muteUntil,omitempty"`
	Pinned          int64        `json:"pinned,omitempty"`
	Archived        bool         `json:"archived,omitempty"`
	CommonGroups    []store.Chat `json:"commonGroups"`
}

// GetContactInfo returns profile, About bio, chat state, and common groups for a 1:1 chat.
func (m *Manager) GetContactInfo(ctx context.Context, chatID string) (*ContactInfo, error) {
	if m.cache == nil {
		return nil, errors.New("cache unavailable")
	}
	ch, err := m.cache.GetChat(ctx, chatID)
	if err != nil {
		return nil, err
	}
	ct, _ := m.cache.GetContact(ctx, chatID)

	info := &ContactInfo{
		JID:          chatID,
		DisplayName:  chatID,
		Phone:        m.ResolvePhoneNumber(ctx, chatID),
		CommonGroups: []store.Chat{},
	}
	if ch != nil {
		info.DisplayName = ch.Name
		info.CustomName = ch.CustomName
		info.HasCustomAvatar = ch.HasCustomAvatar
		info.MuteUntil = ch.MuteUntil
		info.IsMuted = ch.MuteUntil == -1 || ch.MuteUntil > time.Now().Unix()
		info.Pinned = ch.Pinned
		info.Archived = ch.Archived
	}
	if ct != nil {
		info.PushName = ct.PushName
	}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return info, nil
	}

	parsed, pErr := types.ParseJID(chatID)
	if pErr != nil {
		return info, nil
	}
	candidates := m.chatIDCandidates(ctx, cli, parsed)
	candSet := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		candSet[c] = true
	}

	queryJID := parsed
	if parsed.Server == types.HiddenUserServer {
		if pn := alternateChatJID(ctx, cli, parsed); !pn.IsEmpty() && pn.Server == types.DefaultUserServer {
			queryJID = pn
		}
	}
	uCtx, uCancel := context.WithTimeout(ctx, 6*time.Second)
	if users, uErr := cli.GetUserInfo(uCtx, []types.JID{queryJID}); uErr == nil {
		ui, ok := users[queryJID]
		if !ok && queryJID != parsed {
			ui, ok = users[parsed]
		}
		if ok {
			info.About = strings.TrimSpace(ui.Status)
			if ui.VerifiedName != nil && ui.VerifiedName.Details != nil {
				info.VerifiedName = ui.VerifiedName.Details.GetVerifiedName()
			}
		}
	}
	uCancel()

	gCtx, gCancel := context.WithTimeout(ctx, 6*time.Second)
	if groups, gErr := cli.GetJoinedGroups(gCtx); gErr == nil {
		for _, g := range groups {
			if g == nil {
				continue
			}
			matched := false
			for _, p := range g.Participants {
				if candSet[canonicalJID(p.JID)] || candSet[canonicalJID(p.PhoneNumber)] || candSet[canonicalJID(p.LID)] {
					matched = true
					break
				}
			}
			if matched {
				gid := canonicalJID(g.JID)
				name := g.Name
				if gChat, gcErr := m.cache.GetChat(ctx, gid); gcErr == nil && gChat != nil {
					if gChat.Name != "" {
						name = gChat.Name
					}
					info.CommonGroups = append(info.CommonGroups, *gChat)
				} else {
					info.CommonGroups = append(info.CommonGroups, store.Chat{
						ID:      gid,
						Name:    name,
						IsGroup: true,
					})
				}
			}
		}
	}
	gCancel()

	return info, nil
}
