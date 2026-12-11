//go:build darwin

package input

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework AppKit -framework Foundation
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>
#include <stdbool.h>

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

static CGRect mk_all_displays_bounds(void) {
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    if (CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess || count == 0) {
        return CGDisplayBounds(CGMainDisplayID());
    }
    CGRect total = CGDisplayBounds(displays[0]);
    for (uint32_t i = 1; i < count; i++) {
        total = CGRectUnion(total, CGDisplayBounds(displays[i]));
    }
    return total;
}

static void mk_warp_to_entry_edge(int fromRightEdge, double normY) {
    CGRect b = mk_all_displays_bounds();
    if (normY < 0.0) normY = 0.0;
    if (normY > 1.0) normY = 1.0;

    // Place cursor 40px inside the screen and away from extreme top/bottom corner dead-zones.
    double x = fromRightEdge ? (b.origin.x + b.size.width - 40.0) : (b.origin.x + 40.0);
    double y = b.origin.y + normY * (b.size.height - 1.0);
    if (y < b.origin.y + 12.0) y = b.origin.y + 12.0;
    if (y > b.origin.y + b.size.height - 13.0) y = b.origin.y + b.size.height - 13.0;
    CGPoint pt = CGPointMake(x, y);

    CGAssociateMouseAndMouseCursorPosition(true);
    CGWarpMouseCursorPosition(pt);
    CGEventRef ev = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (ev != NULL) {
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_get_cursor_pos(double *outX, double *outY) {
    CGEventRef cur = CGEventCreate(NULL);
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);
    *outX = pt.x;
    *outY = pt.y;
}

static void mk_warp_cursor_abs(double x, double y) {
    CGAssociateMouseAndMouseCursorPosition(true);
    CGWarpMouseCursorPosition(CGPointMake(x, y));
}

// Park inactive Mac cursor at bottom-right corner so the arrow hangs off-screen (visually hidden).
static void mk_hide_cursor_corner(void) {
    CGRect b = mk_all_displays_bounds();
    double maxX = b.origin.x + b.size.width - 1.0;
    double maxY = b.origin.y + b.size.height - 1.0;
    CGWarpMouseCursorPosition(CGPointMake(maxX, maxY));
}

// Moves cursor by (dx, dy). Returns 1 if it crossed the return edge (and sets *outNormY).
// returnEdge: 0=none, 1=left edge returns to Master, 2=right edge returns to Master.
static int mk_move_mouse_relative(int dx, int dy, int buttonDown, int returnEdge, int allowReturn, double *outNormY) {
    CGEventRef cur = CGEventCreate(NULL);
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);

    CGRect bounds = mk_all_displays_bounds();
    double minX = bounds.origin.x;
    double maxX = bounds.origin.x + bounds.size.width - 1.0;
    double minY = bounds.origin.y;
    double maxY = bounds.origin.y + bounds.size.height - 1.0;

    double nx = pt.x + (double)dx;
    double ny = pt.y + (double)dy;

    if (ny < minY) ny = minY;
    if (ny > maxY) ny = maxY;

    // Ignore only extreme 6px top/bottom corners so bottom-area crossing never gets stuck.
    int inCorner = (ny <= minY + 6.0 || ny >= maxY - 6.0);
    double normY = (bounds.size.height > 1.0) ? ((ny - minY) / (bounds.size.height - 1.0)) : 0.5;

    if (allowReturn && !inCorner && buttonDown == 0) {
        if (returnEdge == 2 && nx >= maxX && dx > 0) {
            *outNormY = normY;
            return 1;
        }
        if (returnEdge == 1 && nx <= minX && dx < 0) {
            *outNormY = normY;
            return 1;
        }
    }

    if (nx < minX) nx = minX;
    if (nx > maxX) nx = maxX;

    CGEventType evType = kCGEventMouseMoved;
    CGMouseButton btn = kCGMouseButtonLeft;
    if (buttonDown == 1) {
        evType = kCGEventLeftMouseDragged;
        btn = kCGMouseButtonLeft;
    } else if (buttonDown == 2) {
        evType = kCGEventRightMouseDragged;
        btn = kCGMouseButtonRight;
    }

    CGEventRef ev = CGEventCreateMouseEvent(NULL, evType, CGPointMake(nx, ny), btn);
    if (ev != NULL) {
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaX, dx);
        CGEventSetIntegerValueField(ev, kCGMouseEventDeltaY, dy);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
    return 0;
}

