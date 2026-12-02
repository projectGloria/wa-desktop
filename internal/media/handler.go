package media

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Handler serves cached media files, thumbnails, avatars, and raw binary uploads
// via the Wails AssetServer without base64-encoding blobs over the JS bridge.
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/media/thumb", m.handleThumb)
	mux.HandleFunc("/media/file", m.handleFile)
	mux.HandleFunc("/media/avatar", m.handleAvatar)
	mux.HandleFunc("/media/upload", m.handleUpload)
	return mux
}

func (m *Manager) handleThumb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	chatID := r.URL.Query().Get("chat")
	msgID := r.URL.Query().Get("id")
	if chatID == "" || msgID == "" {
		http.NotFound(w, r)
		return
	}

	item, err := m.store.GetMedia(r.Context(), chatID, msgID)
	if err != nil || item == nil || item.Record.ThumbPath == "" {
		http.NotFound(w, r)
		return
	}
	serveDiskFile(w, r, item.Record.ThumbPath, "image/jpeg", "public, max-age=86400")
}

func (m *Manager) handleFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	chatID := r.URL.Query().Get("chat")
	msgID := r.URL.Query().Get("id")
	if chatID == "" || msgID == "" {
		http.NotFound(w, r)
		return
	}

	item, err := m.store.GetMedia(r.Context(), chatID, msgID)
	if err != nil || item == nil {
		http.NotFound(w, r)
		return
	}

	path := item.Record.Path
	if item.Record.Status != "ready" || path == "" {
		if r.URL.Query().Get("auto") == "1" {
			path, err = m.EnsureDownloaded(r.Context(), chatID, msgID)
			if err != nil {
				http.NotFound(w, r)
				return
			}
		} else {
			http.NotFound(w, r)
			return
		}
	} else {
		_ = m.store.TouchMedia(r.Context(), chatID, msgID)
	}

	mimeType := strings.TrimSpace(strings.Split(item.Record.Mime, ";")[0])
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	serveDiskFile(w, r, path, mimeType, "public, max-age=3600")
}

func (m *Manager) handleAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jid := r.URL.Query().Get("jid")
	if jid == "" {
		http.NotFound(w, r)
		return
	}

	path, err := m.EnsureAvatar(r.Context(), jid)
	if err != nil || path == "" {
		w.Header().Set("Cache-Control", "public, max-age=600")
		http.NotFound(w, r)
		return
	}
	serveDiskFile(w, r, path, "image/jpeg", "public, max-age=3600")
}

func (m *Manager) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	backend := m.getBackend()
	if backend == nil {
		http.Error(w, "whatsapp client not ready", http.StatusServiceUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadBytes)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		http.Error(w, "invalid upload form: "+err.Error(), http.StatusBadRequest)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	chatID := r.FormValue("chatId")
	caption := r.FormValue("caption")
	replyToID := r.FormValue("replyToId")
	if chatID == "" {
		http.Error(w, "missing chatId", http.StatusBadRequest)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "missing file: "+err.Error(), http.StatusBadRequest)
		return
	}
	defer func() { _ = file.Close() }()

	tmpFile, err := os.CreateTemp("", "wa-upload-*"+filepath.Ext(header.Filename))
	if err != nil {
		http.Error(w, "create temp upload: "+err.Error(), http.StatusInternalServerError)
		return
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := io.Copy(tmpFile, file); err != nil {
		_ = tmpFile.Close()
		http.Error(w, "save upload: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := tmpFile.Close(); err != nil {
		http.Error(w, "close upload: "+err.Error(), http.StatusInternalServerError)
		return
	}

	msg, err := backend.SendMediaFile(r.Context(), chatID, tmpPath, header.Filename, caption, replyToID)
	if err != nil {
		log.Printf("media: upload send failed: %v", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(msg)
}

func serveDiskFile(w http.ResponseWriter, r *http.Request, path, contentType, cacheControl string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}
