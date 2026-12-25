//go:build windows

package tray

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32Tray                   = syscall.NewLazyDLL("user32.dll")
	shell32Tray                  = syscall.NewLazyDLL("shell32.dll")
	kernel32Tray                 = syscall.NewLazyDLL("kernel32.dll")
	wtsapi32Tray                 = syscall.NewLazyDLL("wtsapi32.dll")
	procRegisterClassExW         = user32Tray.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32Tray.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32Tray.NewProc("DefWindowProcW")
	procDestroyWindow            = user32Tray.NewProc("DestroyWindow")
	procGetMessageWTray          = user32Tray.NewProc("GetMessageW")
	procTranslateMessage         = user32Tray.NewProc("TranslateMessage")
	procDispatchMessageW         = user32Tray.NewProc("DispatchMessageW")
	procPostMessageW             = user32Tray.NewProc("PostMessageW")
	procPostQuitTray             = user32Tray.NewProc("PostQuitMessage")
	procCreatePopupMenu          = user32Tray.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32Tray.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32Tray.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32Tray.NewProc("DestroyMenu")
	procGetCursorPos             = user32Tray.NewProc("GetCursorPos")
	procSetForegroundWin         = user32Tray.NewProc("SetForegroundWindow")
	procLoadIconW                = user32Tray.NewProc("LoadIconW")
	procLoadImageW               = user32Tray.NewProc("LoadImageW")
	procShellNotifyIconW         = shell32Tray.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW         = kernel32Tray.NewProc("GetModuleHandleW")
	procWTSRegisterSessionNotif  = wtsapi32Tray.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotif = wtsapi32Tray.NewProc("WTSUnRegisterSessionNotification")
)

const (
	wmDestroy          = 0x0002
	wmCommand          = 0x0111
	wmLButtonDblClk    = 0x0203
	wmRButtonUp        = 0x0205
	wmWTSSessionChange = 0x02B1
	wmTrayCallback     = 0x8000 + 1

	wtsSessionLock       = 0x7
	wtsSessionUnlock     = 0x8
	notifyForThisSession = 0

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmRightBtn    = 0x0002
	idiApp         = 32512
	imageIcon      = 1
	lrDefaultColor = 0x0000

	cmdOpenUI   = 1000
	cmdSlot1    = 1001
	cmdSlot2    = 1002
	cmdSlot3    = 1003
	cmdSwapEdge = 1004
	cmdLockAll  = 1005
	cmdQuit     = 1099
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
}

type trayPoint struct {
	X, Y int32
}

type trayMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      trayPoint
}

var (
	winTrayMu   sync.Mutex
	winTrayHwnd uintptr
	winTrayOpts Options
)

