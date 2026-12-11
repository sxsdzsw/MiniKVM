//go:build windows

package input

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"minikvm/internal/proto"
)

var (
	user32                         = syscall.NewLazyDLL("user32.dll")
	procSetWindowsHookExW          = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx        = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx             = user32.NewProc("CallNextHookEx")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	procSetCursorPos               = user32.NewProc("SetCursorPos")
	procLockWorkStation            = user32.NewProc("LockWorkStation")
	procSetProcessDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware         = user32.NewProc("SetProcessDPIAware")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	llmhfInjected = 0x00000001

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

	vkSleep uint32 = 0x5F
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
	OnEscapeSlot  func(slot int)                  // 1=Windows, 2=Mac1, 3=Mac2
	OnEdgeHit     func(edge string, normY float64) // "left" or "right" + vertical ratio [0,1]
	OnLockAll     func()                          // Triggered by Win+L or hardware lock/sleep key
	OnLocalPaste  func()                          // Triggered on local Ctrl+V to pull pending lazy files
	OnKeyProbe    func(vk, scan uint32, down bool) // Optional live keycode inspector for MX Keys top row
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

	remoteActive  atomic.Bool
	keyProbe      atomic.Bool
	switchDelayMs atomic.Int64

	mu             sync.Mutex
	mods           WinModState
	anchorX        int32
	anchorY        int32
	vLeft          int32
	vTop           int32
	vRight         int32
	vHeight        int32
	edgeStartSide  string
	edgeStartTime  time.Time
	cooldownUntil  time.Time
}

var activeMasterHook *MasterHook

func NewMasterHook(ctrlAsCmd bool, cb MasterCallbacks) *MasterHook {
	h := &MasterHook{
		translator: NewMXKeysTranslator(ctrlAsCmd),
		cb:         cb,
	}
	h.switchDelayMs.Store(120)
	return h
}

func (h *MasterHook) SetCtrlAsCmd(v bool) {
	h.mu.Lock()
	h.translator.CtrlAsCmd = v
	h.mu.Unlock()
}

func (h *MasterHook) SetSwitchDelayMs(ms int) {
	if ms < 0 {
		ms = 0
	}
	h.switchDelayMs.Store(int64(ms))
}

func (h *MasterHook) SetKeyProbe(v bool) {
	h.keyProbe.Store(v)
}

// LockWorkStation locks the local Windows desktop immediately.
func LockWorkStation() {
	procLockWorkStation.Call()
}

// EnableDPIAwareness ensures GetSystemMetrics and WH_MOUSE_LL share exact physical coordinates
// even on Windows 11 displays with 125%–200% DPI scaling.
func EnableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
	const dpiContextPerMonitorAwareV2 = ^uintptr(3)
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		procSetProcessDpiAwarenessCtx.Call(dpiContextPerMonitorAwareV2)
		return
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

func (h *MasterHook) refreshScreenMetrics() {
	vLeft, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vTop, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vWidth, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vHeight, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)

	h.mu.Lock()
	h.vLeft = int32(vLeft)
	h.vTop = int32(vTop)
	h.vRight = int32(vLeft) + int32(vWidth) - 1
	h.vHeight = int32(vHeight)
	h.anchorX = int32(vLeft) + int32(vWidth)/2
	h.anchorY = int32(vTop) + int32(vHeight)/2
	h.mu.Unlock()
}

// SetRemoteActive switches between local Windows control and remote Mac control.
func (h *MasterHook) SetRemoteActive(remote bool) {
	if remote {
		h.refreshScreenMetrics()
		h.mu.Lock()
		ax, ay := h.anchorX, h.anchorY
		h.edgeStartSide = ""
		h.mu.Unlock()
		procSetCursorPos.Call(uintptr(ax), uintptr(ay))
		h.remoteActive.Store(true)
	} else {
		h.remoteActive.Store(false)
		h.mu.Lock()
		h.edgeStartSide = ""
		h.cooldownUntil = time.Now().Add(350 * time.Millisecond)
		h.mu.Unlock()
	}
}

