package wa

import (
	"context"
	"log"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-desktop/internal/store"
)

func (m *Manager) handlePushName(evt *events.PushName) {
	if m.cache == nil || shouldIgnoreChat(evt.JID) || evt.NewPushName == "" {
		return
	}
	jid := canonicalJID(evt.JID)
	if err := m.cache.UpdatePushName(context.Background(), jid, evt.NewPushName); err != nil {
		log.Printf("wa: update push name failed: %v", err)
		return
	}
	if m.cb.OnContact != nil {
		m.cb.OnContact(ContactEvent{JID: jid})
	}
}

func (m *Manager) handleContact(evt *events.Contact) {
	if m.cache == nil || shouldIgnoreChat(evt.JID) || evt.Action == nil {
		return
	}
	// Full app-state syncs emit one event per contact (hundreds/thousands at once).
	// Skip individual full-sync events; AppStateSyncComplete runs one batched syncContactsFromStore.
	if evt.FromFullSync {
		return
	}
	fullName := evt.Action.GetFullName()
	if fullName == "" {
		fullName = evt.Action.GetFirstName()
	}
	if fullName == "" {
		return
	}
	jid := canonicalJID(evt.JID)
	contacts := []store.Contact{{JID: jid, FullName: fullName}}

	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli != nil && cli.Store != nil && cli.Store.LIDs != nil {
		if lid, err := cli.Store.LIDs.GetLIDForPN(context.Background(), evt.JID); err == nil && !lid.IsEmpty() {
			contacts = append(contacts, store.Contact{JID: canonicalJID(lid), FullName: fullName})
		}
	}

	if err := m.cache.UpsertContacts(context.Background(), contacts); err != nil {
		log.Printf("wa: update contact failed: %v", err)
		return
	}
	if m.cb.OnContact != nil {
		m.cb.OnContact(ContactEvent{JID: jid})
	}
}

func (m *Manager) syncContactsFromStore(cli *whatsmeow.Client) {
	if m.cache == nil || cli == nil || cli.Store == nil || cli.Store.Contacts == nil {
		return
	}
	ctx := context.Background()
	all, err := cli.Store.Contacts.GetAllContacts(ctx)
	if err != nil {
		log.Printf("wa: load contacts from session store failed: %v", err)
		return
	}
	if len(all) == 0 {
		return
	}

	pns := make([]types.JID, 0, len(all))
	for jid := range all {
		if jid.Server == types.DefaultUserServer {
			pns = append(pns, jid)
		}
	}
	var pnToLID map[types.JID]types.JID
	if cli.Store.LIDs != nil && len(pns) > 0 {
		if mapped, err := cli.Store.LIDs.GetManyLIDsForPNs(ctx, pns); err == nil {
			pnToLID = mapped
		}
	}

	contacts := make([]store.Contact, 0, len(all)+len(pnToLID))
	for jid, info := range all {
		if shouldIgnoreChat(jid) {
			continue
		}
		fullName := info.FullName
		if fullName == "" {
			fullName = info.FirstName
		}
		if fullName == "" {
			fullName = info.BusinessName
		}
		if fullName == "" && info.PushName == "" {
			continue
		}
		contacts = append(contacts, store.Contact{
			JID:      canonicalJID(jid),
			FullName: fullName,
			PushName: info.PushName,
		})
		if lid, ok := pnToLID[jid]; ok && !lid.IsEmpty() {
			contacts = append(contacts, store.Contact{
				JID:      canonicalJID(lid),
				FullName: fullName,
				PushName: info.PushName,
			})
		}
	}

	if err := m.cache.UpsertContacts(ctx, contacts); err != nil {
		log.Printf("wa: sync contacts to cache failed: %v", err)
		return
	}
	if len(contacts) > 0 && m.cb.OnContact != nil {
		m.cb.OnContact(ContactEvent{JID: "*"})
	}
}