// Run creates a native Win32 Shell_NotifyIconW tray icon and registers WTS_SESSION_LOCK notifications.
func Run(ctx context.Context, opts Options) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	winTrayMu.Lock()
	winTrayOpts = opts
	winTrayMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("MiniKVMTrayWindow")

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hInst,
		LpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	winTrayMu.Lock()
	winTrayHwnd = hwnd
	winTrayMu.Unlock()

	// Subscribe to Windows session lock events so pressing MX Keys Lock button always locks all Macs.
	if procWTSRegisterSessionNotif.Find() == nil {
		procWTSRegisterSessionNotif.Call(hwnd, notifyForThisSession)
	}

	// Load embedded custom MiniKVM icon (resource ID 1) for crisp taskbar/tray display.
	hIcon, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, 16, 16, lrDefaultColor)
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(hInst, 1)
	}
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, idiApp)
	}
	nid := notifyIconDataW{
		CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            hIcon,
	}
	copyUTF16Tip(&nid.SzTip, opts.Tooltip)
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	defer func() {
		if procWTSUnRegisterSessionNotif.Find() == nil {
			procWTSUnRegisterSessionNotif.Call(hwnd)
		}
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		procDestroyWindow.Call(hwnd)
		winTrayMu.Lock()
		winTrayHwnd = 0
		winTrayMu.Unlock()
	}()

	go func() {
		<-ctx.Done()
		procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}()

	var m trayMsg
	for {
		ret, _, _ := procGetMessageWTray.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func SetStatus(_, status string) {
	winTrayMu.Lock()
	hwnd := winTrayHwnd
	winTrayMu.Unlock()
	if hwnd == 0 {
		return
	}
	nid := notifyIconDataW{
		CbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd:   hwnd,
		UID:    1,
		UFlags: nifTip,
	}
	copyUTF16Tip(&nid.SzTip, status)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmWTSSessionChange:
		if wParam == wtsSessionLock {
			winTrayMu.Lock()
			cb := winTrayOpts.OnSessionLock
			winTrayMu.Unlock()
			if cb != nil {
				go cb()
			}
		} else if wParam == wtsSessionUnlock {
			winTrayMu.Lock()
			cb := winTrayOpts.OnSessionUnlock
			winTrayMu.Unlock()
			if cb != nil {
				go cb()
			}
		}
		return 0
	case wmTrayCallback:
		if lParam == wmRButtonUp {
			showContextMenu(hwnd)
		} else if lParam == wmLButtonDblClk {
			winTrayMu.Lock()
			cb := winTrayOpts.OnOpenUI
			winTrayMu.Unlock()
			if cb != nil {
				go cb()
			}
		}
		return 0
	case wmCommand:
		cmdID := int(wParam & 0xFFFF)
		winTrayMu.Lock()
		opts := winTrayOpts
		winTrayMu.Unlock()

		switch cmdID {
		case cmdOpenUI:
			if opts.OnOpenUI != nil {
				go opts.OnOpenUI()
			}
		case cmdSlot1:
			if opts.OnSwitchSlot != nil {
				go opts.OnSwitchSlot(1)
			}
		case cmdSlot2:
			if opts.OnSwitchSlot != nil {
				go opts.OnSwitchSlot(2)
			}
		case cmdSlot3:
			if opts.OnSwitchSlot != nil {
				go opts.OnSwitchSlot(3)
			}
		case cmdSwapEdge:
			if opts.OnSwapEdges != nil {
				go opts.OnSwapEdges()
			}
		case cmdLockAll:
			if opts.OnLockAll != nil {
				go opts.OnLockAll()
			}
		case cmdQuit:
			if opts.OnQuit != nil {
				go opts.OnQuit()
			}
			procPostQuitTray.Call(0)
		}
		return 0
	case wmDestroy:
		procPostQuitTray.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	winTrayMu.Lock()
	opts := winTrayOpts
	winTrayMu.Unlock()

	if opts.OnOpenUI != nil {
		appendMenuItem(menu, cmdOpenUI, "打开 MiniKVM 主界面")
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	}
	if opts.ShowSlots {
		appendMenuItem(menu, cmdSlot1, "Windows Master (Ctrl+Alt+Shift+1)")
		appendMenuItem(menu, cmdSlot2, "Mac 1 (Ctrl+Alt+Shift+2)")
		appendMenuItem(menu, cmdSlot3, "Mac 2 (Ctrl+Alt+Shift+3)")
		appendMenuItem(menu, cmdSwapEdge, "Swap Left / Right Edges (对调左右屏)")
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	}
	if opts.OnLockAll != nil {
		appendMenuItem(menu, cmdLockAll, "Lock All Computers (三机同步锁屏)")
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	}
	appendMenuItem(menu, cmdQuit, "Quit MiniKVM")

	var pt trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWin.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmRightBtn, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
}

func appendMenuItem(menu uintptr, id uintptr, label string) {
	p, _ := syscall.UTF16PtrFromString(label)
	procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
}

func copyUTF16Tip(dst *[128]uint16, s string) {
	u := utf16.Encode([]rune(s))
	if len(u) >= len(dst) {
		u = u[:len(dst)-1]
	}
	copy(dst[:], u)
	dst[len(u)] = 0
}
