//go:build !windows

package desktop

// TrayCallbacks wires user interactions on the system tray and global hotkey.
type TrayCallbacks struct {
	OnToggleWindow        func()
	OnToggleStartMin      func()
	OnToggleNotifications func()
	OnQuit                func()
	GetMenuState          func() (startMinimized bool, notificationsEnabled bool)
}

// Tray is a no-op stub on non-Windows platforms.
type Tray struct{}

func StartTray(_ []byte, _ TrayCallbacks) (*Tray, error) {
	return &Tray{}, nil
}

func (t *Tray) SetUnread(_ int) {}
func (t *Tray) Close()          {}

// GuardWebViewFocus does nothing outside Windows.
func GuardWebViewFocus() error { return nil }
