package main

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wa-desktop/internal/media"
	"wa-desktop/internal/wa"
)

// The prepare handler owns the temporary file until commit takes ownership.
// Cancellation and expiry signal the owner to release it.
type attachmentDraft struct {
	path, name, chat string
	upload           wa.PreparedMedia
	ready            chan struct{}
	ctx              context.Context
	cancel           context.CancelFunc
}

func (a *App) handleAttachment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/media/attachments/")
	if len(id) != 36 || strings.Contains(id, "/") {
		http.Error(w, "invalid attachment ID", 400)
		return
	}
	switch r.Method {
	case http.MethodPost:
		a.prepareAttachment(w, r, id)
	case http.MethodDelete:
		if value, ok := a.attachments.Load(id); ok {
			value.(*attachmentDraft).cancel()
		}
		w.WriteHeader(204)
	case http.MethodPut:
		var input struct {
			Caption     string
			Reply       string
			Width       uint32
			Height      uint32
			Duration    uint32
			GifPlayback bool
			Thumbnail   string
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
			http.Error(w, "invalid confirmation", 400)
			return
		}
		value, ok := a.attachments.Load(id)
		if !ok {
			http.Error(w, "Attachment expired. Select the file again.", 410)
			return
		}
		d := value.(*attachmentDraft)
		select {
		case <-d.ready:
		default:
			http.Error(w, "Upload is still in progress", 409)
			return
		}
		if !a.attachments.CompareAndDelete(id, d) {
			http.Error(w, "Attachment is no longer available", 410)
			return
		}
		defer os.Remove(d.path)
		defer d.cancel()
		if d.ctx.Err() != nil {
			http.Error(w, "Attachment canceled", 410)
			return
		}
		mgr, err := a.manager()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		upload := d.upload
		upload.Video = wa.VideoMeta{
			Width:       input.Width,
			Height:      input.Height,
			Duration:    input.Duration,
			GifPlayback: input.GifPlayback,
		}
		if input.Thumbnail != "" {
			if rawThumb, err := base64.StdEncoding.DecodeString(input.Thumbnail); err == nil && len(rawThumb) <= 256*1024 {
				upload.Video.Thumbnail = rawThumb
			}
		}
		msg, err := mgr.SendPreparedMedia(a.getCtx(), d.chat, d.path, d.name, input.Caption, input.Reply, upload)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(msg)
	default:
		w.WriteHeader(405)
	}
}

func (a *App) prepareAttachment(w http.ResponseWriter, r *http.Request, id string) {
	name := filepath.Base(r.URL.Query().Get("name"))
	chat := r.URL.Query().Get("chat")
	if name == "" || name == "." || name == ".." || name == "/" || name == `\` || chat == "" {
		http.Error(w, "Missing attachment name or chat", 400)
		return
	}
	mgr, err := a.manager()
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	ctx, cancel := context.WithCancel(a.getCtx())
	d := &attachmentDraft{name: name, chat: chat, ctx: ctx, cancel: cancel, ready: make(chan struct{})}
	if _, exists := a.attachments.LoadOrStore(id, d); exists {
		cancel()
		http.Error(w, "Duplicate upload", 409)
		return
	}
	stopRequest := context.AfterFunc(r.Context(), cancel)
	defer stopRequest()
	prepared := false
	defer func() {
		if !prepared {
			a.attachments.CompareAndDelete(id, d)
			cancel()
			if d.path != "" {
				os.Remove(d.path)
			}
		}
	}()
	file, err := os.CreateTemp("", "wa-preview-*")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.path = file.Name()
	defer file.Close()
	n, err := io.Copy(file, http.MaxBytesReader(w, r.Body, media.MaxUploadBytes))
	if err != nil || n == 0 {
		http.Error(w, "Could not read file (maximum 64 MB)", 400)
		return
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	last := -1
	d.upload, err = mgr.PrepareMedia(ctx, file, name, func(sent, total int64) {
		percent := int(sent * 100 / total)
		if percent != last {
			last = percent
			a.emit("wa:attachment-progress", map[string]any{"id": id, "percent": percent})
		}
	})
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	stopRequest()
	if ctx.Err() != nil {
		http.Error(w, "Upload canceled", 409)
		return
	}
	if err = file.Close(); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	prepared = true
	close(d.ready)
	go func() {
		timer := time.NewTimer(time.Hour)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		// Commit removes the entry before canceling and owns cleanup thereafter.
		if a.attachments.CompareAndDelete(id, d) {
			os.Remove(d.path)
			cancel()
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(d.upload.MessageID)
}

func (a *App) cancelAttachmentDrafts() {
	a.attachments.Range(func(_, value any) bool {
		value.(*attachmentDraft).cancel()
		return true
	})
}
