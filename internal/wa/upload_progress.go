package wa

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"

	"go.mau.fi/whatsmeow"
)

type progressKey struct{}
type progressTransport struct{ http.RoundTripper }
type progressBody struct {
	io.ReadCloser
	read, total int64
	report      func(int64, int64)
}

func (b *progressBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.read += int64(n)
		b.report(b.read, b.total)
	}
	return n, err
}

func (t progressTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if report, ok := req.Context().Value(progressKey{}).(func(int64, int64)); ok && report != nil && req.Method == http.MethodPost && req.ContentLength > 0 {
		req = req.Clone(req.Context())
		req.Body = &progressBody{ReadCloser: req.Body, total: req.ContentLength, report: report}
	}
	return t.RoundTripper.RoundTrip(req)
}

type PreparedMedia struct {
	owner     string
	Upload    whatsmeow.UploadResponse
	MessageID string
	Video     VideoMeta
}

// PrepareMedia encrypts and uploads media without creating a chat message.
func (m *Manager) PrepareMedia(ctx context.Context, file *os.File, name string, report func(int64, int64)) (PreparedMedia, error) {
	m.mu.Lock()
	cli := m.client
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() || cli.Store == nil || cli.Store.ID == nil {
		return PreparedMedia{}, errors.New("not connected to WhatsApp")
	}
	owner := canonicalJID(*cli.Store.ID)
	ctx, done, err := m.beginWork(ctx, cli)
	if err != nil {
		return PreparedMedia{}, err
	}
	defer done()
	info, err := file.Stat()
	if err != nil {
		return PreparedMedia{}, err
	}
	const maxMediaSendBytes = 64 << 20
	if info.Size() <= 0 {
		return PreparedMedia{}, errors.New("cannot send empty file")
	}
	if info.Size() > maxMediaSendBytes {
		return PreparedMedia{}, errors.New("file exceeds 64 MB limit")
	}
	var prefix [512]byte
	n, err := file.ReadAt(prefix[:], 0)
	if err != nil && err != io.EOF {
		return PreparedMedia{}, err
	}
	_, kind := classifyMedia(detectMimeType(name, prefix[:n]))
	uploadCtx := ctx
	if report != nil {
		uploadCtx = context.WithValue(ctx, progressKey{}, report)
	}
	upload, err := cli.UploadReader(uploadCtx, file, nil, kind)
	return PreparedMedia{owner: owner, Upload: upload, MessageID: string(cli.GenerateMessageID())}, err
}
