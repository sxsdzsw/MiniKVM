//go:build windows

package input

import (
	"sync"
	"time"
	"unsafe"

	"minikvm/internal/proto"
)

var (
	procSendInput    = user32.NewProc("SendInput")
	procGetCursorPos = user32.NewProc("GetCursorPos")
)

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
	_    [8]byte
}

type winKeybdInput struct {
	Type uint32
	_    uint32
	Ki   keybdInput
	_    [16]byte
}

type ClientInjector struct {
	mu                 sync.Mutex
	focused            bool
	activeButton       int
	returnEdge         int // 0=none, 1=left returns to Master, 2=right returns to Master
	returnBlockedUntil time.Time
	savedX             int32
	savedY             int32
	hasSavedPos        bool
	onReturnEdge       func(normY float64)
}

func NewClientInjector() *ClientInjector {
	return &ClientInjector{}
}

func CheckAccessibility(_ bool) bool {
	return true
}

func (c *ClientInjector) SetOnReturnEdge(fn func(normY float64)) {
	c.mu.Lock()
	c.onReturnEdge = fn
	c.mu.Unlock()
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
	c.mu.Lock()
	c.focused = true
	switch masterEdge {
	case "left":
		c.returnEdge = 2
	case "right":
		c.returnEdge = 1
	default:
		c.returnEdge = 0
	}
	c.returnBlockedUntil = time.Now().Add(200 * time.Millisecond)
	hasSaved := c.hasSavedPos
	sx, sy := c.savedX, c.savedY
	c.mu.Unlock()

	vLeft, vTop, vRight, vBottom, vHeight := winVirtualBounds()
	if !viaHotkey {
		if normY < 0 {
			normY = 0
		}
		if normY > 1 {
			normY = 1
		}
		y := vTop + int32(normY*float64(vHeight-1))
		if y < vTop+12 {
			y = vTop + 12
		}
		if y > vBottom-12 {
			y = vBottom - 12
		}
		if masterEdge == "left" {
			procSetCursorPos.Call(uintptr(vRight-40), uintptr(y))
		} else if masterEdge == "right" {
			procSetCursorPos.Call(uintptr(vLeft+40), uintptr(y))
		}
	} else if hasSaved {
		procSetCursorPos.Call(uintptr(sx), uintptr(sy))
	}
}

func (c *ClientInjector) OnFocusLeave() {
	var cur point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
	c.mu.Lock()
	if c.focused {
		c.savedX = cur.X
		c.savedY = cur.Y
		c.hasSavedPos = true
	}
	c.focused = false
	c.activeButton = 0
	c.returnEdge = 0
	c.mu.Unlock()

	_, _, vRight, vBottom, _ := winVirtualBounds()
	procSetCursorPos.Call(uintptr(vRight), uintptr(vBottom))
}

func (c *ClientInjector) MoveRelative(dx, dy int16) {
	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	btn := c.activeButton
	retEdge := c.returnEdge
	allowRet := retEdge != 0 && time.Now().After(c.returnBlockedUntil)
	cb := c.onReturnEdge
	c.mu.Unlock()

	var cur point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
	vLeft, vTop, vRight, vBottom, vHeight := winVirtualBounds()

	nx := cur.X + int32(dx)
	ny := cur.Y + int32(dy)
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
			c.mu.Lock()
			c.focused = false
			c.returnEdge = 0
			c.mu.Unlock()
			procSetCursorPos.Call(uintptr(vRight), uintptr(vBottom))
			if cb != nil {
				cb(normY)
			}
			return
		}
	}

	if nx < vLeft {
		nx = vLeft
	}
	if nx > vRight {
		nx = vRight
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
