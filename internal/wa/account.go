package wa

import (
	"context"
	"errors"
	"fmt"
	"log"

	"go.mau.fi/whatsmeow"
)

// PrepareCache runs before publishing the cache to the desktop bridge.
// Existing installations migrate their cache to the currently linked device.
func (m *Manager) PrepareCache(ctx context.Context) error {
	if m.cache == nil {
		return nil
	}
	owner, pending, err := m.cache.Account(ctx)
	if err != nil {
		return err
	}
	device, err := m.container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	id := ""
	if device.ID != nil {
		id = canonicalJID(*device.ID)
	}
	if pending {
		if device.ID != nil {
			if err = device.Delete(ctx); err != nil {
				return err
			}
		}
		id = ""
	}
	if pending || id == "" || (owner != "" && owner != id) {
		if err = m.clearAccount(ctx); err != nil {
			return err
		}
	}
	return m.cache.SetAccount(ctx, id, false)
}

func (m *Manager) clearAccount(ctx context.Context) error {
	// Finish old work before erasing rows. Keep the durable marker until both stores are clean.
	if m.cb.OnClearMedia != nil {
		if err := m.cb.OnClearMedia(); err != nil {
			return fmt.Errorf("clear media: %w", err)
		}
	}
	if m.cache == nil {
		return nil
	}
	if err := m.cache.Clear(ctx); err != nil {
		return fmt.Errorf("clear messages: %w", err)
	}
	return m.cache.SetAccount(ctx, "", false)
}

func (m *Manager) externalLogout(cli *whatsmeow.Client) {
	m.accountMu.Lock()
	defer m.accountMu.Unlock()
	m.mu.Lock()
	current := m.client == cli && !m.closed
	m.mu.Unlock()
	if current {
		if err := m.unlink(context.Background(), false); err != nil {
			log.Printf("wa: unlink: %v", err)
		} else {
			m.setStatus(Status{State: StateLoggedOut, Error: "Session was unlinked from your phone."})
		}
	}
}

func (m *Manager) unlink(ctx context.Context, remote bool) (err error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	cli := m.client
	m.client = nil
	if m.qrCancel != nil {
		m.qrCancel()
		m.qrCancel = nil
	}
	m.mu.Unlock()
	m.cleanupPending = true
	m.setStatus(Status{State: StateLoggedOut})
	m.setQR(QREvent{Event: "idle"})
	defer func() {
		if err != nil {
			m.setQR(QREvent{Event: "error", Error: "Account cleanup failed. Retry to finish signing out. " + err.Error()})
		}
	}()
	m.mu.Lock()
	if m.sessionCancel != nil {
		m.sessionCancel()
	}
	m.mu.Unlock()
	m.stopHistory()
	m.jobs.Wait()
	m.setStatus(Status{State: StateLoggedOut})
	m.resetSessionCtx()
	if m.cache != nil {
		if err = m.cache.SetAccount(ctx, "", true); err != nil {
			if cli != nil {
				cli.Disconnect()
			}
			return err
		}
	}
	if cli != nil {
		if remote {
			if e := cli.Logout(ctx); e != nil {
				log.Printf("wa: server unlink failed: %v", e)
			}
		}
		cli.Disconnect()
	}
	if m.container != nil {
		device, e := m.container.GetFirstDevice(ctx)
		if e != nil {
			return e
		}
		if device.ID != nil {
			if e = device.Delete(ctx); e != nil {
				return e
			}
		}
	}
	if err = m.clearAccount(ctx); err != nil {
		return err
	}
	m.cleanupPending = false
	return nil
}

// Unlink detaches the client under the same lock before waiting for writers.
func (m *Manager) beginWork(ctx context.Context, cli *whatsmeow.Client) (context.Context, func(), error) {
	m.mu.Lock()
	if cli == nil || m.client != cli || m.closed {
		m.mu.Unlock()
		return ctx, nil, errors.New("account changed")
	}
	session := m.sessionCtx
	m.jobs.Add(1)
	m.mu.Unlock()
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session, cancel)
	return child, func() { stop(); cancel(); m.jobs.Done() }, nil
}
