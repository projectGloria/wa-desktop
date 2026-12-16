//go:build windows

package desktop

import (
	"fmt"
	"image"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmCommand        = 0x0111
	wmHotkey         = 0x0312
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B
	wmAppTray        = 0x8000 + 1
	wmAppUpdateTray  = 0x8000 + 2
	wmAppQuitLoop    = 0x8000 + 3

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfUnchecked = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000

	modAlt      = 0x0001
	modControl  = 0x0002
	modNoRepeat = 0x4000
	vkW         = 0x57

	hotkeyToggleID = 1

	menuIDToggle        = 1001
	menuIDStartMin      = 1002
	menuIDNotifications = 1003
	menuIDQuit          = 1004
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procRegisterWindowMessage = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procTrackPopupMenu        = user32.NewProc("TrackPopupMenu")
	procEndMenu               = user32.NewProc("EndMenu")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procRegisterHotKey        = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey      = user32.NewProc("UnregisterHotKey")
	procCreateIconIndirect    = user32.NewProc("CreateIconIndirect")
	procDestroyIcon           = user32.NewProc("DestroyIcon")

	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")

	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap     = gdi32.NewProc("CreateBitmap")
	procDeleteObject     = gdi32.NewProc("DeleteObject")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// TrayCallbacks wires user interactions on the system tray and global hotkey.
type TrayCallbacks struct {
	OnToggleWindow        func()
	OnToggleStartMin      func()
	OnToggleNotifications func()
	OnQuit                func()
	GetMenuState          func() (startMinimized bool, notificationsEnabled bool)
}

// Tray manages the Windows notification area icon and Ctrl+Alt+W global hotkey.
type Tray struct {
	cb TrayCallbacks

	hwnd            uintptr
	normalIcon      uintptr
	unreadIcon      uintptr
	taskbarCreated  uint32
	hotkeyReg       bool
	unreadCount     atomic.Int64
	closed          atomic.Bool
	done            chan struct{}
	lastClickAt     time.Time
}

var (
	trayRegistryMu sync.RWMutex
	trayByHWND     = map[uintptr]*Tray{}
	wndProcPtr     = syscall.NewCallback(trayWndProc)
)

// StartTray creates the hidden message window, registers the tray icon and Ctrl+Alt+W hotkey.
func StartTray(iconPNG []byte, cb TrayCallbacks) (*Tray, error) {
	normalImg, unreadImg, err := RenderTrayIcons(iconPNG)
	if err != nil {
		return nil, err
	}

	t := &Tray{
		cb:   cb,
		done: make(chan struct{}),
	}

	ready := make(chan error, 1)
	go t.runLoop(normalImg, unreadImg, ready)

	if err := <-ready; err != nil {
		return nil, err
	}
	return t, nil
}

// SetUnread updates the tray icon badge and tooltip text.
func (t *Tray) SetUnread(count int) {
	if t == nil || t.closed.Load() {
		return
	}
	if count < 0 {
		count = 0
	}
	t.unreadCount.Store(int64(count))
	if t.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(t.hwnd, wmAppUpdateTray, 0, 0)
	}
}

// Close removes the tray icon, unregisters the global hotkey, and stops the message loop.
func (t *Tray) Close() {
	if t == nil || !t.closed.CompareAndSwap(false, true) {
		return
	}
	_, _, _ = procEndMenu.Call()
	if t.hwnd != 0 {
		const wmCancelMode = 0x001F
		_, _, _ = procPostMessageW.Call(t.hwnd, wmCancelMode, 0, 0)
		_, _, _ = procPostMessageW.Call(t.hwnd, wmAppQuitLoop, 0, 0)
	}
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
}

func (t *Tray) runLoop(normalImg, unreadImg *image.RGBA, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := windows.UTF16PtrFromString("WADesktopTrayWindow")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProcPtr,
		hInstance:     hInst,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		ready <- fmt.Errorf("create tray window: %w", createErr)
		return
	}

	normalIcon, err := rgbaToHICON(normalImg)
	if err != nil {
		_, _, _ = procDestroyWindow.Call(hwnd)
		ready <- fmt.Errorf("create normal tray icon: %w", err)
		return
	}
	unreadIcon, err := rgbaToHICON(unreadImg)
	if err != nil {
		_, _, _ = procDestroyIcon.Call(normalIcon)
		_, _, _ = procDestroyWindow.Call(hwnd)
		ready <- fmt.Errorf("create unread tray icon: %w", err)
		return
	}

	t.hwnd = hwnd
	t.normalIcon = normalIcon
	t.unreadIcon = unreadIcon

	tbMsgName, _ := windows.UTF16PtrFromString("TaskbarCreated")
	tbMsg, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(tbMsgName)))
	t.taskbarCreated = uint32(tbMsg)

	trayRegistryMu.Lock()
	trayByHWND[hwnd] = t
	trayRegistryMu.Unlock()

	if err := t.notifyIcon(nimAdd); err != nil {
		log.Printf("desktop: add tray icon: %v", err)
	}

	// Register Ctrl+Alt+W global toggle hotkey (best-effort if another app already claimed it).
	hkRes, _, hkErr := procRegisterHotKey.Call(hwnd, hotkeyToggleID, modControl|modAlt|modNoRepeat, vkW)
	if hkRes == 0 {
		log.Printf("desktop: register global hotkey Ctrl+Alt+W failed (may be in use): %v", hkErr)
	} else {
		t.hotkeyReg = true
	}

	ready <- nil

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	if t.hotkeyReg {
		_, _, _ = procUnregisterHotKey.Call(hwnd, hotkeyToggleID)
	}
	_ = t.notifyIcon(nimDelete)

	trayRegistryMu.Lock()
	delete(trayByHWND, hwnd)
	trayRegistryMu.Unlock()

	_, _, _ = procDestroyIcon.Call(t.normalIcon)
	_, _, _ = procDestroyIcon.Call(t.unreadIcon)
}