// WarpToEdge places the Windows cursor cleanly onto the entry edge when returning from a Mac.
func (h *MasterHook) WarpToEdge(edge string, normY float64) {
	h.refreshScreenMetrics()
	if normY < 0 {
		normY = 0
	}
	if normY > 1 {
		normY = 1
	}

	h.mu.Lock()
	x := h.anchorX
	if edge == "left" {
		x = h.vLeft + 10
	} else if edge == "right" {
		x = h.vRight - 10
	}
	y := h.vTop + int32(normY*float64(h.vHeight-1))
	h.cooldownUntil = time.Now().Add(350 * time.Millisecond)
	h.edgeStartSide = ""
	h.mu.Unlock()

	procSetCursorPos.Call(uintptr(x), uintptr(y))
}

// Run installs both low-level hooks and pumps the Win32 message loop until ctx is canceled.
func (h *MasterHook) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	EnableDPIAwareness()
	h.refreshScreenMetrics()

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

	if h.keyProbe.Load() && h.cb.OnKeyProbe != nil {
		go h.cb.OnKeyProbe(info.VkCode, info.ScanCode, down)
	}

	h.mu.Lock()
	h.updateMods(info.VkCode, down)
	mods := h.mods
	h.mu.Unlock()

	// Highest priority 1: Escape hatch hotkeys (Ctrl+Alt+Shift+1/2/3), never forwarded.
	if slot := h.translator.CheckEscapeHatch(info.VkCode, down, mods); slot != 0 {
		if h.cb.OnEscapeSlot != nil {
			go h.cb.OnEscapeSlot(slot)
		}
		return 1
	}

	// Highest priority 2: Global Lock All (Win+L or hardware lock/sleep key) locks all 3 computers.
	if down && ((mods.Win && info.VkCode == VKL) || info.VkCode == vkSleep) {
		if h.cb.OnLockAll != nil {
			go h.cb.OnLockAll()
		}
		// Let Windows proceed with locking as well.
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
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
	h.mu.Lock()
	act := h.translator.Translate(info.VkCode, down, mods)
	h.mu.Unlock()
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
	// Ignore synthetic SetCursorPos events generated by MiniKVM itself.
	if info.Flags&llmhfInjected != 0 {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	if !h.remoteActive.Load() {
		if wParam == wmMouseMove && h.cb.OnEdgeHit != nil {
			h.checkEdgeTrigger(info.Pt.X, info.Pt.Y)
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	// Focus is on Mac: capture relative movement, clicks, and wheel; swallow so OS cursor stays anchored.
	switch wParam {
	case wmMouseMove:
		h.mu.Lock()
		dx := info.Pt.X - h.anchorX
		dy := info.Pt.Y - h.anchorY
		h.mu.Unlock()
		if dx != 0 || dy != 0 {
			if h.cb.OnMouseMove != nil {
				h.cb.OnMouseMove(dx, dy)
			}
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

func (h *MasterHook) checkEdgeTrigger(x, y int32) {
	now := time.Now()
	delay := time.Duration(h.switchDelayMs.Load()) * time.Millisecond

	h.mu.Lock()
	if now.Before(h.cooldownUntil) {
		h.edgeStartSide = ""
		h.mu.Unlock()
		return
	}

	var side string
	if x <= h.vLeft+1 {
		side = "left"
	} else if x >= h.vRight-1 {
		side = "right"
	}

	if side == "" {
		h.edgeStartSide = ""
		h.mu.Unlock()
		return
	}

	if h.edgeStartSide != side {
		h.edgeStartSide = side
		h.edgeStartTime = now
		if delay > 0 {
			h.mu.Unlock()
			return
		}
	}

	if delay > 0 && now.Sub(h.edgeStartTime) < delay {
		h.mu.Unlock()
		return
	}

	normY := 0.5
	if h.vHeight > 1 {
		normY = float64(y-h.vTop) / float64(h.vHeight-1)
		if normY < 0 {
			normY = 0
		}
		if normY > 1 {
			normY = 1
		}
	}
	h.edgeStartSide = ""
	h.cooldownUntil = now.Add(300 * time.Millisecond)
	h.mu.Unlock()

	go h.cb.OnEdgeHit(side, normY)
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
