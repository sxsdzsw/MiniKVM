//go:build windows

package input

import (
	"sync"
	"syscall"
	"time"
	"unsafe"

	"minikvm/internal/proto"
	"minikvm/internal/unlock"
)

var (
	procSendInput           = user32.NewProc("SendInput")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

var (
	enumMonMu sync.Mutex
	enumMons  []winRect
)

var enumMonitorCallback = syscall.NewCallback(func(hMon uintptr, _ uintptr, _ uintptr, _ uintptr) uintptr {
	var mi monitorInfo
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if r != 0 {
		enumMons = append(enumMons, mi.RcMonitor)
	}
	return 1
})

// winEdgeMonitorBounds 返回最左或最右边缘所在显示器的像素边界，
// 避免多屏高度不一致时按虚拟桌面外接矩形映射导致纵坐标偏移。
func winEdgeMonitorBounds(pickLeft bool, fallbackLeft, fallbackTop, fallbackRight, fallbackBottom int32) (mLeft, mTop, mRight, mBottom, mHeight int32) {
	enumMonMu.Lock()
	enumMons = enumMons[:0]
	procEnumDisplayMonitors.Call(0, 0, enumMonitorCallback, 0)
	mons := append([]winRect(nil), enumMons...)
	enumMonMu.Unlock()

	if len(mons) == 0 {
		return fallbackLeft, fallbackTop, fallbackRight, fallbackBottom, fallbackBottom - fallbackTop + 1
	}
	best := mons[0]
	for _, r := range mons[1:] {
		if pickLeft {
			if r.Left < best.Left {
				best = r
			}
		} else {
			if r.Right > best.Right {
				best = r
			}
		}
	}
	mLeft = best.Left
	mTop = best.Top
	mRight = best.Right - 1
	mBottom = best.Bottom - 1
	mHeight = best.Bottom - best.Top
	if mHeight < 1 {
		return fallbackLeft, fallbackTop, fallbackRight, fallbackBottom, fallbackBottom - fallbackTop + 1
	}
	return mLeft, mTop, mRight, mBottom, mHeight
}

const (
	inputMouse    uint32 = 0
	inputKeyboard uint32 = 1

	mouseEventfMove        uint32 = 0x0001
	mouseEventfLeftDown    uint32 = 0x0002
	mouseEventfLeftUp      uint32 = 0x0004
	mouseEventfRightDown   uint32 = 0x0008
	mouseEventfRightUp     uint32 = 0x0010
	mouseEventfMiddleDown  uint32 = 0x0020
	mouseEventfMiddleUp    uint32 = 0x0040
	mouseEventfWheel       uint32 = 0x0800
	mouseEventfHWheel      uint32 = 0x1000
	mouseEventfVirtualDesk uint32 = 0x4000
	mouseEventfAbsolute    uint32 = 0x8000

	keyEventfExtendedKey uint32 = 0x0001
	keyEventfKeyUp       uint32 = 0x0002
)

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

// winInput matches Win32 INPUT struct on amd64 (40 bytes total: 4-byte type + 4-byte pad + 32-byte union).
type winMouseInput struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

type winKeybdInput struct {
	Type uint32
	_    uint32
	Ki   keybdInput
	_    [8]byte
}

var (
	_ [40]byte = [unsafe.Sizeof(winMouseInput{})]byte{}
	_ [40]byte = [unsafe.Sizeof(winKeybdInput{})]byte{}
)

const (
	// 连续移动期间直接信任本地虚拟坐标；仅在静默超过该时间后重新同步一次系统坐标。
	winCursorResyncIdleDuration = 200 * time.Millisecond
)

type ClientInjector struct {
	mu                 sync.Mutex
	focused            bool
	activeButton       int
	heldKeys           map[uint16]bool
	returnEdge         int // 0=none, 1=left returns to Master, 2=right returns to Master
	returnBlockedUntil time.Time

	// 本地维护虚拟光标坐标与缓存屏幕边界，避免高频移动时每次 GetCursorPos / GetSystemMetrics
	curX       int32
	curY       int32
	hasCurPos  bool
	lastMoveAt time.Time
	vLeft      int32
	vTop       int32
	vRight     int32
	vBottom    int32
	vHeight    int32
	hasBounds  bool

	savedX           int32
	savedY           int32
	hasSavedPos      bool
	onReturnEdge        func(normY float64)
	onDragReturnEdge    func(normY, screenX, screenY float64)
	dragProbeUntil      time.Time
	suppressReturnEdge  bool
	suppressReturnUntil time.Time
}

func NewClientInjector() *ClientInjector {
	return &ClientInjector{
		heldKeys: make(map[uint16]bool),
	}
}

func (c *ClientInjector) drainHeldKeysLocked() []uint16 {
	if len(c.heldKeys) == 0 {
		return nil
	}
	keys := make([]uint16, 0, len(c.heldKeys))
	for vk := range c.heldKeys {
		keys = append(keys, vk)
	}
	c.heldKeys = make(map[uint16]bool)
	return keys
}

func releaseWinClientInputs(heldVKs []uint16, activeBtn int) {
	if activeBtn != 0 {
		var flag uint32
		switch activeBtn {
		case 1:
			flag = mouseEventfLeftUp
		case 2:
			flag = mouseEventfRightUp
		case 3:
			flag = mouseEventfMiddleUp
		}
		if flag != 0 {
			in := winMouseInput{Type: inputMouse, Mi: mouseInput{DwFlags: flag}}
			procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
	}
	for _, vk := range heldVKs {
		sendWinVK(vk, false)
	}
	for _, vk := range []uint16{
		uint16(VKLShift), uint16(VKRShift),
		uint16(VKLControl), uint16(VKRControl),
		uint16(VKLMenu), uint16(VKRMenu),
		uint16(VKLWin), uint16(VKRWin),
	} {
		sendWinVK(vk, false)
	}
}

func CheckAccessibility(_ bool) bool {
	return true
}

func (c *ClientInjector) SetOnReturnEdge(fn func(normY float64)) {
	c.mu.Lock()
	c.onReturnEdge = fn
	c.mu.Unlock()
}

func (c *ClientInjector) SetOnDragReturnEdge(fn func(normY, screenX, screenY float64)) {
	c.mu.Lock()
	c.onDragReturnEdge = fn
	c.mu.Unlock()
}

// SetSuppressReturnEdge 在接收跨屏拖放期间抑制空手回边弹回，自带 35s 硬上限，绝不永久困死鼠标。
func (c *ClientInjector) SetSuppressReturnEdge(suppress bool) {
	c.mu.Lock()
	c.suppressReturnEdge = suppress
	if suppress {
		c.suppressReturnUntil = time.Now().Add(35 * time.Second)
	} else {
		c.suppressReturnUntil = time.Time{}
	}
	c.mu.Unlock()
}

func (c *ClientInjector) SetDragButtonActive(active bool) {
	c.mu.Lock()
	if active {
		c.activeButton = 1
	} else if c.activeButton == 1 {
		c.activeButton = 0
	}
	c.mu.Unlock()
}

func (c *ClientInjector) CurrentCursorPos() (float64, float64) {
	c.mu.Lock()
	if c.hasCurPos {
		x, y := float64(c.curX), float64(c.curY)
		c.mu.Unlock()
		return x, y
	}
	c.mu.Unlock()
	var cur point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
	return float64(cur.X), float64(cur.Y)
}

func (c *ClientInjector) LeaveForDragHandoff() {
	c.mu.Lock()
	hasBounds := c.hasBounds
	vRight, vBottom := c.vRight, c.vBottom
	held := c.drainHeldKeysLocked()
	c.focused = false
	c.activeButton = 0
	c.returnEdge = 0
	c.hasCurPos = false
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	c.mu.Unlock()

	releaseWinClientInputs(held, 1)
	if !hasBounds {
		_, _, vRight, vBottom, _ = winVirtualBounds()
	}
	procSetCursorPos.Call(uintptr(vRight), uintptr(vBottom))
}

func winVirtualBounds() (vLeft, vTop, vRight, vBottom, vHeight int32) {
	l, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	t, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	vLeft = int32(l)
	vTop = int32(t)
	vRight = vLeft + int32(w) - 1
	vBottom = vTop + int32(h) - 1
	vHeight = int32(h)
	return
}

func (c *ClientInjector) OnFocusEnter(masterEdge string, normY float64, viaHotkey bool) {
	vLeft, vTop, vRight, vBottom, vHeight := winVirtualBounds()

	c.mu.Lock()
	// 先暂停接收相对移动，待释放残留按键并完成 SetCursorPos 定位后再一次性激活，避免首帧 UDP 竞态覆盖纵坐标。
	c.focused = false
	prevBtn := c.activeButton
	c.activeButton = 0
	held := c.drainHeldKeysLocked()
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	hasSaved := c.hasSavedPos
	sx, sy := c.savedX, c.savedY
	c.mu.Unlock()

	releaseWinClientInputs(held, prevBtn)

	var retEdge int
	switch masterEdge {
	case "left":
		retEdge = 2
	case "right":
		retEdge = 1
	default:
		retEdge = 0
	}

	var targetX, targetY int32
	var needWarp bool
	if !viaHotkey && (masterEdge == "left" || masterEdge == "right") {
		if normY < 0 {
			normY = 0
		}
		if normY > 1 {
			normY = 1
		}
		enterLeft := masterEdge == "right"
		mLeft, mTop, mRight, mBottom, mHeight := winEdgeMonitorBounds(enterLeft, vLeft, vTop, vRight, vBottom)
		y := mTop + int32(normY*float64(mHeight-1))
		if y < mTop+8 {
			y = mTop + 8
		}
		if y > mBottom-8 {
			y = mBottom - 8
		}
		if enterLeft {
			targetX, targetY = mLeft+12, y
		} else {
			targetX, targetY = mRight-12, y
		}
		needWarp = true
	} else if viaHotkey && hasSaved {
		targetX, targetY = sx, sy
		needWarp = true
	} else {
		var cur point
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
		targetX, targetY = cur.X, cur.Y
	}

	if needWarp {
		procSetCursorPos.Call(uintptr(targetX), uintptr(targetY))
	}

	c.mu.Lock()
	c.vLeft, c.vTop, c.vRight, c.vBottom, c.vHeight = vLeft, vTop, vRight, vBottom, vHeight
	c.hasBounds = true
	c.returnEdge = retEdge
	c.returnBlockedUntil = time.Now().Add(200 * time.Millisecond)
	c.curX = targetX
	c.curY = targetY
	c.hasCurPos = true
	c.lastMoveAt = time.Now()
	c.focused = true
	c.mu.Unlock()
}

func (c *ClientInjector) OnFocusLeave() {
	c.mu.Lock()
	wasFocused := c.focused
	hasPos := c.hasCurPos
	cx, cy := c.curX, c.curY
	hasBounds := c.hasBounds
	vRight, vBottom := c.vRight, c.vBottom
	prevBtn := c.activeButton
	held := c.drainHeldKeysLocked()
	if !wasFocused && len(held) == 0 && prevBtn == 0 {
		c.mu.Unlock()
		return
	}
	if wasFocused && hasPos {
		c.savedX = cx
		c.savedY = cy
		c.hasSavedPos = true
	}
	c.focused = false
	c.activeButton = 0
	c.returnEdge = 0
	c.hasCurPos = false
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	c.mu.Unlock()

	releaseWinClientInputs(held, prevBtn)
	if !wasFocused {
		return
	}

	if !hasPos {
		var cur point
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
		c.mu.Lock()
		c.savedX = cur.X
		c.savedY = cur.Y
		c.hasSavedPos = true
		c.mu.Unlock()
	}

	if !hasBounds {
		_, _, vRight, vBottom, _ = winVirtualBounds()
	}
	procSetCursorPos.Call(uintptr(vRight), uintptr(vBottom))
}

func (c *ClientInjector) MoveRelative(dx, dy int16) {
	now := time.Now()

	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	needBounds := !c.hasBounds
	needSyncPos := !c.hasCurPos || (!c.lastMoveAt.IsZero() && now.Sub(c.lastMoveAt) > winCursorResyncIdleDuration)
	c.mu.Unlock()

	if needBounds {
		vLeft, vTop, vRight, vBottom, vHeight := winVirtualBounds()
		c.mu.Lock()
		c.vLeft, c.vTop, c.vRight, c.vBottom, c.vHeight = vLeft, vTop, vRight, vBottom, vHeight
		c.hasBounds = true
		c.mu.Unlock()
	}
	if needSyncPos {
		var cur point
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
		c.mu.Lock()
		if !c.focused {
			c.mu.Unlock()
			return
		}
		c.curX = cur.X
		c.curY = cur.Y
		c.hasCurPos = true
		c.mu.Unlock()
	}

	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	vLeft, vTop, vRight, vBottom, vHeight := c.vLeft, c.vTop, c.vRight, c.vBottom, c.vHeight
	btn := c.activeButton
	retEdge := c.returnEdge
	if c.suppressReturnEdge && !c.suppressReturnUntil.IsZero() && now.After(c.suppressReturnUntil) {
		c.suppressReturnEdge = false
		c.suppressReturnUntil = time.Time{}
	}
	allowRet := retEdge != 0 && !c.suppressReturnEdge && now.After(c.returnBlockedUntil)
	cb := c.onReturnEdge

	nx := c.curX + int32(dx)
	ny := c.curY + int32(dy)
	if ny < vTop {
		ny = vTop
	}
	if ny > vBottom {
		ny = vBottom
	}

	inCorner := ny <= vTop+cornerDeadZonePx || ny >= vBottom-cornerDeadZonePx
	normY := 0.5
	if vHeight > 1 {
		normY = float64(ny-vTop) / float64(vHeight-1)
	}

	if allowRet && !inCorner && btn == 0 {
		if (retEdge == 2 && nx >= vRight && dx > 0) || (retEdge == 1 && nx <= vLeft && dx < 0) {
			held := c.drainHeldKeysLocked()
			c.focused = false
			c.returnEdge = 0
			c.hasCurPos = false
			c.mu.Unlock()
			_, mTop, _, _, mHeight := winEdgeMonitorBounds(retEdge == 1, vLeft, vTop, vRight, vBottom)
			if mHeight > 1 {
				normY = float64(ny-mTop) / float64(mHeight-1)
				if normY < 0 {
					normY = 0
				} else if normY > 1 {
					normY = 1
				}
			}
			releaseWinClientInputs(held, 0)
			procSetCursorPos.Call(uintptr(vRight), uintptr(vBottom))
			if cb != nil {
				cb(normY)
			}
			return
		}
	} else if allowRet && !inCorner && btn == 1 {
		if (retEdge == 2 && nx >= vRight && dx > 0) || (retEdge == 1 && nx <= vLeft && dx < 0) {
			dragCb := c.onDragReturnEdge
			if dragCb != nil && now.After(c.dragProbeUntil) {
				c.dragProbeUntil = now.Add(400 * time.Millisecond)
				probeX := nx
				if probeX < vLeft {
					probeX = vLeft
				}
				if probeX > vRight {
					probeX = vRight
				}
				c.curX = probeX
				c.curY = ny
				c.lastMoveAt = now
				c.mu.Unlock()
				procSetCursorPos.Call(uintptr(probeX), uintptr(ny))
				go dragCb(normY, float64(probeX), float64(ny))
				return
			}
		}
	}

	if nx < vLeft {
		nx = vLeft
	}
	if nx > vRight {
		nx = vRight
	}
	c.curX = nx
	c.curY = ny
	c.lastMoveAt = now
	c.mu.Unlock()

	// 若 Windows 正处于锁屏或 UAC 安全桌面且已安装 SYSTEM 后台服务，自动转发至安全桌面注入。
	if unlock.TryForwardSecureInput(unlock.SecureInputMsg{Op: "mouse_move", DX: int32(dx), DY: int32(dy)}) {
		return
	}

	if btn != 0 {
		// 拖拽期间使用绝对坐标 SendInput 驱动 OLE DoDragDrop 图标与 DragOver 实时刷新。
		vW := vRight - vLeft
		vH := vBottom - vTop
		if vW > 0 && vH > 0 {
			absX := int32(float64(nx-vLeft) * 65535.0 / float64(vW))
			absY := int32(float64(ny-vTop) * 65535.0 / float64(vH))
			in := winMouseInput{
				Type: inputMouse,
				Mi: mouseInput{
					Dx:      absX,
					Dy:      absY,
					DwFlags: mouseEventfMove | mouseEventfAbsolute | mouseEventfVirtualDesk,
				},
			}
			procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
			return
		}
	}
	procSetCursorPos.Call(uintptr(nx), uintptr(ny))
}

func (c *ClientInjector) MouseButton(ev proto.MouseButtonEvent) {
	c.mu.Lock()
	if ev.Down {
		if ev.Button == proto.MouseLeft {
			c.activeButton = 1
		} else if ev.Button == proto.MouseRight {
			c.activeButton = 2
		}
	} else {
		c.activeButton = 0
	}
	c.mu.Unlock()

	if unlock.TryForwardSecureInput(unlock.SecureInputMsg{Op: "mouse_btn", Button: uint8(ev.Button), Down: ev.Down}) {
		return
	}

	var flag uint32
	switch ev.Button {
	case proto.MouseLeft:
		if ev.Down {
			flag = mouseEventfLeftDown
		} else {
			flag = mouseEventfLeftUp
		}
	case proto.MouseRight:
		if ev.Down {
			flag = mouseEventfRightDown
		} else {
			flag = mouseEventfRightUp
		}
	case proto.MouseMiddle:
		if ev.Down {
			flag = mouseEventfMiddleDown
		} else {
			flag = mouseEventfMiddleUp
		}
	default:
		return
	}
	in := winMouseInput{
		Type: inputMouse,
		Mi:   mouseInput{DwFlags: flag},
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (c *ClientInjector) MouseWheel(ev proto.MouseWheelEvent) {
	if unlock.TryForwardSecureInput(unlock.SecureInputMsg{Op: "mouse_wheel", DX: ev.DX, DY: ev.DY}) {
		return
	}
	if ev.DY != 0 {
		in := winMouseInput{
			Type: inputMouse,
			Mi: mouseInput{
				MouseData: uint32(int32(ev.DY) * 120),
				DwFlags:   mouseEventfWheel,
			},
		}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	if ev.DX != 0 {
		in := winMouseInput{
			Type: inputMouse,
			Mi: mouseInput{
				MouseData: uint32(int32(ev.DX) * 120),
				DwFlags:   mouseEventfHWheel,
			},
		}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
}

func (c *ClientInjector) KeyEvent(ev proto.KeyEvent) {
	vk := ev.WinVK
	if vk == 0 {
		if mapped, ok := MapMacKeyToWinVK(ev.MacKeyCode); ok {
			vk = mapped
		} else {
			return
		}
	}
	c.mu.Lock()
	if ev.Down {
		if c.heldKeys == nil {
			c.heldKeys = make(map[uint16]bool)
		}
		c.heldKeys[uint16(vk)] = true
	} else {
		delete(c.heldKeys, uint16(vk))
	}
	c.mu.Unlock()
	if unlock.TryForwardSecureInput(unlock.SecureInputMsg{Op: "key", VK: uint16(vk), Down: ev.Down}) {
		return
	}
	sendWinVK(uint16(vk), ev.Down)
}

func (c *ClientInjector) MediaKey(ev proto.MediaKeyEvent) {
	var vk uint16
	switch ev.NXKeyType {
	case NXKeyTypeSoundUp:
		vk = uint16(VKVolUp)
	case NXKeyTypeSoundDown:
		vk = uint16(VKVolDown)
	case NXKeyTypeMute:
		vk = uint16(VKVolMute)
	case NXKeyTypePlay:
		vk = uint16(VKMediaPlay)
	case NXKeyTypeNext:
		vk = uint16(VKMediaNext)
	case NXKeyTypePrevious:
		vk = uint16(VKMediaPrev)
	default:
		return
	}
	sendWinVK(vk, ev.Down)
}

func (c *ClientInjector) LockScreen() {
	LockWorkStation()
}

func sendWinVK(vk uint16, down bool) {
	var flags uint32
	if !down {
		flags |= keyEventfKeyUp
	}
	switch uint32(vk) {
	case VKLeft, VKRight, VKUp, VKDown, VKHome, VKEnd, VKPageUp, VKPageDown, VKDelete, VKRControl, VKRMenu, VKLWin, VKRWin:
		flags |= keyEventfExtendedKey
	}
	in := winKeybdInput{
		Type: inputKeyboard,
		Ki: keybdInput{
			WVk:     vk,
			DwFlags: flags,
		},
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}
