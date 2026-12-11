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
	user32                        = syscall.NewLazyDLL("user32.dll")
	procSetWindowsHookExW         = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx       = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx            = user32.NewProc("CallNextHookEx")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procSetCursorPos              = user32.NewProc("SetCursorPos")
	procLockWorkStation           = user32.NewProc("LockWorkStation")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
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

	// Ignore top/bottom 24px corners so clicking Close (X) or Start menu won't trigger edge switch.
	cornerDeadZonePx = 24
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

type MasterCallbacks struct {
	OnEscapeSlot  func(slot int)
	OnEdgeHit     func(edge string, normY float64)
	OnLockAll     func()
	OnLocalPaste  func()
	OnKeyProbe    func(vk, scan uint32, down bool)
	OnMouseMove   func(dx, dy int32)
	OnMouseButton func(ev proto.MouseButtonEvent)
	OnMouseWheel  func(ev proto.MouseWheelEvent)
	OnKey         func(ev proto.KeyEvent)
	OnMediaKey    func(ev proto.MediaKeyEvent)
}

type MasterHook struct {
	translator *MXKeysTranslator
	cb         MasterCallbacks

	remoteActive  atomic.Bool
	keyProbe      atomic.Bool
	switchDelayMs atomic.Int64

	mu            sync.Mutex
	mods          WinModState
	anchorX       int32
	anchorY       int32
	anchorSettled bool
	vLeft         int32
	vTop          int32
	vRight        int32
	vBottom       int32
	vHeight       int32
	lastX         int32
	hasLastX      bool
	edgeStartSide string
	edgeTimer     *time.Timer
	cooldownUntil time.Time
}

var activeMasterHook *MasterHook

