package media

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"wa-desktop/internal/store"
)

// Handler serves cached media files, thumbnails, avatars, and raw binary uploads
// via the Wails AssetServer without base64-encoding blobs over the JS bridge.
func (m *Manager) Handler() http.Handler {
	return m.handler
}

func (m *Manager) buildHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/media/thumb", m.handleThumb)
	mux.HandleFunc("/media/file", m.handleFile)
	mux.HandleFunc("/media/avatar", m.handleAvatar)
	mux.HandleFunc("/media/upload", m.handleUpload)
	mux.HandleFunc("/media/link-thumb", m.handleLinkThumb)
	return mux
}

func (m *Manager) handleLinkThumb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rawURL := r.URL.Query().Get("url")
	if rawURL == "" || m.store == nil {
		http.NotFound(w, r)
		return
	}
	normURL, _, err := NormalizeLinkURL(rawURL)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	lp, err := m.store.GetLinkPreview(r.Context(), normURL)
	if err != nil || lp == nil || lp.ImagePath == "" {
		http.NotFound(w, r)
		return
	}
	mimeType := "image/jpeg"
	if f, fErr := os.Open(lp.ImagePath); fErr == nil {
		var hdr [512]byte
		n, _ := f.Read(hdr[:])
		_ = f.Close()
		if n > 0 {
			if sniffed := http.DetectContentType(hdr[:n]); strings.HasPrefix(sniffed, "image/") {
				mimeType = sniffed
			}
		}
	}
	serveDiskFile(w, r, lp.ImagePath, mimeType, "public, max-age=86400")
}

func (m *Manager) handleThumb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	chatID := r.URL.Query().Get("chat")
	msgID := r.URL.Query().Get("id")
	if chatID == "" || msgID == "" || m.store == nil {
		http.NotFound(w, r)
		return
	}

	// Thumbnails embedded in quotes have no media row; they are only addressed by their hash.
	if strings.HasPrefix(msgID, "quote:") {
		serveDiskFile(w, r, filepath.Join(m.thumbsDir, mediaHash(chatID, msgID)+".jpg"), "image/jpeg", "public, max-age=86400")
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
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	chatID := r.URL.Query().Get("chat")
	msgID := r.URL.Query().Get("id")
	if chatID == "" || msgID == "" || m.store == nil {
		http.NotFound(w, r)
		return
	}

	item, err := m.store.GetMedia(r.Context(), chatID, msgID)
	if err != nil || item == nil {
		http.NotFound(w, r)
		return
	}

	path := item.Record.Path
	_, statErr := os.Stat(path)
	if item.Record.Status != "ready" || path == "" || statErr != nil {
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

	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(item.Record.Mime, ";")[0]))
	if !safeInlineMimes[mimeType] {
		mimeType = "application/octet-stream"
		w.Header().Set("Content-Disposition", "attachment")
	}
	serveDiskFile(w, r, path, mimeType, "public, max-age=3600")
}

var safeInlineMimes = map[string]bool{
	"image/jpeg":      true,
	"image/jpg":       true,
	"image/png":       true,
	"image/webp":      true,
	"image/gif":       true,
	"video/mp4":       true,
	"video/webm":      true,
	"audio/ogg":       true,
	"audio/opus":      true,
	"audio/mpeg":      true,
	"audio/mp4":       true,
	"audio/aac":       true,
	"audio/wav":       true,
	"audio/x-wav":     true,
	"application/pdf": true,
}

func (m *Manager) handleAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jid := r.URL.Query().Get("jid")
	if jid == "" {
		http.NotFound(w, r)
		return
	}

	var (
		path string
		err  error
	)
	if r.URL.Query().Get("full") == "1" {
		path, err = m.EnsureAvatarFull(r.Context(), jid)
	} else {
		path, err = m.EnsureAvatar(r.Context(), jid)
	}
	if err != nil || path == "" {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	contentType := "image/jpeg"
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		contentType = "image/png"
	case ".webp":
		contentType = "image/webp"
	case ".gif":
		contentType = "image/gif"
	}
	cacheControl := "public, max-age=300"
	if r.URL.Query().Get("v") != "" {
		cacheControl = "no-cache"
	}
	serveDiskFile(w, r, path, contentType, cacheControl)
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

	baseName := filepath.Base(header.Filename)
	if baseName == "." || baseName == ".." || baseName == "/" || baseName == `\` {
		baseName = "upload"
	}
	ext := sanitizeUploadExt(filepath.Ext(baseName))
	tmpFile, err := os.CreateTemp("", "wa-upload-*"+ext)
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

	var msg store.Message
	if r.FormValue("kind") == "voice" {
		msg, err = backend.SendVoice(r.Context(), chatID, tmpPath, replyToID)
	} else {
		msg, err = backend.SendMediaFile(r.Context(), chatID, tmpPath, baseName, caption, replyToID)
	}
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
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

func sanitizeUploadExt(ext string) string {
	if len(ext) < 2 || len(ext) > 10 || ext[0] != '.' {
		return ""
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return strings.ToLower(ext)
}
