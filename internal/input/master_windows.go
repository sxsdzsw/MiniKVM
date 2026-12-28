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
	kernel32Hook                  = syscall.NewLazyDLL("kernel32.dll")
	winmmHook                     = syscall.NewLazyDLL("winmm.dll")
	procTimeBeginPeriod           = winmmHook.NewProc("timeBeginPeriod")
	procTimeEndPeriod             = winmmHook.NewProc("timeEndPeriod")
	procSetWindowsHookExW         = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx       = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx            = user32.NewProc("CallNextHookEx")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessageHook      = user32.NewProc("TranslateMessage")
	procDispatchMessageWHook      = user32.NewProc("DispatchMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procSetCursorPos              = user32.NewProc("SetCursorPos")
	procSetCursor                 = user32.NewProc("SetCursor")
	procLockWorkStation           = user32.NewProc("LockWorkStation")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
	procRegisterClassExWHook      = user32.NewProc("RegisterClassExW")
	procCreateWindowExWHook       = user32.NewProc("CreateWindowExW")
	procDestroyWindowHook         = user32.NewProc("DestroyWindow")
	procDefWindowProcWHook        = user32.NewProc("DefWindowProcW")
	procShowWindowHook            = user32.NewProc("ShowWindow")
	procSetWindowPosHook          = user32.NewProc("SetWindowPos")
	procSetLayeredWinAttr         = user32.NewProc("SetLayeredWindowAttributes")
	procPostMessageWHook          = user32.NewProc("PostMessageW")
	procGetAsyncKeyState          = user32.NewProc("GetAsyncKeyState")
	procGetModuleHandleWHook      = kernel32Hook.NewProc("GetModuleHandleW")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	llmhfInjected = 0x00000001
	llkhfInjected = 0x00000010

	// 标记由 MiniKVM 自身通过 SendInput 补发的修饰键释放事件，防止低级键盘钩子重入误判。
	miniKVMInjectedTag uintptr = 0x4D4B564D

	vkProcessKey uint32 = 0xE5
	vkPacket     uint32 = 0xE7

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

	// Ignore only extreme 6px top/bottom corner pixels so bottom-area crossing never gets stuck.
	cornerDeadZonePx = 6

	wmSetCursor     = 0x0020
	wmAppHideCursor = 0x8000 + 10
	wmAppShowCursor = 0x8000 + 11
	wmAppQuitLoop   = 0x8000 + 12
	wsPopup         = 0x80000000
	wsExTopMost     = 0x00000008
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	lwaAlpha        = 0x00000002
	swHideWin       = 0
	swShowNA        = 8
	swpNoActivate   = 0x0010
	swpShowWindow   = 0x0040
	hwndTopMost     = ^uintptr(0)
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
	OnDragEdgeHit func(edge string, normY, screenX, screenY float64)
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

	remoteActive     atomic.Bool
	physicalLeftDown atomic.Bool
	keyProbe         atomic.Bool
	switchDelayMs    atomic.Int64

	mu             sync.Mutex
	mods           WinModState
	lShift         bool
	rShift         bool
	lCtrl          bool
	rCtrl          bool
	lAlt           bool
	rAlt           bool
	lWin           bool
	rWin           bool
	remoteHeldKeys map[uint32]proto.KeyEvent
	coverHwnd      uintptr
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
	edgeStartSide  string
	edgeTimer      *time.Timer
	cooldownUntil  time.Time
	dragProbeUntil time.Time
}

var activeMasterHook *MasterHook

