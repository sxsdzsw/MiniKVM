//go:build windows

package input

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"minikvm/internal/proto"
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetCursorPos        = user32.NewProc("SetCursorPos")
	procShowCursor          = user32.NewProc("ShowCursor")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105

	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmMouseWheel  = 0x020A
	wmMouseHWheel = 0x020E

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
)

type point struct {
	X, Y int32
}

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type msLLHookStruct struct {
	Pt          point
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

// MasterCallbacks receives captured input events from the Windows low-level hooks.
type MasterCallbacks struct {
	OnEscapeSlot  func(slot int) // 1=Windows, 2=Mac1, 3=Mac2
	OnEdgeHit     func(edge string)
	OnLocalPaste  func() // Triggered on local Ctrl+V to pull pending lazy files
	OnMouseMove   func(dx, dy int32)
	OnMouseButton func(ev proto.MouseButtonEvent)
	OnMouseWheel  func(ev proto.MouseWheelEvent)
	OnKey         func(ev proto.KeyEvent)
	OnMediaKey    func(ev proto.MediaKeyEvent)
}

// MasterHook manages Windows WH_MOUSE_LL and WH_KEYBOARD_LL hooks on a dedicated OS thread.
type MasterHook struct {
	translator *MXKeysTranslator
	cb         MasterCallbacks

	remoteActive atomic.Bool

	mu       sync.Mutex
	mods     WinModState
	anchorX  int32
	anchorY  int32
	vLeft    int32
	vRight   int32
	kbHook   uintptr
	msHook   uintptr
	cursorOn bool
}

var activeMasterHook *MasterHook

func NewMasterHook(ctrlAsCmd bool, cb MasterCallbacks) *MasterHook {
	return &MasterHook{
		translator: NewMXKeysTranslator(ctrlAsCmd),
		cb:         cb,
		cursorOn:   true,
	}
}

// SetRemoteActive switches between local Windows control and remote Mac control.
// When true, the local cursor is anchored at screen center and hidden, and all
// local keys (including Win and Alt+Tab) are swallowed and forwarded.
func (h *MasterHook) SetRemoteActive(remote bool) {
	h.remoteActive.Store(remote)
	h.mu.Lock()
	defer h.mu.Unlock()

	if remote {
		procSetCursorPos.Call(uintptr(h.anchorX), uintptr(h.anchorY))
		if h.cursorOn {
			procShowCursor.Call(0)
			h.cursorOn = false
		}
	} else {
		if !h.cursorOn {
			procShowCursor.Call(1)
			h.cursorOn = true
		}
	}
}

// Run installs both low-level hooks and pumps the Win32 message loop until ctx is canceled.
func (h *MasterHook) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	vLeft, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vTop, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vWidth, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vHeight, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)

	h.mu.Lock()
	h.vLeft = int32(vLeft)
	h.vRight = int32(vLeft) + int32(vWidth) - 1
	h.anchorX = int32(vLeft) + int32(vWidth)/2
	h.anchorY = int32(vTop) + int32(vHeight)/2
	h.mu.Unlock()

	activeMasterHook = h
	defer func() { activeMasterHook = nil }()

	kbProc := syscall.NewCallback(keyboardHookProc)
	msProc := syscall.NewCallback(mouseHookProc)

	kbHook, _, err := procSetWindowsHookExW.Call(whKeyboardLL, kbProc, 0, 0)
	if kbHook == 0 {
		return fmt.Errorf("SetWindowsHookExW(WH_KEYBOARD_LL) failed: %w", err)
	}
	defer procUnhookWindowsHookEx.Call(kbHook)

	msHook, _, err := procSetWindowsHookExW.Call(whMouseLL, msProc, 0, 0)
	if msHook == 0 {
		return fmt.Errorf("SetWindowsHookExW(WH_MOUSE_LL) failed: %w", err)
	}
	defer procUnhookWindowsHookEx.Call(msHook)

	h.kbHook = kbHook
	h.msHook = msHook

	go func() {
		<-ctx.Done()
		procPostQuitMessage.Call(0)
	}()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
	}
	h.SetRemoteActive(false)
	return nil
}

func keyboardHookProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	h := activeMasterHook
	if nCode < 0 || h == nil {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	info := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
	down := wParam == wmKeyDown || wParam == wmSysKeyDown
	up := wParam == wmKeyUp || wParam == wmSysKeyUp
	if !down && !up {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	h.mu.Lock()
	h.updateMods(info.VkCode, down)
	mods := h.mods
	h.mu.Unlock()

	// Highest priority: Escape hatch hotkeys (Ctrl+Alt+Shift+1/2/3), never forwarded.
	if slot := h.translator.CheckEscapeHatch(info.VkCode, down, mods); slot != 0 {
		if h.cb.OnEscapeSlot != nil {
			go h.cb.OnEscapeSlot(slot)
		}
		return 1
	}

	// When focus is on Windows Master, pass through normally (trigger lazy file pull on Ctrl+V).
	if !h.remoteActive.Load() {
		if down && info.VkCode == VKV && mods.Ctrl && h.cb.OnLocalPaste != nil {
			go h.cb.OnLocalPaste()
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	// Focus is on Mac: translate and swallow ALL local keys (including Win and Alt+Tab).
	act := h.translator.Translate(info.VkCode, down, mods)
	if act.Valid {
		if act.IsMedia && h.cb.OnMediaKey != nil {
			h.cb.OnMediaKey(act.Media)
		} else if !act.IsMedia && h.cb.OnKey != nil {
			h.cb.OnKey(act.Key)
		}
	}
	return 1
}

func mouseHookProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	h := activeMasterHook
	if nCode < 0 || h == nil {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	info := (*msLLHookStruct)(unsafe.Pointer(lParam))

	if !h.remoteActive.Load() {
		// Detect screen edge trigger when focus is on Windows Master.
		if wParam == wmMouseMove && h.cb.OnEdgeHit != nil {
			if info.Pt.X <= h.vLeft {
				go h.cb.OnEdgeHit("left")
			} else if info.Pt.X >= h.vRight {
				go h.cb.OnEdgeHit("right")
			}
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	// Focus is on Mac: capture relative movement, clicks, and wheel; lock local cursor.
	switch wParam {
	case wmMouseMove:
		dx := info.Pt.X - h.anchorX
		dy := info.Pt.Y - h.anchorY
		if dx != 0 || dy != 0 {
			if h.cb.OnMouseMove != nil {
				h.cb.OnMouseMove(dx, dy)
			}
			procSetCursorPos.Call(uintptr(h.anchorX), uintptr(h.anchorY))
		}
		return 1
	case wmLButtonDown:
		h.emitButton(proto.MouseLeft, true)
		return 1
	case wmLButtonUp:
		h.emitButton(proto.MouseLeft, false)
		return 1
	case wmRButtonDown:
		h.emitButton(proto.MouseRight, true)
		return 1
	case wmRButtonUp:
		h.emitButton(proto.MouseRight, false)
		return 1
	case wmMButtonDown:
		h.emitButton(proto.MouseMiddle, true)
		return 1
	case wmMButtonUp:
		h.emitButton(proto.MouseMiddle, false)
		return 1
	case wmMouseWheel:
		delta := int16(info.MouseData >> 16)
		if h.cb.OnMouseWheel != nil {
			h.cb.OnMouseWheel(proto.MouseWheelEvent{DY: int32(delta) / 120})
		}
		return 1
	case wmMouseHWheel:
		delta := int16(info.MouseData >> 16)
		if h.cb.OnMouseWheel != nil {
			h.cb.OnMouseWheel(proto.MouseWheelEvent{DX: int32(delta) / 120})
		}
		return 1
	}

	return 1
}

func (h *MasterHook) emitButton(btn proto.MouseButton, down bool) {
	if h.cb.OnMouseButton != nil {
		h.cb.OnMouseButton(proto.MouseButtonEvent{Button: btn, Down: down})
	}
}

func (h *MasterHook) updateMods(vk uint32, down bool) {
	switch vk {
	case VKLShift, VKRShift:
		h.mods.Shift = down
	case VKLControl, VKRControl:
		h.mods.Ctrl = down
	case VKLMenu, VKRMenu:
		h.mods.Alt = down
	case VKLWin, VKRWin:
		h.mods.Win = down
	}
}
