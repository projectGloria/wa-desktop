package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	DefaultWindowWidth  = 1120
	DefaultWindowHeight = 740
	MinWindowWidth      = 720
	MinWindowHeight     = 500
	DefaultCacheMaxMB   = 250
	MinCacheMaxMB       = 50
	MaxCacheMaxMB       = 2048
)

// Prefs holds persisted local desktop preferences and last window geometry.
type Prefs struct {
	WindowX              int    `json:"windowX"`
	WindowY              int    `json:"windowY"`
	WindowWidth          int    `json:"windowWidth"`
	WindowHeight         int    `json:"windowHeight"`
	WindowHasPos         bool   `json:"windowHasPos"`
	WindowMaximised      bool   `json:"windowMaximised"`
	StartMinimized       bool   `json:"startMinimized"`
	NotificationsEnabled bool   `json:"notificationsEnabled"`
	Theme                string `json:"theme"`
	CacheMaxMB           int    `json:"cacheMaxMB"`
	// LinkPreviews loads previews of received links automatically, which reveals the user's IP to those sites.
	LinkPreviews bool `json:"autoLinkPreviews"`
}

// DefaultPrefs returns safe initial preferences.
func DefaultPrefs() Prefs {
	return Prefs{
		WindowWidth:          DefaultWindowWidth,
		WindowHeight:         DefaultWindowHeight,
		NotificationsEnabled: true,
		Theme:                "dark",
		CacheMaxMB:           DefaultCacheMaxMB,
		LinkPreviews:         false,
	}
}

// PrefsStore manages atomic JSON persistence of Prefs.
type PrefsStore struct {
	path  string
	mu    sync.RWMutex
	prefs Prefs
}

// DataDir returns %APPDATA%\wa-desktop (or platform equivalent).
func DataDir() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(cfgDir, "wa-desktop"), nil
}

// LoadPrefsStore loads config.json from path, falling back to defaults if absent.
func LoadPrefsStore(path string) (*PrefsStore, error) {
	ps := &PrefsStore{
		path:  path,
		prefs: DefaultPrefs(),
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ps, nil
		}
		return ps, fmt.Errorf("read prefs %s: %w", path, err)
	}

	loaded := DefaultPrefs()
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return ps, fmt.Errorf("parse prefs %s: %w", path, err)
	}
	var keys struct {
		Legacy  *bool `json:"linkPreviews"`
		Current *bool `json:"autoLinkPreviews"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		return ps, err
	}
	if keys.Current == nil && keys.Legacy != nil {
		loaded.LinkPreviews = *keys.Legacy
	}
	ps.prefs = sanitizePrefs(loaded)
	return ps, nil
}

// Get returns a snapshot copy of the current preferences.
func (s *PrefsStore) Get() Prefs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.prefs
}

// Update mutates preferences under lock and persists them atomically to disk.
func (s *PrefsStore) Update(fn func(*Prefs)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.prefs
	fn(&next)
	next = sanitizePrefs(next)
	if err := s.save(next); err != nil {
		return err
	}
	s.prefs = next
	return nil
}

func (s *PrefsStore) save(p Prefs) error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create prefs dir: %w", err)
	}

	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal prefs: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("write temp prefs: %w", err)
	}
	tmp := tmpFile.Name()
	_, wErr := tmpFile.Write(data)
	cErr := tmpFile.Close()
	if wErr != nil || cErr != nil {
		_ = os.Remove(tmp)
		if wErr != nil {
			return fmt.Errorf("write temp prefs: %w", wErr)
		}
		return fmt.Errorf("close temp prefs: %w", cErr)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename prefs: %w", err)
	}
	return nil
}

func sanitizePrefs(p Prefs) Prefs {
	if p.WindowWidth < MinWindowWidth || p.WindowWidth > 10000 {
		p.WindowWidth = DefaultWindowWidth
	}
	if p.WindowHeight < MinWindowHeight || p.WindowHeight > 10000 {
		p.WindowHeight = DefaultWindowHeight
	}
	// Windows reports (-32000, -32000) when a window is minimized; never persist that.
	if p.WindowX < -10000 || p.WindowX > 20000 || p.WindowY < -10000 || p.WindowY > 20000 {
		p.WindowHasPos = false
		p.WindowX = 0
		p.WindowY = 0
	}
	switch p.Theme {
	case "dark", "light", "claude-light", "claude-dark":
	default:
		p.Theme = "dark"
	}
	if p.CacheMaxMB < MinCacheMaxMB || p.CacheMaxMB > MaxCacheMaxMB {
		p.CacheMaxMB = DefaultCacheMaxMB
	}
	return p
}
