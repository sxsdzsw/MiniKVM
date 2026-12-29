//go:build darwin

package input

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework AppKit -framework Foundation
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>
#include <dispatch/dispatch.h>
#include <stdbool.h>

static CGEventSourceRef mk_event_source(void) {
    static CGEventSourceRef src = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
        if (src == NULL) {
            src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        }
        if (src != NULL) {
            CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
        }
    });
    return src;
}

static int mk_check_accessibility(int prompt) {
    if (prompt) {
        const void *keys[] = { kAXTrustedCheckOptionPrompt };
        const void *vals[] = { kCFBooleanTrue };
        CFDictionaryRef opts = CFDictionaryCreate(
            kCFAllocatorDefault, keys, vals, 1,
            &kCFTypeDictionaryKeyCallBacks,
            &kCFTypeDictionaryValueCallBacks
        );
        Boolean trusted = AXIsProcessTrustedWithOptions(opts);
        CFRelease(opts);
        return trusted ? 1 : 0;
    }
    return AXIsProcessTrusted() ? 1 : 0;
}

static void mk_get_displays_bounds(double *minX, double *minY, double *maxX, double *maxY) {
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    CGRect total;
    if (CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess || count == 0) {
        total = CGDisplayBounds(CGMainDisplayID());
    } else {
        total = CGDisplayBounds(displays[0]);
        for (uint32_t i = 1; i < count; i++) {
            total = CGRectUnion(total, CGDisplayBounds(displays[i]));
        }
    }
    *minX = total.origin.x;
    *minY = total.origin.y;
    *maxX = total.origin.x + total.size.width - 1.0;
    *maxY = total.origin.y + total.size.height - 1.0;
}

static void mk_get_cursor_pos(double *outX, double *outY) {
    CGEventRef cur = CGEventCreate(NULL);
    if (cur == NULL) {
        *outX = 0;
        *outY = 0;
        return;
    }
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);
    *outX = pt.x;
    *outY = pt.y;
}

static void mk_warp_cursor_abs(double x, double y, int postMove) {
    CGPoint pt = CGPointMake(x, y);
    CGEventSourceRef src = mk_event_source();
    if (src != NULL) {
        CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
    }
    CGAssociateMouseAndMouseCursorPosition(true);
    CGWarpMouseCursorPosition(pt);
    if (postMove) {
        CGEventRef ev = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
        if (ev != NULL) {
            CGEventPost(kCGHIDEventTap, ev);
            CFRelease(ev);
        }
    }
}