func NewMasterHook(ctrlAsCmd bool, cb MasterCallbacks) *MasterHook {
	h := &MasterHook{
		translator: NewMXKeysTranslator(ctrlAsCmd),
		cb:         cb,
	}
	// Default 0ms for instant dual-monitor edge crossing; user can raise in Web UI if desired.
	h.switchDelayMs.Store(0)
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

func LockWorkStation() {
	procLockWorkStation.Call()
}

func EnableDPIAwareness() {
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
	h.vBottom = int32(vTop) + int32(vHeight) - 1
	h.vHeight = int32(vHeight)
	// Park the inactive Windows cursor at the very bottom-right pixel so the arrow hangs off-screen (invisible).
	h.anchorX = h.vRight
	h.anchorY = h.vBottom
	h.mu.Unlock()
}

func (h *MasterHook) cancelEdgeTimerLocked() {
	if h.edgeTimer != nil {
		h.edgeTimer.Stop()
		h.edgeTimer = nil
	}
	h.edgeStartSide = ""
}

func (h *MasterHook) SetRemoteActive(remote bool) {
	if remote {
		h.refreshScreenMetrics()
		h.mu.Lock()
		ax, ay := h.anchorX, h.anchorY
		h.anchorSettled = false
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		procSetCursorPos.Call(uintptr(ax), uintptr(ay))
		h.remoteActive.Store(true)
	} else {
		h.mu.Lock()
		h.cancelEdgeTimerLocked()
		h.anchorSettled = false
		h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
		h.mu.Unlock()
		h.remoteActive.Store(false)
	}
}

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
		x = h.vLeft + 40
	} else if edge == "right" {
		x = h.vRight - 40
	}
	y := h.vTop + int32(normY*float64(h.vHeight-1))
	h.lastX = x
	h.hasLastX = true
	h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
	h.cancelEdgeTimerLocked()
	h.mu.Unlock()

	procSetCursorPos.Call(uintptr(x), uintptr(y))
}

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

	if slot := h.translator.CheckEscapeHatch(info.VkCode, down, mods); slot != 0 {
		if h.cb.OnEscapeSlot != nil {
			go h.cb.OnEscapeSlot(slot)
		}
		return 1
	}

	if down && ((mods.Win && info.VkCode == VKL) || info.VkCode == vkSleep) {
		if h.cb.OnLockAll != nil {
			go h.cb.OnLockAll()
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	if !h.remoteActive.Load() {
		if down && info.VkCode == VKV && mods.Ctrl && h.cb.OnLocalPaste != nil {
			go h.cb.OnLocalPaste()
		}
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	h.mu.Lock()
	act := h.translator.Translate(info.VkCode, down, mods)
	h.mu.Unlock()
	if act.Valid {
		if act.IsMedia && h.cb.OnMediaKey != nil {
			h.cb.OnMediaKey(act.Media)
		} else if !act.IsMedia && h.cb.OnKey != nil {
			act.Key.SourceOS = "windows"
			act.Key.WinVK = info.VkCode
			h.cb.OnKey(act.Key)
		}
	} else if h.cb.OnKey != nil {
		// Forward raw Windows VK so Win->Win clients receive every key losslessly.
		h.cb.OnKey(proto.KeyEvent{
			SourceOS: "windows",
			WinVK:    info.VkCode,
			Down:     down,
		})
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

	switch wParam {
	case wmMouseMove:
		h.mu.Lock()
		ax, ay := h.anchorX, h.anchorY
		dx := info.Pt.X - ax
		dy := info.Pt.Y - ay
		settled := h.anchorSettled
		if !settled {
			// Ignore stale pre-warp WM_MOUSEMOVE events queued near screen edge before SetCursorPos settles.
			if dx > 180 || dx < -180 || dy > 180 || dy < -180 {
				h.mu.Unlock()
				procSetCursorPos.Call(uintptr(ax), uintptr(ay))
				return 1
			}
			h.anchorSettled = true
		}
		h.mu.Unlock()
		// Drop physically impossible single-tick warp spikes.
		if dx > 350 || dx < -350 || dy > 350 || dy < -350 {
			procSetCursorPos.Call(uintptr(ax), uintptr(ay))
			return 1
		}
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
	dx := int32(0)
	if h.hasLastX {
		dx = x - h.lastX
	}
	// Clamp lastX to virtual screen bounds because WH_MOUSE_LL reports unclamped proposed X
	// (e.g. x=-30 on fast flick, then x=-5 on next tick, which must still count as pushing left).
	clampedX := x
	if clampedX < h.vLeft {
		clampedX = h.vLeft
	} else if clampedX > h.vRight {
		clampedX = h.vRight
	}
	h.lastX = clampedX
	h.hasLastX = true

	if now.Before(h.cooldownUntil) {
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		return
	}

	// Ignore top/bottom corners (e.g. Start menu, Close X button).
	if y <= h.vTop+cornerDeadZonePx || y >= h.vBottom-cornerDeadZonePx {
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		return
	}

	// Trigger if pushing past the screen edge (unclamped x < vLeft or x > vRight)
	// OR touching the edge while moving outward/holding.
	var side string
	if x < h.vLeft || (x <= h.vLeft+2 && dx <= 0) {
		side = "left"
	} else if x > h.vRight || (x >= h.vRight-2 && dx >= 0) {
		side = "right"
	}

	if side == "" {
		h.cancelEdgeTimerLocked()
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

	// Instant switching (delay == 0): trigger immediately.
	if delay <= 0 {
		h.cancelEdgeTimerLocked()
		h.cooldownUntil = now.Add(300 * time.Millisecond)
		h.mu.Unlock()
		go h.cb.OnEdgeHit(side, normY)
		return
	}

	// Delayed switching: start a real timer so resting at the edge triggers without extra mouse wiggle.
	if h.edgeStartSide == side && h.edgeTimer != nil {
		h.mu.Unlock()
		return
	}
	h.cancelEdgeTimerLocked()
	h.edgeStartSide = side
	capturedSide := side
	capturedNormY := normY
	h.edgeTimer = time.AfterFunc(delay, func() {
		h.mu.Lock()
		if h.remoteActive.Load() || h.edgeStartSide != capturedSide {
			h.mu.Unlock()
			return
		}
		h.cancelEdgeTimerLocked()
		h.cooldownUntil = time.Now().Add(300 * time.Millisecond)
		h.mu.Unlock()
		h.cb.OnEdgeHit(capturedSide, capturedNormY)
	})
	h.mu.Unlock()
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
