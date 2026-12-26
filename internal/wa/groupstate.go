package wa

import (
	"context"
	"errors"
	"log"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-desktop/internal/store"
)

const (
	groupMembersTTL      = 5 * time.Minute
	groupMembersErrorTTL = time.Minute
	groupLookupTimeout   = 20 * time.Second
)

type groupMembers struct {
	participants []types.GroupParticipant
	err          error
	expires      time.Time
}

// sentByAuthor reports whether evt comes from the person who wrote target. Message IDs are chosen
// by the sender, so an incoming event must never be trusted to change someone else's message.
func (m *Manager) sentByAuthor(ctx context.Context, cli *whatsmeow.Client, evt *events.Message, target *store.Message) bool {
	if target.FromMe || evt.Info.IsFromMe {
		return target.FromMe && evt.Info.IsFromMe
	}
	if evt.Info.Chat.Server != types.GroupServer {
		return true // Only one other person can write in a direct chat.
	}
	for _, id := range m.chatIDCandidatesWithAlt(ctx, cli, evt.Info.Sender, evt.Info.SenderAlt) {
		if id == target.SenderJID {
			return true
		}
	}
	return false
}

// groupParticipants returns a group's members, cached briefly so receipts don't spam the server.
func (m *Manager) groupParticipants(ctx context.Context, cli *whatsmeow.Client, chat types.JID) ([]types.GroupParticipant, error) {
	m.groupFetchMu.Lock()
	defer m.groupFetchMu.Unlock()

	m.mu.Lock()
	cached, ok := m.groupCache[chat]
	fetch := m.fetchGroupInfo
	m.mu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached.participants, cached.err
	}
	if fetch == nil {
		if cli == nil || !cli.IsConnected() {
			return nil, errors.New("not connected to WhatsApp")
		}
		fetch = cli.GetGroupInfo
	}

	entry := groupMembers{expires: time.Now().Add(groupMembersTTL)}
	info, err := fetch(ctx, chat)
	if err != nil {
		entry.err = err
		entry.expires = time.Now().Add(groupMembersErrorTTL)
	} else {
		entry.participants = info.Participants
	}
	m.mu.Lock()
	if m.groupCache == nil {
		m.groupCache = make(map[types.JID]groupMembers)
	}
	m.groupCache[chat] = entry
	m.mu.Unlock()
	return entry.participants, entry.err
}

func (m *Manager) forgetGroupParticipants(chat types.JID) {
	m.mu.Lock()
	delete(m.groupCache, chat)
	m.mu.Unlock()
}

func participantIDs(p types.GroupParticipant) []string {
	ids := make([]string, 0, 3)
	for _, jid := range []types.JID{p.JID, p.PhoneNumber, p.LID} {
		if id := canonicalJID(jid); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *Manager) isGroupAdmin(ctx context.Context, cli *whatsmeow.Client, evt *events.Message) (bool, error) {
	participants, err := m.groupParticipants(ctx, cli, evt.Info.Chat)
	if err != nil {
		return false, err
	}
	sender := make(map[string]bool)
	for _, id := range m.chatIDCandidatesWithAlt(ctx, cli, evt.Info.Sender, evt.Info.SenderAlt) {
		sender[id] = true
	}
	for _, p := range participants {
		if !p.IsAdmin && !p.IsSuperAdmin {
			continue
		}
		for _, id := range participantIDs(p) {
			if sender[id] {
				return true, nil
			}
		}
	}
	return false, nil
}

// queueGroupReceipts recomputes the ticks of our group messages off the event goroutine. Receipts
// arriving while a chat is being processed are merged into its next pass.
func (m *Manager) queueGroupReceipts(cli *whatsmeow.Client, chat types.JID, chatID string, ids []string) {
	m.mu.Lock()
	pending, running := m.groupReceipts[chatID]
	if !running {
		pending = make(map[string]struct{})
		if m.groupReceipts == nil {
			m.groupReceipts = make(map[string]map[string]struct{})
		}
		m.groupReceipts[chatID] = pending
	}
	for _, id := range ids {
		pending[id] = struct{}{}
	}
	if running {
		m.mu.Unlock()
		return
	}
	if m.closed || m.client != cli {
		delete(m.groupReceipts, chatID)
		m.mu.Unlock()
		return
	}
	m.jobs.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.jobs.Done()
		for {
			m.mu.Lock()
			batch := m.groupReceipts[chatID]
			if len(batch) == 0 {
				delete(m.groupReceipts, chatID)
				m.mu.Unlock()
				return
			}
			m.groupReceipts[chatID] = make(map[string]struct{})
			m.mu.Unlock()
			m.refreshGroupReceipts(cli, chat, chatID, batch)
		}
	}()
}

func (m *Manager) refreshGroupReceipts(cli *whatsmeow.Client, chat types.JID, chatID string, ids map[string]struct{}) {
	ctx, cancel := context.WithTimeout(m.getSessionCtx(), groupLookupTimeout)
	defer cancel()
	participants, err := m.groupParticipants(ctx, cli, chat)
	if err != nil {
		log.Printf("wa: group members for receipts unavailable (chat=%s): %v", chatID, err)
		return
	}
	self := map[string]bool{m.SelfJID(): true, m.SelfLID(): true}
	for id := range ids {
		info, err := m.cache.GetMessageInfo(ctx, chatID, id)
		if err != nil || info == nil || !info.FromMe {
			continue
		}
		status := groupReceiptStatus(participants, self, info.Receipts)
		if status == "" {
			continue
		}
		if err := m.cache.UpdateReceipts(ctx, chatID, []string{id}, status); err != nil {
			log.Printf("wa: update group receipts failed (chat=%s): %v", chatID, err)
			continue
		}
		if m.cb.OnReceipt != nil {
			m.cb.OnReceipt(ReceiptEvent{ChatID: chatID, MessageIDs: []string{id}, Status: status})
		}
	}
}

// groupReceiptStatus returns the status every other member has reached, or "" if some have none.
func groupReceiptStatus(participants []types.GroupParticipant, self map[string]bool, receipts []store.ReceiptDetail) string {
	statuses := []string{"", "delivered", "read", "played"}
	reached := make(map[string]int, len(receipts))
	for _, r := range receipts {
		switch {
		case r.PlayedAt > 0:
			reached[r.UserJID] = 3
		case r.ReadAt > 0:
			reached[r.UserJID] = 2
		case r.DeliveredAt > 0:
			reached[r.UserJID] = 1
		}
	}
	lowest, others := len(statuses)-1, 0
nextMember:
	for _, p := range participants {
		best := 0
		for _, id := range participantIDs(p) {
			if self[id] {
				continue nextMember
			}
			best = max(best, reached[id])
		}
		others++
		lowest = min(lowest, best)
	}
	if others == 0 {
		return ""
	}
	return statuses[lowest]
}
