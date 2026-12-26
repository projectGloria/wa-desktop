package wa

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
)

// RenderQRSVG encodes a WhatsApp pairing string into a compact, crisp SVG.
func RenderQRSVG(code string) (string, error) {
	qr, err := qrcode.New(code, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("encode qr: %w", err)
	}

	bitmap := qr.Bitmap()
	size := len(bitmap)
	if size == 0 {
		return "", fmt.Errorf("empty qr bitmap")
	}

	var b strings.Builder
	b.Grow(size * size * 2)
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, size, size)
	b.WriteString(`<rect width="100%" height="100%" fill="#ffffff"/>`)
	b.WriteString(`<path fill="#111b21" d="`)

	for y, row := range bitmap {
		x := 0
		for x < len(row) {
			if !row[x] {
				x++
				continue
			}
			start := x
			for x < len(row) && row[x] {
				x++
			}
			runLen := x - start
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start, y, runLen, runLen)
		}
	}

	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

// RequestNewQR starts (or restarts) the QR pairing flow when logged out.
func (m *Manager) RequestNewQR(ctx context.Context) error {
	m.accountMu.Lock()
	defer m.accountMu.Unlock()
	if m.cleanupPending {
		if err := m.unlink(ctx, false); err != nil {
			return err
		}
	}
	if m.SelfJID() != "" {
		return errors.New("already paired")
	}
	return m.requestQR(ctx)
}

func (m *Manager) requestQR(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("manager is closed")
	}
	if m.qrCancel != nil {
		m.qrCancel()
		m.qrCancel = nil
	}
	cli := m.client
	m.client = nil
	m.mu.Unlock()

	m.stopHistory()
	if cli != nil {
		cli.Disconnect()
	}

	if err := m.initClient(ctx); err != nil {
		return err
	}
	m.setStatus(Status{State: StateLoggedOut})
	return m.startQRFlow()
}

// beginQRSession cancels any previous pairing attempt and returns the context for a new one.
func (m *Manager) beginQRSession() (context.Context, context.CancelFunc, *whatsmeow.Client, error) {
	m.mu.Lock()
	if m.closed || m.client == nil {
		m.mu.Unlock()
		return nil, nil, nil, errors.New("manager is closed")
	}
	if m.qrCancel != nil {
		m.qrCancel()
	}
	// Read sessionCtx directly: getSessionCtx locks m.mu, which is already held here.
	parent := m.sessionCtx
	if parent == nil {
		parent = context.Background()
	}
	qrCtx, cancel := context.WithCancel(parent)
	m.qrCancel = cancel
	cli := m.client
	m.mu.Unlock()
	return qrCtx, cancel, cli, nil
}

func (m *Manager) startQRFlow() error {
	qrCtx, cancel, cli, err := m.beginQRSession()
	if err != nil {
		return err
	}

	qrChan, err := cli.GetQRChannel(qrCtx)
	if err != nil {
		cancel()
		if errors.Is(err, whatsmeow.ErrQRStoreContainsID) {
			m.setStatus(Status{State: StateConnecting})
			return cli.Connect()
		}
		m.setQR(QREvent{Event: "error", Error: err.Error()})
		return fmt.Errorf("get qr channel: %w", err)
	}

	if err := cli.Connect(); err != nil {
		cancel()
		m.setQR(QREvent{Event: "error", Error: err.Error()})
		return fmt.Errorf("connect for qr: %w", err)
	}

	go m.consumeQRChannel(qrCtx, qrChan)
	return nil
}

func (m *Manager) consumeQRChannel(ctx context.Context, qrChan <-chan whatsmeow.QRChannelItem) {
	for item := range qrChan {
		if ctx.Err() != nil {
			return
		}
		switch item.Event {
		case "code":
			svg, err := RenderQRSVG(item.Code)
			if err != nil {
				log.Printf("wa: render qr svg failed: %v", err)
				m.setQR(QREvent{Event: "error", Error: "Failed to render QR code."})
				continue
			}
			m.setQR(QREvent{
				Event:      "code",
				SVG:        svg,
				TimeoutSec: int(item.Timeout.Seconds()),
			})
		case whatsmeow.QRChannelSuccess.Event:
			m.setQR(QREvent{Event: "success"})
		case whatsmeow.QRChannelTimeout.Event:
			m.setQR(QREvent{Event: "timeout", Error: "QR code expired."})
		case "error":
			errMsg := "Pairing failed."
			if item.Error != nil {
				errMsg = item.Error.Error()
			}
			m.setQR(QREvent{Event: "error", Error: errMsg})
		default:
			m.setQR(QREvent{Event: "error", Error: fmt.Sprintf("Unexpected pairing state: %s", item.Event)})
		}
	}
}