// 仅执行单次异步 CGEventPost，不再回读系统光标位置或查询显示器边界，彻底避免异步竞态吃位移与 WindowServer 阻塞。
static void mk_post_mouse_move(double nx, double ny, int dx, int dy, int buttonDown, int64_t eventNum, uint64_t modFlags) {
    CGEventType evType = kCGEventMouseMoved;
    CGMouseButton btn = kCGMouseButtonLeft;
    int64_t btnNum = 0;
    if (buttonDown == 1) {
        evType = kCGEventLeftMouseDragged;
        btn = kCGMouseButtonLeft;
        btnNum = 0;
    } else if (buttonDown == 2) {
        evType = kCGEventRightMouseDragged;
        btn = kCGMouseButtonRight;
        btnNum = 1;
    } else if (buttonDown == 3) {
        evType = kCGEventOtherMouseDragged;
        btn = kCGMouseButtonCenter;
        btnNum = 2;
    }

    CGEventRef ev = CGEventCreateMouseEvent(mk_event_source(), evType, CGPointMake(nx, ny), btn);
    if (ev != NULL) {
        CGEventSetFlags(ev, (CGEventFlags)modFlags);
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaX, dx);
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaY, dy);
        if (buttonDown != 0) {
            CGEventSetIntegerValueField(ev, kCGMouseEventButtonNumber, btnNum);
            if (eventNum > 0) {
                CGEventSetIntegerValueField(ev, kCGMouseEventNumber, eventNum);
            }
            CGEventSetDoubleValueField(ev, kCGMouseEventPressure, 1.0);
        }
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_mouse_button_at(int button, int down, double x, double y, int clickState, int64_t eventNum, uint64_t modFlags) {
    CGEventType evType = down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp;
    CGMouseButton cgBtn = kCGMouseButtonLeft;
    int64_t btnNum = 0;
    if (button == 2) {
        evType = down ? kCGEventRightMouseDown : kCGEventRightMouseUp;
        cgBtn = kCGMouseButtonRight;
        btnNum = 1;
    } else if (button == 3) {
        evType = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
        cgBtn = kCGMouseButtonCenter;
        btnNum = 2;
    }

    CGEventRef ev = CGEventCreateMouseEvent(mk_event_source(), evType, CGPointMake(x, y), cgBtn);
    if (ev != NULL) {
        CGEventSetFlags(ev, (CGEventFlags)modFlags);
        CGEventSetIntegerValueField(ev, kCGMouseEventButtonNumber, btnNum);
        if (eventNum > 0) {
            CGEventSetIntegerValueField(ev, kCGMouseEventNumber, eventNum);
        }
        if (clickState > 0) {
            CGEventSetIntegerValueField(ev, kCGMouseEventClickState, clickState);
        }
        CGEventSetDoubleValueField(ev, kCGMouseEventPressure, down ? 1.0 : 0.0);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_mouse_wheel(int dx, int dy, uint64_t modFlags) {
    CGEventRef ev = CGEventCreateScrollWheelEvent(mk_event_source(), kCGScrollEventUnitLine, 2, dy, dx);
    if (ev != NULL) {
        CGEventSetFlags(ev, (CGEventFlags)modFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_key_event(uint16_t keycode, int down, uint64_t cgFlags) {
    CGEventRef ev = CGEventCreateKeyboardEvent(mk_event_source(), (CGKeyCode)keycode, down ? true : false);
    if (ev != NULL) {
        CGEventSetFlags(ev, (CGEventFlags)cgFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

// macOS 原生修饰键事件使用 kCGEventFlagsChanged，可被系统与中文输入法准确识别，
// 且在传入 cgFlags=0 时能够彻底清零 WindowServer 会话级修饰键掩码。
static void mk_modifier_event(uint16_t keycode, uint64_t cgFlags) {
    CGEventRef ev = CGEventCreateKeyboardEvent(mk_event_source(), (CGKeyCode)keycode, false);
    if (ev != NULL) {
        CGEventSetType(ev, kCGEventFlagsChanged);
        CGEventSetFlags(ev, (CGEventFlags)cgFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

extern void mk_post_media_key(int nxKeyType, int down);
extern void mk_lock_screen_now(void);
extern void mk_activate_window_at(double x, double y);
*/
import "C"

import (
	"math"
	"sync"
	"time"

	"minikvm/internal/proto"
)

const (
	// 连续移动期间直接信任本地虚拟坐标；仅在静默超过该时间后重新同步一次系统坐标（兼容用户碰本地触控板）。
	cursorResyncIdleDuration = 200 * time.Millisecond
	doubleClickWindow        = 450 * time.Millisecond
	doubleClickMaxDistPx     = 6.0
	// 点击防抖死区：按下后短时间内微小位移不合成 LeftMouseDragged，防止晚到 UDP 包或手抖把单击程序坞/菜单栏变成拖拽。
	clickDragThresholdPx     = 5.0
	clickDragGraceDuration   = 80 * time.Millisecond
	menuBarSingleClickHeight = 32.0
	dockSingleClickHeight    = 96.0
)

type ClientInjector struct {
	mu                 sync.Mutex
	focused            bool
	activeButton       int
	activeEventNum     int64
	nextEventNum       int64
	activeModFlags     uint64
	heldKeys           map[uint16]bool
	returnEdge         int // 0=none, 1=left returns to Master, 2=right returns to Master
	returnBlockedUntil time.Time

	// 点击防抖状态：防止按住左键瞬间微位移把单击变成拖拽
	pressX      float64
	pressY      float64
	pressAt     time.Time
	dragStarted bool

	// 本地维护的虚拟光标坐标与缓存显示器边界，消除高频移动时的同步 WindowServer IPC
	curX       float64
	curY       float64
	hasCurPos  bool
	lastMoveAt time.Time
	minX       float64
	minY       float64
	maxX       float64
	maxY       float64
	hasBounds  bool

	// 连续点击计数，用于正确合成 macOS 双击/三击事件
	lastClickBtn   proto.MouseButton
	lastClickAt    time.Time
	lastClickX     float64
	lastClickY     float64
	lastClickCount int

	savedX           float64
	savedY           float64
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

func CheckAccessibility(prompt bool) bool {
	p := 0
	if prompt {
		p = 1
	}
	return C.mk_check_accessibility(C.int(p)) != 0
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

// SetDragButtonActive marks the left mouse button as held while a target-side native drag session is running.
func (c *ClientInjector) SetDragButtonActive(active bool) {
	c.mu.Lock()
	if active {
		c.activeButton = 1
		c.dragStarted = true
		c.nextEventNum++
		if c.nextEventNum <= 0 {
			c.nextEventNum = 1
		}
		c.activeEventNum = c.nextEventNum
	} else if c.activeButton == 1 {
		c.activeButton = 0
		c.dragStarted = false
	}
	c.mu.Unlock()
}

func (c *ClientInjector) CurrentCursorPos() (float64, float64) {
	c.mu.Lock()
	if c.hasCurPos {
		x, y := c.curX, c.curY
		c.mu.Unlock()
		return x, y
	}
	c.mu.Unlock()
	var rx, ry C.double
	C.mk_get_cursor_pos(&rx, &ry)
	return float64(rx), float64(ry)
}

// LeaveForDragHandoff cleanly exits Client focus after a cross-screen drag handoff to Master.
func (c *ClientInjector) LeaveForDragHandoff() {
	c.mu.Lock()
	hasBounds := c.hasBounds
	hideX, hideY := c.maxX, c.maxY
	held := c.drainHeldKeysLocked()
	c.focused = false
	c.activeButton = 0
	c.dragStarted = false
	c.activeModFlags = 0
	c.returnEdge = 0
	c.hasCurPos = false
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	c.mu.Unlock()

	releaseAllInputs(held, 1, hideX, hideY)
	if !hasBounds {
		_, _, hideX, hideY = c.refreshBounds()
	}
	C.mk_warp_cursor_abs(C.double(hideX), C.double(hideY), 0)
}

func (c *ClientInjector) refreshBounds() (minX, minY, maxX, maxY float64) {
	var cMinX, cMinY, cMaxX, cMaxY C.double
	C.mk_get_displays_bounds(&cMinX, &cMinY, &cMaxX, &cMaxY)
	return float64(cMinX), float64(cMinY), float64(cMaxX), float64(cMaxY)
}

// releaseAllInputs 仿照 Deskflow 机制：无条件释放所有已按下的普通键、鼠标键以及
// 全部 8 个左右修饰键，防止切屏或断连后 macOS 残留 Cmd/Ctrl/Option/Shift 状态。
func releaseAllInputs(heldKeys []uint16, activeBtn int, x, y float64) {
	if activeBtn != 0 {
		C.mk_mouse_button_at(C.int(activeBtn), 0, C.double(x), C.double(y), 1, 0, 0)
	}
	for _, code := range heldKeys {
		C.mk_key_event(C.uint16_t(code), 0, 0)
	}
	allModCodes := []uint16{
		MacKeyCommand, 0x36, // Left / Right Command
		MacKeyOption, 0x3D,  // Left / Right Option
		MacKeyControl, 0x3E, // Left / Right Control
		MacKeyShift, 0x3C,   // Left / Right Shift
	}
	for _, code := range allModCodes {
		C.mk_modifier_event(C.uint16_t(code), 0)
	}
}

func (c *ClientInjector) drainHeldKeysLocked() []uint16 {
	if len(c.heldKeys) == 0 {
		return nil
	}
	keys := make([]uint16, 0, len(c.heldKeys))
	for code := range c.heldKeys {
		keys = append(keys, code)
	}
	c.heldKeys = make(map[uint16]bool)
	return keys
}

// OnFocusEnter sets up the return edge with a 200ms grace period to prevent instant bounce-back.
func (c *ClientInjector) OnFocusEnter(masterEdge string, normY float64, viaHotkey bool) {
	minX, minY, maxX, maxY := c.refreshBounds()

	if normY < 0.0 {
		normY = 0.0
	}
	if normY > 1.0 {
		normY = 1.0
	}

	c.mu.Lock()
	c.focused = true
	prevBtn := c.activeButton
	prevX, prevY := c.curX, c.curY
	c.activeButton = 0
	c.dragStarted = false
	c.activeModFlags = 0
	held := c.drainHeldKeysLocked()
	c.minX, c.minY, c.maxX, c.maxY = minX, minY, maxX, maxY
	c.hasBounds = true
	switch masterEdge {
	case "left":
		c.returnEdge = 2
	case "right":
		c.returnEdge = 1
	default:
		c.returnEdge = 0
	}
	c.returnBlockedUntil = time.Now().Add(200 * time.Millisecond)
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	hasSaved := c.hasSavedPos
	sx, sy := c.savedX, c.savedY
	c.mu.Unlock()

	// 进入 Mac 屏幕前无条件清零所有修饰键和残留按键，避免沿用异常会话标志。
	releaseAllInputs(held, prevBtn, prevX, prevY)

	var targetX, targetY float64
	var needWarp bool
	var postMove int

	if !viaHotkey && (masterEdge == "left" || masterEdge == "right") {
		if masterEdge == "left" {
			targetX = maxX - 39.0
		} else {
			targetX = minX + 40.0
		}
		if targetX < minX {
			targetX = minX
		}
		if targetX > maxX {
			targetX = maxX
		}
		height := maxY - minY
		targetY = minY + normY*height
		if targetY < minY+12.0 {
			targetY = minY + 12.0
		}
		if targetY > maxY-12.0 {
			targetY = maxY - 12.0
		}
		needWarp = true
		postMove = 1
	} else if viaHotkey && hasSaved {
		targetX, targetY = sx, sy
		needWarp = true
		postMove = 1
	} else {
		var cx, cy C.double
		C.mk_get_cursor_pos(&cx, &cy)
		targetX, targetY = float64(cx), float64(cy)
	}

	if needWarp {
		C.mk_warp_cursor_abs(C.double(targetX), C.double(targetY), C.int(postMove))
	}

	c.mu.Lock()
	c.curX = targetX
	c.curY = targetY
	c.hasCurPos = true
	c.lastMoveAt = time.Now()
	c.mu.Unlock()
}

func (c *ClientInjector) OnFocusLeave() {
	c.mu.Lock()
	wasFocused := c.focused
	hasPos := c.hasCurPos
	cx, cy := c.curX, c.curY
	hasBounds := c.hasBounds
	hideX, hideY := c.maxX, c.maxY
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
	c.dragStarted = false
	c.activeModFlags = 0
	c.returnEdge = 0
	c.hasCurPos = false
	c.suppressReturnEdge = false
	c.suppressReturnUntil = time.Time{}
	c.mu.Unlock()

	// 离开 Mac 屏幕时无条件释放所有修饰键、普通键和鼠标按键。
	releaseAllInputs(held, prevBtn, cx, cy)
	if !wasFocused {
		return
	}
	if !hasPos {
		var rx, ry C.double
		C.mk_get_cursor_pos(&rx, &ry)
		c.mu.Lock()
		c.savedX = float64(rx)
		c.savedY = float64(ry)
		c.hasSavedPos = true
		c.mu.Unlock()
	}
	if !hasBounds {
		_, _, hideX, hideY = c.refreshBounds()
	}
	C.mk_warp_cursor_abs(C.double(hideX), C.double(hideY), 0)
}

func (c *ClientInjector) MoveRelative(dx, dy int16) {
	now := time.Now()

	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	needBounds := !c.hasBounds
	needSyncPos := !c.hasCurPos || (c.activeButton == 0 && !c.lastMoveAt.IsZero() && now.Sub(c.lastMoveAt) > cursorResyncIdleDuration)
	c.mu.Unlock()

	if needBounds {
		minX, minY, maxX, maxY := c.refreshBounds()
		c.mu.Lock()
		c.minX, c.minY, c.maxX, c.maxY = minX, minY, maxX, maxY
		c.hasBounds = true
		c.mu.Unlock()
	}
	if needSyncPos {
		var rx, ry C.double
		C.mk_get_cursor_pos(&rx, &ry)
		c.mu.Lock()
		if !c.focused {
			c.mu.Unlock()
			return
		}
		c.curX = float64(rx)
		c.curY = float64(ry)
		c.hasCurPos = true
		c.mu.Unlock()
	}

	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	minX, minY, maxX, maxY := c.minX, c.minY, c.maxX, c.maxY
	btn := c.activeButton
	evNum := c.activeEventNum
	modFlags := c.activeModFlags
	retEdge := c.returnEdge
	if c.suppressReturnEdge && !c.suppressReturnUntil.IsZero() && now.After(c.suppressReturnUntil) {
		c.suppressReturnEdge = false
		c.suppressReturnUntil = time.Time{}
	}
	allowRet := retEdge != 0 && !c.suppressReturnEdge && now.After(c.returnBlockedUntil)
	cb := c.onReturnEdge

	nx := c.curX + float64(dx)
	ny := c.curY + float64(dy)
	if ny < minY {
		ny = minY
	}
	if ny > maxY {
		ny = maxY
	}

	inCorner := ny <= minY+6.0 || ny >= maxY-6.0
	normY := 0.5
	if maxY > minY {
		normY = (ny - minY) / (maxY - minY)
	}

	if allowRet && !inCorner && btn == 0 {
		if (retEdge == 2 && nx >= maxX && dx > 0) || (retEdge == 1 && nx <= minX && dx < 0) {
			held := c.drainHeldKeysLocked()
			c.focused = false
			c.activeModFlags = 0
			c.returnEdge = 0
			c.hasCurPos = false
			c.mu.Unlock()
			releaseAllInputs(held, 0, nx, ny)
			C.mk_warp_cursor_abs(C.double(maxX), C.double(maxY), 0)
			if cb != nil {
				cb(normY)
			}
			return
		}
	} else if allowRet && !inCorner && btn == 1 {
		if (retEdge == 2 && nx >= maxX && dx > 0) || (retEdge == 1 && nx <= minX && dx < 0) {
			dragCb := c.onDragReturnEdge
			if dragCb != nil && now.After(c.dragProbeUntil) {
				c.dragProbeUntil = now.Add(400 * time.Millisecond)
				probeX := nx
				if probeX < minX {
					probeX = minX
				}
				if probeX > maxX {
					probeX = maxX
				}
				// 先把虚拟坐标与系统真实光标贴齐边缘，避免快速甩边时真实光标停在屏内几十像素处导致捕获窗打空。
				c.curX = probeX
				c.curY = ny
				c.lastMoveAt = now
				c.dragStarted = true
				c.mu.Unlock()
				C.mk_post_mouse_move(C.double(probeX), C.double(ny), C.int(dx), C.int(dy), C.int(btn), C.int64_t(evNum), C.uint64_t(modFlags))
				go dragCb(normY, probeX, ny)
				return
			}
		}
	}

	if nx < minX {
		nx = minX
	}
	if nx > maxX {
		nx = maxX
	}
	c.curX = nx
	c.curY = ny
	c.lastMoveAt = now

	// 点击防抖死区：按下后短时间内微小移动不立刻触发 Dragged，避免晚到的 UDP 位移包或手抖把单击程序坞/菜单栏变成拖拽。
	if btn != 0 && !c.dragStarted {
		dist := math.Hypot(nx-c.pressX, ny-c.pressY)
		if dist <= clickDragThresholdPx && now.Sub(c.pressAt) < clickDragGraceDuration {
			c.mu.Unlock()
			return
		}
		c.dragStarted = true
	}
	c.mu.Unlock()

	C.mk_post_mouse_move(C.double(nx), C.double(ny), C.int(dx), C.int(dy), C.int(btn), C.int64_t(evNum), C.uint64_t(modFlags))
}

func (c *ClientInjector) MouseButton(ev proto.MouseButtonEvent) {
	now := time.Now()

	c.mu.Lock()
	needSyncPos := ev.Down && (!c.hasCurPos || (!c.lastMoveAt.IsZero() && now.Sub(c.lastMoveAt) > cursorResyncIdleDuration))
	needBounds := !c.hasBounds
	c.mu.Unlock()

	if needBounds {
		minX, minY, maxX, maxY := c.refreshBounds()
		c.mu.Lock()
		c.minX, c.minY, c.maxX, c.maxY = minX, minY, maxX, maxY
		c.hasBounds = true
		c.mu.Unlock()
	}
	if needSyncPos {
		var rx, ry C.double
		C.mk_get_cursor_pos(&rx, &ry)
		c.mu.Lock()
		c.curX = float64(rx)
		c.curY = float64(ry)
		c.hasCurPos = true
		c.lastMoveAt = now
		c.mu.Unlock()
	}

	var x, y float64
	var clickState int
	var eventNum int64
	var modFlags uint64
	var shouldActivateBg bool

	c.mu.Lock()
	x, y = c.curX, c.curY
	modFlags = c.activeModFlags

	if ev.Down {
		switch ev.Button {
		case proto.MouseLeft:
			c.activeButton = 1
		case proto.MouseRight:
			c.activeButton = 2
		case proto.MouseMiddle:
			c.activeButton = 3
		}
		c.nextEventNum++
		if c.nextEventNum <= 0 {
			c.nextEventNum = 1
		}
		c.activeEventNum = c.nextEventNum
		eventNum = c.activeEventNum
		c.pressX = x
		c.pressY = y
		c.pressAt = now
		c.dragStarted = false

		// 顶部菜单栏与底部程序坞区域固定为单击计数 1，避免连续点击图标时变成 clickState=2/3 被系统状态栏忽略。
		inSystemBar := c.hasBounds && (y <= c.minY+menuBarSingleClickHeight || y >= c.maxY-dockSingleClickHeight)
		if !inSystemBar &&
			c.lastClickBtn == ev.Button &&
			now.Sub(c.lastClickAt) <= doubleClickWindow &&
			math.Abs(x-c.lastClickX) <= doubleClickMaxDistPx &&
			math.Abs(y-c.lastClickY) <= doubleClickMaxDistPx {
			c.lastClickCount++
			if c.lastClickCount > 3 {
				c.lastClickCount = 1
			}
		} else {
			c.lastClickCount = 1
		}
		c.lastClickBtn = ev.Button
		c.lastClickAt = now
		c.lastClickX = x
		c.lastClickY = y
		clickState = c.lastClickCount

		// 普通左键点击且未按住 Command 时，先检查是否命中后台应用窗口并置顶激活。
		if ev.Button == proto.MouseLeft && (modFlags&uint64(C.kCGEventFlagMaskCommand)) == 0 {
			shouldActivateBg = true
		}
	} else {
		// 若未进入拖拽态，抬起坐标与按下坐标保持严格一致，确保形成干净的单击事件。
		if !c.dragStarted && c.activeButton != 0 {
			x, y = c.pressX, c.pressY
		}
		eventNum = c.activeEventNum
		c.activeButton = 0
		c.dragStarted = false
		if c.lastClickBtn == ev.Button && c.lastClickCount > 0 {
			clickState = c.lastClickCount
		} else {
			clickState = 1
		}
	}
	c.mu.Unlock()

	if shouldActivateBg {
		C.mk_activate_window_at(C.double(x), C.double(y))
	}

	down := 0
	if ev.Down {
		down = 1
	}
	C.mk_mouse_button_at(C.int(ev.Button), C.int(down), C.double(x), C.double(y), C.int(clickState), C.int64_t(eventNum), C.uint64_t(modFlags))
}

func (c *ClientInjector) MouseWheel(ev proto.MouseWheelEvent) {
	c.mu.Lock()
	modFlags := c.activeModFlags
	c.mu.Unlock()
	C.mk_mouse_wheel(C.int(ev.DX), C.int(ev.DY), C.uint64_t(modFlags))
}

func (c *ClientInjector) KeyEvent(ev proto.KeyEvent) {
	var flags uint64
	if ev.Modifiers&proto.ModShift != 0 {
		flags |= uint64(C.kCGEventFlagMaskShift)
	}
	if ev.Modifiers&proto.ModControl != 0 {
		flags |= uint64(C.kCGEventFlagMaskControl)
	}
	if ev.Modifiers&proto.ModOption != 0 {
		flags |= uint64(C.kCGEventFlagMaskAlternate)
	}
	if ev.Modifiers&proto.ModCommand != 0 {
		flags |= uint64(C.kCGEventFlagMaskCommand)
	}

	isModifier := false
	var modFlagsAfter uint64

	c.mu.Lock()
	switch ev.MacKeyCode {
	case MacKeyShift, 0x3C:
		isModifier = true
		if ev.Down {
			c.activeModFlags |= uint64(C.kCGEventFlagMaskShift)
		} else {
			c.activeModFlags &^= uint64(C.kCGEventFlagMaskShift)
		}
		modFlagsAfter = c.activeModFlags
	case MacKeyControl, 0x3E:
		isModifier = true
		if ev.Down {
			c.activeModFlags |= uint64(C.kCGEventFlagMaskControl)
		} else {
			c.activeModFlags &^= uint64(C.kCGEventFlagMaskControl)
		}
		modFlagsAfter = c.activeModFlags
	case MacKeyOption, 0x3D:
		isModifier = true
		if ev.Down {
			c.activeModFlags |= uint64(C.kCGEventFlagMaskAlternate)
		} else {
			c.activeModFlags &^= uint64(C.kCGEventFlagMaskAlternate)
		}
		modFlagsAfter = c.activeModFlags
	case MacKeyCommand, 0x36:
		isModifier = true
		if ev.Down {
			c.activeModFlags |= uint64(C.kCGEventFlagMaskCommand)
		} else {
			c.activeModFlags &^= uint64(C.kCGEventFlagMaskCommand)
		}
		modFlagsAfter = c.activeModFlags
	default:
		// 普通键事件绝不覆盖 c.activeModFlags，防止语义快捷键（如 Win+Tab -> Ctrl+Up）
		// 把硬编码修饰键残留在 c.activeModFlags 中导致后续鼠标点击一直带 Cmd/Ctrl。
		if ev.Down {
			if c.heldKeys == nil {
				c.heldKeys = make(map[uint16]bool)
			}
			c.heldKeys[ev.MacKeyCode] = true
		} else {
			delete(c.heldKeys, ev.MacKeyCode)
		}
	}
	c.mu.Unlock()

	if isModifier {
		C.mk_modifier_event(C.uint16_t(ev.MacKeyCode), C.uint64_t(modFlagsAfter))
		return
	}

	down := 0
	if ev.Down {
		down = 1
	}
	C.mk_key_event(C.uint16_t(ev.MacKeyCode), C.int(down), C.uint64_t(flags))
}

func (c *ClientInjector) MediaKey(ev proto.MediaKeyEvent) {
	down := 0
	if ev.Down {
		down = 1
	}
	C.mk_post_media_key(C.int(ev.NXKeyType), C.int(down))
}

func (c *ClientInjector) LockScreen() {
	C.mk_lock_screen_now()
}
