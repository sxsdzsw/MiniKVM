//go:build darwin

package input

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework AppKit -framework Foundation
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>

static void mk_move_mouse_relative(int dx, int dy, int buttonDown) {
    CGEventRef cur = CGEventCreate(NULL);
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);

    CGRect bounds = CGDisplayBounds(CGMainDisplayID());
    double nx = pt.x + (double)dx;
    double ny = pt.y + (double)dy;
    if (nx < bounds.origin.x) nx = bounds.origin.x;
    if (ny < bounds.origin.y) ny = bounds.origin.y;
    if (nx > bounds.origin.x + bounds.size.width - 1) nx = bounds.origin.x + bounds.size.width - 1;
    if (ny > bounds.origin.y + bounds.size.height - 1) ny = bounds.origin.y + bounds.size.height - 1;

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
*/
import "C"

import (
	"sync"

	"minikvm/internal/proto"
)

// ClientInjector injects keyboard, mouse, and NX_KEYTYPE media events on macOS.
type ClientInjector struct {
	mu           sync.Mutex
	activeButton int // 0=none, 1=left, 2=right
}

func NewClientInjector() *ClientInjector {
	return &ClientInjector{}
}

func (c *ClientInjector) MoveRelative(dx, dy int16) {
	c.mu.Lock()
	btn := c.activeButton
	c.mu.Unlock()
	C.mk_move_mouse_relative(C.int(dx), C.int(dy), C.int(btn))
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