func (t *Tray) notifyIcon(action uint32) error {
	count := int(t.unreadCount.Load())
	icon := t.normalIcon
	tip := "wa-desktop"
	if count > 0 {
		icon = t.unreadIcon
		if count == 1 {
			tip = "wa-desktop — 1 unread"
		} else {
			tip = fmt.Sprintf("wa-desktop — %d unread", count)
		}
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	if action != nimDelete {
		nid.uFlags = nifMessage | nifIcon | nifTip
		nid.uCallbackMessage = wmAppTray
		nid.hIcon = icon
		tipUTF16, _ := windows.UTF16FromString(tip)
		copy(nid.szTip[:len(nid.szTip)-1], tipUTF16)
	}

	ok, _, err := procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		return err
	}
	return nil
}

func (t *Tray) showContextMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer func() { _, _, _ = procDestroyMenu.Call(menu) }()

	startMin, notifOn := false, true
	if t.cb.GetMenuState != nil {
		startMin, notifOn = t.cb.GetMenuState()
	}

	appendMenuItem(menu, mfString, menuIDToggle, "Show / Hide wa-desktop (Ctrl+Alt+W)")
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)

	startFlags := uintptr(mfString)
	if startMin {
		startFlags |= mfChecked
	}
	appendMenuItem(menu, startFlags, menuIDStartMin, "Start minimized to tray")

	notifFlags := uintptr(mfString)
	if notifOn {
		notifFlags |= mfChecked
	}
	appendMenuItem(menu, notifFlags, menuIDNotifications, "Notifications")

	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendMenuItem(menu, mfString, menuIDQuit, "Quit")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)
	_, _, _ = procTrackPopupMenu.Call(
		menu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		t.hwnd,
		0,
	)
	if !t.closed.Load() {
		_, _, _ = procPostMessageW.Call(t.hwnd, 0, 0, 0)
	}
}

func appendMenuItem(menu, flags, id uintptr, label string) {
	p, _ := windows.UTF16PtrFromString(label)
	_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
}

func trayWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	trayRegistryMu.RLock()
	t := trayByHWND[hwnd]
	trayRegistryMu.RUnlock()

	if t != nil {
		if t.taskbarCreated != 0 && message == t.taskbarCreated {
			_ = t.notifyIcon(nimAdd)
			return 0
		}

		switch message {
		case wmAppTray:
			switch uint32(lParam & 0xFFFF) {
			case wmLButtonUp:
				now := time.Now()
				if now.Sub(t.lastClickAt) > 350*time.Millisecond {
					t.lastClickAt = now
					if t.cb.OnToggleWindow != nil {
						go t.cb.OnToggleWindow()
					}
				}
			case wmLButtonDblClk:
				t.lastClickAt = time.Now()
			case wmRButtonUp, wmContextMenu:
				t.showContextMenu()
			}
			return 0

		case wmAppUpdateTray:
			if err := t.notifyIcon(nimModify); err != nil {
				_ = t.notifyIcon(nimAdd)
			}
			return 0

		case wmHotkey:
			if wParam == hotkeyToggleID && t.cb.OnToggleWindow != nil {
				go t.cb.OnToggleWindow()
			}
			return 0

		case wmCommand:
			switch uint32(wParam & 0xFFFF) {
			case menuIDToggle:
				if t.cb.OnToggleWindow != nil {
					go t.cb.OnToggleWindow()
				}
			case menuIDStartMin:
				if t.cb.OnToggleStartMin != nil {
					go t.cb.OnToggleStartMin()
				}
			case menuIDNotifications:
				if t.cb.OnToggleNotifications != nil {
					go t.cb.OnToggleNotifications()
				}
			case menuIDQuit:
				if t.cb.OnQuit != nil {
					go t.cb.OnQuit()
				}
			}
			return 0

		case wmAppQuitLoop, wmClose:
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0

		case wmDestroy:
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func rgbaToHICON(img *image.RGBA) (uintptr, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       int32(w),
		biHeight:      -int32(h), // top-down DIB
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0, // BI_RGB
	}

	var bits unsafe.Pointer
	hColor, _, err := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bmi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hColor == 0 || bits == nil {
		return 0, fmt.Errorf("CreateDIBSection: %w", err)
	}
	defer func() { _, _, _ = procDeleteObject.Call(hColor) }()

	pixelCount := w * h
	dst := unsafe.Slice((*byte)(bits), pixelCount*4)
	for i := 0; i < pixelCount; i++ {
		off := i * 4
		// Win32 32-bit DIB expects BGRA byte order.
		dst[off+0] = img.Pix[off+2]
		dst[off+1] = img.Pix[off+1]
		dst[off+2] = img.Pix[off+0]
		dst[off+3] = img.Pix[off+3]
	}

	maskStride := ((w + 31) / 32) * 4
	maskBytes := make([]byte, maskStride*h)
	hMask, _, maskErr := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, uintptr(unsafe.Pointer(&maskBytes[0])))
	if hMask == 0 {
		return 0, fmt.Errorf("CreateBitmap: %w", maskErr)
	}
	defer func() { _, _, _ = procDeleteObject.Call(hMask) }()

	ii := iconInfo{
		fIcon:    1,
		hbmMask:  hMask,
		hbmColor: hColor,
	}
	hIcon, _, iconErr := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if hIcon == 0 {
		return 0, fmt.Errorf("CreateIconIndirect: %w", iconErr)
	}
	return hIcon, nil
}