func NewMasterHook(ctrlAsCmd bool, cb MasterCallbacks) *MasterHook {
	h := &MasterHook{
		translator:     NewMXKeysTranslator(ctrlAsCmd),
		cb:             cb,
		remoteHeldKeys: make(map[uint32]proto.KeyEvent),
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
	// Keep anchor at screen center so WH_MOUSE_LL never clamps deltas in any direction;
	// the invisible cover window at (anchorX, anchorY) hides the cursor while remoteActive is true.
	h.anchorX = int32(vLeft) + int32(vWidth)/2
	h.anchorY = int32(vTop) + int32(vHeight)/2
	h.mu.Unlock()
}

func (h *MasterHook) cancelEdgeTimerLocked() {
	if h.edgeTimer != nil {
		h.edgeTimer.Stop()
		h.edgeTimer = nil
	}
	h.edgeStartSide = ""
}

func (h *MasterHook) resetModsLocked() {
	h.lShift = false
	h.rShift = false
	h.lCtrl = false
	h.rCtrl = false
	h.lAlt = false
	h.rAlt = false
	h.lWin = false
	h.rWin = false
	h.mods = WinModState{}
}

// releaseLocalWindowsModifiers 主动释放 Windows 本机仍处于按下状态的修饰键，
// 避免切屏瞬间 KeyUp 被吞导致本机或远端卡键。
func releaseLocalWindowsModifiers() {
	modVKs := []uint32{
		VKLShift, VKRShift,
		VKLControl, VKRControl,
		VKLMenu, VKRMenu,
		VKLWin, VKRWin,
	}
	for _, vk := range modVKs {
		ret, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
		if (ret & 0x8000) == 0 {
			continue
		}
		flags := keyEventfKeyUp
		switch vk {
		case VKRControl, VKRMenu, VKLWin, VKRWin:
			flags |= keyEventfExtendedKey
		}
		in := winKeybdInput{
			Type: inputKeyboard,
			Ki: keybdInput{
				WVk:         uint16(vk),
				DwFlags:     flags,
				DwExtraInfo: miniKVMInjectedTag,
			},
		}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
}

// ReleaseRemoteKeys 仿照 Deskflow 机制：离开远端屏幕前，向远端补发所有尚未松开的按键
// 以及全套修饰键的 KeyUp 事件，彻底消除切屏卡键。
func (h *MasterHook) ReleaseRemoteKeys() {
	h.mu.Lock()
	held := make([]proto.KeyEvent, 0, len(h.remoteHeldKeys))
	for _, ev := range h.remoteHeldKeys {
		ev.Down = false
		ev.Modifiers = 0
		held = append(held, ev)
	}
	h.remoteHeldKeys = make(map[uint32]proto.KeyEvent)
	h.resetModsLocked()
	cb := h.cb.OnKey
	h.mu.Unlock()

	if cb == nil {
		return
	}
	for _, ev := range held {
		cb(ev)
	}
	// 无条件兜底释放 4 个核心修饰键，兼容尚未升级的旧版客户端。
	for _, mod := range []struct {
		mac uint16
		vk  uint32
	}{
		{MacKeyCommand, VKLWin},
		{MacKeyOption, VKLMenu},
		{MacKeyControl, VKLControl},
		{MacKeyShift, VKLShift},
	} {
		cb(proto.KeyEvent{
			SourceOS:   "windows",
			MacKeyCode: mod.mac,
			WinVK:      mod.vk,
			Down:       false,
			Modifiers:  0,
		})
	}
}

func (h *MasterHook) SetRemoteActive(remote bool) {
	if remote {
		h.refreshScreenMetrics()
		h.mu.Lock()
		ax, ay := h.anchorX, h.anchorY
		hwnd := h.coverHwnd
		h.anchorSettled = false
		h.resetModsLocked()
		h.remoteHeldKeys = make(map[uint32]proto.KeyEvent)
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		// 切入远端前释放 Windows 残留修饰键，防止把未松开的快捷键带入 Mac。
		releaseLocalWindowsModifiers()
		if hwnd != 0 {
			procPostMessageWHook.Call(hwnd, wmAppHideCursor, uintptr(ax), uintptr(ay))
		}
		procSetCursorPos.Call(uintptr(ax), uintptr(ay))
		h.remoteActive.Store(true)
	} else {
		h.mu.Lock()
		hwnd := h.coverHwnd
		h.cancelEdgeTimerLocked()
		h.anchorSettled = false
		h.resetModsLocked()
		h.remoteHeldKeys = make(map[uint32]proto.KeyEvent)
		h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
		h.mu.Unlock()
		if hwnd != 0 {
			procPostMessageWHook.Call(hwnd, wmAppShowCursor, 0, 0)
		}
		h.remoteActive.Store(false)
		// 切回本机后清理残留修饰键；若在远端已松开物理左键但 Windows 内核仍残留 VK_LBUTTON（因 WM_LBUTTONUP 被钩子吞掉），
		// 主动补发带标记 LEFTUP 清零内核左键态，防止短暂无法滑边切回远端。
		releaseLocalWindowsModifiers()
		if !h.physicalLeftDown.Load() {
			if st, _, _ := procGetAsyncKeyState.Call(0x01); (st & 0x8000) != 0 {
				in := winMouseInput{
					Type: inputMouse,
					Mi: mouseInput{
						DwFlags:     mouseEventfLeftUp,
						DwExtraInfo: miniKVMInjectedTag,
					},
				}
				procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
			}
		}
	}
}

func (h *MasterHook) WarpToEdge(edge string, normY float64) {
	_, _ = h.WarpToEdgePos(edge, normY)
}

func (h *MasterHook) WarpToEdgePos(edge string, normY float64) (float64, float64) {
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
	if y < h.vTop+12 {
		y = h.vTop + 12
	}
	if y > h.vBottom-12 {
		y = h.vBottom - 12
	}
	h.lastX = x
	h.hasLastX = true
	h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
	h.cancelEdgeTimerLocked()
	h.mu.Unlock()

	procSetCursorPos.Call(uintptr(x), uintptr(y))
	return float64(x), float64(y)
}

func (h *MasterHook) IsLocalLeftButtonDown() bool {
	if h.physicalLeftDown.Load() {
		return true
	}
	ret, _, _ := procGetAsyncKeyState.Call(0x01) // VK_LBUTTON
	return (ret & 0x8000) != 0
}

func (h *MasterHook) LocalCursorPos() (float64, float64) {
	var cur point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
	return float64(cur.X), float64(cur.Y)
}

func (h *MasterHook) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	EnableDPIAwareness()
	// 提升 Windows 系统定时器精度至 1ms，避免 UDP 鼠标节流器退化为 15.6ms (64Hz) 导致副机顿挫。
	if procTimeBeginPeriod.Find() == nil {
		procTimeBeginPeriod.Call(1)
		defer procTimeEndPeriod.Call(1)
	}
	h.refreshScreenMetrics()

	activeMasterHook = h
	defer func() { activeMasterHook = nil }()

	coverHwnd := createCoverWindow()
	h.mu.Lock()
	h.coverHwnd = coverHwnd
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.coverHwnd = 0
		h.mu.Unlock()
		if coverHwnd != 0 {
			procDestroyWindowHook.Call(coverHwnd)
		}
	}()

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
		if coverHwnd != 0 {
			procPostMessageWHook.Call(coverHwnd, wmAppQuitLoop, 0, 0)
		} else {
			procPostQuitMessage.Call(0)
		}
	}()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessageHook.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageWHook.Call(uintptr(unsafe.Pointer(&m)))
	}
	h.SetRemoteActive(false)
	return nil
}