static void mk_mouse_button(int button, int down) {
    CGEventRef cur = CGEventCreate(NULL);
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);

    CGEventType evType = down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp;
    CGMouseButton cgBtn = kCGMouseButtonLeft;
    if (button == 2) {
        evType = down ? kCGEventRightMouseDown : kCGEventRightMouseUp;
        cgBtn = kCGMouseButtonRight;
    } else if (button == 3) {
        evType = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
        cgBtn = kCGMouseButtonCenter;
    }

    CGEventRef ev = CGEventCreateMouseEvent(NULL, evType, pt, cgBtn);
    if (ev != NULL) {
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_mouse_wheel(int dx, int dy) {
    CGEventRef ev = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 2, dy, dx);
    if (ev != NULL) {
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_key_event(uint16_t keycode, int down, uint64_t cgFlags) {
    CGEventRef ev = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, down ? true : false);
    if (ev != NULL) {
        CGEventSetFlags(ev, (CGEventFlags)cgFlags);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

extern void mk_post_media_key(int nxKeyType, int down);
extern void mk_lock_screen_now(void);
*/
import "C"

import (
	"sync"
	"time"

	"minikvm/internal/proto"
)

type ClientInjector struct {
	mu                 sync.Mutex
	focused            bool
	activeButton       int
	returnEdge         int // 0=none, 1=left returns to Master, 2=right returns to Master
	returnBlockedUntil time.Time
	savedX             float64
	savedY             float64
	hasSavedPos        bool
	onReturnEdge       func(normY float64)
}

func NewClientInjector() *ClientInjector {
	return &ClientInjector{}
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

// OnFocusEnter sets up the return edge with a 200ms grace period to prevent instant bounce-back.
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

	if !viaHotkey {
		if masterEdge == "left" {
			C.mk_warp_to_entry_edge(1, C.double(normY))
		} else if masterEdge == "right" {
			C.mk_warp_to_entry_edge(0, C.double(normY))
		}
	} else if hasSaved {
		C.mk_warp_cursor_abs(C.double(sx), C.double(sy))
	}
}

func (c *ClientInjector) OnFocusLeave() {
	var curX, curY C.double
	C.mk_get_cursor_pos(&curX, &curY)
	c.mu.Lock()
	if c.focused {
		c.savedX = float64(curX)
		c.savedY = float64(curY)
		c.hasSavedPos = true
	}
	c.focused = false
	c.activeButton = 0
	c.returnEdge = 0
	c.mu.Unlock()
	C.mk_hide_cursor_corner()
}

func (c *ClientInjector) MoveRelative(dx, dy int16) {
	c.mu.Lock()
	if !c.focused {
		c.mu.Unlock()
		return
	}
	btn := c.activeButton
	retEdge := c.returnEdge
	allowRet := 0
	if retEdge != 0 && time.Now().After(c.returnBlockedUntil) {
		allowRet = 1
	}
	cb := c.onReturnEdge
	c.mu.Unlock()

	var outNormY C.double
	crossed := C.mk_move_mouse_relative(C.int(dx), C.int(dy), C.int(btn), C.int(retEdge), C.int(allowRet), &outNormY)
	if crossed != 0 && cb != nil {
		c.mu.Lock()
		c.focused = false
		c.returnEdge = 0
		c.mu.Unlock()
		C.mk_hide_cursor_corner()
		cb(float64(outNormY))
	}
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

	down := 0
	if ev.Down {
		down = 1
	}
	C.mk_mouse_button(C.int(ev.Button), C.int(down))
}

func (c *ClientInjector) MouseWheel(ev proto.MouseWheelEvent) {
	C.mk_mouse_wheel(C.int(ev.DX), C.int(ev.DY))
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
