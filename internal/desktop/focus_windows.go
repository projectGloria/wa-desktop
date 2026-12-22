//go:build windows

package desktop

import (
	"errors"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	wmSetFocus   = 0x0007
	gwChild      = 5
	wailsClass   = "wailsWindow"
	maxClassName = 256
)

// gwlpWndProc is GWLP_WNDPROC (-4) as the unsigned value the syscall expects.
const gwlpWndProc = ^uintptr(3)

var (
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetClassName             = user32.NewProc("GetClassNameW")
	procGetWindowLongPtr         = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr         = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc           = user32.NewProc("CallWindowProcW")
	procGetWindow                = user32.NewProc("GetWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procSetFocus                 = user32.NewProc("SetFocus")

	wailsWndProc   atomic.Uintptr
	focusGuardProc = syscall.NewCallback(focusGuard)
	findWailsProc  = syscall.NewCallback(findWailsWindow)
)

// GuardWebViewFocus stops a failed focus change from ending the app. Wails
// answers WM_SETFOCUS by moving focus into WebView2 and exits the process when
// WebView2 refuses, which happens in normal use (for example while the window
// is minimised or losing focus again). The guard handles that message itself
// and passes every other one on to Wails.
func GuardWebViewFocus() error {
	if wailsWndProc.Load() != 0 {
		return nil
	}
	var hwnd uintptr
	_, _, _ = procEnumWindows.Call(findWailsProc, uintptr(unsafe.Pointer(&hwnd)))
	if hwnd == 0 {
		return errors.New("main window not found")
	}
	// Messages can arrive as soon as the procedure is swapped, so the original
	// has to be known first.
	old, _, err := procGetWindowLongPtr.Call(hwnd, gwlpWndProc)
	if old == 0 {
		return err
	}
	if !wailsWndProc.CompareAndSwap(0, old) {
		return nil
	}
	if prev, _, err := procSetWindowLongPtr.Call(hwnd, gwlpWndProc, focusGuardProc); prev == 0 {
		wailsWndProc.Store(0)
		return err
	}
	return nil
}

func findWailsWindow(hwnd uintptr, found *uintptr) uintptr {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if int(pid) != syscall.Getpid() {
		return 1
	}
	var name [maxClassName]uint16
	_, _, _ = procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), maxClassName)
	if syscall.UTF16ToString(name[:]) != wailsClass {
		return 1
	}
	*found = hwnd
	return 0
}

func focusGuard(hwnd, msg, wParam, lParam uintptr) uintptr {
	if msg == wmSetFocus {
		if minimised, _, _ := procIsIconic.Call(hwnd); minimised == 0 {
			if child, _, _ := procGetWindow.Call(hwnd, gwChild); child != 0 {
				_, _, _ = procSetFocus.Call(child)
			}
		}
		return 0
	}
	ret, _, _ := procCallWindowProc.Call(wailsWndProc.Load(), hwnd, msg, wParam, lParam)
	return ret
}