type coverWndClassExW struct {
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

var (
	coverClassOnce sync.Once
	coverWndProcCB uintptr
)

func coverWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmSetCursor:
		// Hide Windows cursor cleanly while anchored at screen center.
		procSetCursor.Call(0)
		return 1
	case wmAppHideCursor:
		ax := int32(wParam)
		ay := int32(lParam)
		procSetWindowPosHook.Call(
			hwnd,
			hwndTopMost,
			uintptr(ax-50),
			uintptr(ay-50),
			100,
			100,
			swpNoActivate|swpShowWindow,
		)
		procShowWindowHook.Call(hwnd, swShowNA)
		procSetCursorPos.Call(uintptr(ax), uintptr(ay))
		return 0
	case wmAppShowCursor:
		procShowWindowHook.Call(hwnd, swHideWin)
		return 0
	case wmAppQuitLoop:
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcWHook.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func createCoverWindow() uintptr {
	hInst, _, _ := procGetModuleHandleWHook.Call(0)
	className, err := syscall.UTF16PtrFromString("MiniKVMCursorCover")
	if err != nil {
		return 0
	}
	coverClassOnce.Do(func() {
		coverWndProcCB = syscall.NewCallback(coverWndProc)
		wc := coverWndClassExW{
			CbSize:        uint32(unsafe.Sizeof(coverWndClassExW{})),
			LpfnWndProc:   coverWndProcCB,
			HInstance:     hInst,
			LpszClassName: className,
		}
		procRegisterClassExWHook.Call(uintptr(unsafe.Pointer(&wc)))
	})
	exStyle := uintptr(wsExTopMost | wsExToolWindow | wsExLayered | wsExNoActivate)
	hwnd, _, _ := procCreateWindowExWHook.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		0,
		uintptr(wsPopup),
		0, 0, 100, 100,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return 0
	}
	// Alpha=1 (0.4% opacity) is visually invisible while still receiving WM_SETCURSOR hit-tests.
	procSetLayeredWinAttr.Call(hwnd, 0, 1, lwaAlpha)
	return hwnd
}

func keyboardHookProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	h := activeMasterHook
	if nCode < 0 || h == nil {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}

	info := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
	// 放行由 MiniKVM 自己注入的修饰键释放事件，不干扰内部状态机。
	if info.DwExtraInfo == miniKVMInjectedTag {
		ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return ret
	}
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
		h.mu.Lock()
		h.resetModsLocked()
		h.mu.Unlock()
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

	// 控远端期间忽略 Windows 中文输入法（如搜狗五笔/微软拼音）合成的 IME 占位键码，
	// 防止无效键码发往 Mac 或干扰键位状态。
	if info.VkCode == vkProcessKey || info.VkCode == vkPacket {
		return 1
	}

	h.mu.Lock()
	act := h.translator.Translate(info.VkCode, down, mods)
	if act.Valid && !act.IsMedia {
		act.Key.SourceOS = "windows"
		act.Key.WinVK = info.VkCode
		if down {
			h.remoteHeldKeys[info.VkCode] = act.Key
		} else {
			delete(h.remoteHeldKeys, info.VkCode)
		}
	} else if !act.Valid {
		rawEv := proto.KeyEvent{
			SourceOS: "windows",
			WinVK:    info.VkCode,
			Down:     down,
		}
		if down {
			h.remoteHeldKeys[info.VkCode] = rawEv
		} else {
			delete(h.remoteHeldKeys, info.VkCode)
		}
	}
	h.mu.Unlock()
	if act.Valid {
		if act.IsMedia && h.cb.OnMediaKey != nil {
			h.cb.OnMediaKey(act.Media)
		} else if !act.IsMedia && h.cb.OnKey != nil {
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

	// 无论当前处于本机还是远端，始终忠实追踪物理鼠标左键真实按压状态。
	// 因为 remoteActive 期间 WM_LBUTTONDOWN 会被钩子吞掉，Windows GetAsyncKeyState 会误报未按下。
	if wParam == wmLButtonDown {
		h.physicalLeftDown.Store(true)
	} else if wParam == wmLButtonUp {
		h.physicalLeftDown.Store(false)
	}

	if !h.remoteActive.Load() {
		if wParam == wmMouseMove && (h.cb.OnEdgeHit != nil || h.cb.OnDragEdgeHit != nil) {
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
		// Drop physically impossible single-tick warp spikes (allow fast flicks on high-DPI mice).
		if dx > 1200 || dx < -1200 || dy > 1200 || dy < -1200 {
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

	// 按住物理鼠标左键拖动撞边时，绝不直接切屏（防止把软件窗口拖丢），改为触发跨屏拖拽探测。
	// 只信任精准追踪的 physicalLeftDown，避免远端松手被钩子吞掉导致 GetAsyncKeyState(VK_LBUTTON) 脏值误拦空手切屏。
	if h.physicalLeftDown.Load() {
		h.cancelEdgeTimerLocked()
		if h.cb.OnDragEdgeHit != nil && now.After(h.dragProbeUntil) {
			h.dragProbeUntil = now.Add(400 * time.Millisecond)
			cb := h.cb.OnDragEdgeHit
			probeX := float64(clampedX)
			probeY := float64(y)
			h.mu.Unlock()
			go cb(side, normY, probeX, probeY)
			return
		}
		h.mu.Unlock()
		return
	}

	if h.cb.OnEdgeHit == nil {
		h.mu.Unlock()
		return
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
	case VKLShift:
		h.lShift = down
		h.mods.Shift = h.lShift || h.rShift
	case VKRShift:
		h.rShift = down
		h.mods.Shift = h.lShift || h.rShift
	case VKLControl:
		h.lCtrl = down
		h.mods.Ctrl = h.lCtrl || h.rCtrl
	case VKRControl:
		h.rCtrl = down
		h.mods.Ctrl = h.lCtrl || h.rCtrl
	case VKLMenu:
		h.lAlt = down
		h.mods.Alt = h.lAlt || h.rAlt
	case VKRMenu:
		h.rAlt = down
		h.mods.Alt = h.lAlt || h.rAlt
	case VKLWin:
		h.lWin = down
		h.mods.Win = h.lWin || h.rWin
	case VKRWin:
		h.rWin = down
		h.mods.Win = h.lWin || h.rWin
	}
}
