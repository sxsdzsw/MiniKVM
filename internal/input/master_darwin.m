#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreFoundation/CoreFoundation.h>
#include <stdint.h>

extern int goDarwinMasterEvent(
    int evType,
    double x, double y,
    int64_t dx, int64_t dy,
    int button, int down,
    uint16_t keycode, uint64_t flags,
    double minX, double minY, double maxX, double maxY
);

static CFMachPortRef gEventTap = NULL;
static CFRunLoopRef gTapRunLoop = NULL;
static CGRect gCachedBounds = {{0, 0}, {0, 0}};
static CFAbsoluteTime gCachedBoundsAt = 0.0;

static CGRect mk_master_display_bounds_force(void) {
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
    gCachedBounds = total;
    gCachedBoundsAt = CFAbsoluteTimeGetCurrent();
    return total;
}

// 缓存显示器边界，避免在每次高频鼠标事件中都触发 CGGetActiveDisplayList IPC
static CGRect mk_master_display_bounds(void) {
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    if (gCachedBoundsAt > 0.0 && (now - gCachedBoundsAt) < 2.0 && gCachedBounds.size.width > 0) {
        return gCachedBounds;
    }
    return mk_master_display_bounds_force();
}

static CGEventRef masterTapCallback(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *userInfo) {
    (void)proxy;
    (void)userInfo;

    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (gEventTap != NULL) {
            CGEventTapEnable(gEventTap, true);
        }
        return event;
    }

    // 放行 MiniKVM 跨屏拖拽模块自己注入的合成事件，防止重入边缘探测。
    if (CGEventGetIntegerValueField(event, kCGEventSourceUserData) == 0x4D4B444E) {
        return event;
    }

    CGRect b = mk_master_display_bounds();
    double minX = b.origin.x;
    double minY = b.origin.y;
    double maxX = b.origin.x + b.size.width - 1.0;
    double maxY = b.origin.y + b.size.height - 1.0;

    CGPoint pt = CGEventGetLocation(event);
    int64_t dx = 0, dy = 0;
    int btn = 0, down = 0;
    uint16_t keycode = 0;
    uint64_t flags = (uint64_t)CGEventGetFlags(event);
    int kind = 0;

    switch (type) {
    case kCGEventMouseMoved:
        kind = 1;
        dx = CGEventGetIntegerValueField(event, kCGMouseEventDeltaX);
        dy = CGEventGetIntegerValueField(event, kCGMouseEventDeltaY);
        break;
    case kCGEventLeftMouseDragged:
        kind = 1;
        btn = 1;
        dx = CGEventGetIntegerValueField(event, kCGMouseEventDeltaX);
        dy = CGEventGetIntegerValueField(event, kCGMouseEventDeltaY);
        break;
    case kCGEventRightMouseDragged:
    case kCGEventOtherMouseDragged:
        kind = 1;
        btn = 2;
        dx = CGEventGetIntegerValueField(event, kCGMouseEventDeltaX);
        dy = CGEventGetIntegerValueField(event, kCGMouseEventDeltaY);
        break;
    case kCGEventLeftMouseDown:
        kind = 2; btn = 1; down = 1; break;
    case kCGEventLeftMouseUp:
        kind = 2; btn = 1; down = 0; break;
    case kCGEventRightMouseDown:
        kind = 2; btn = 2; down = 1; break;
    case kCGEventRightMouseUp:
        kind = 2; btn = 2; down = 0; break;
    case kCGEventOtherMouseDown:
        kind = 2; btn = 3; down = 1; break;
    case kCGEventOtherMouseUp:
        kind = 2; btn = 3; down = 0; break;
    case kCGEventScrollWheel:
        kind = 3;
        dy = CGEventGetIntegerValueField(event, kCGScrollWheelEventDeltaAxis1);
        dx = CGEventGetIntegerValueField(event, kCGScrollWheelEventDeltaAxis2);
        break;
    case kCGEventKeyDown:
        kind = 4; down = 1;
        keycode = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
        break;
    case kCGEventKeyUp:
        kind = 4; down = 0;
        keycode = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
        break;
    case kCGEventFlagsChanged:
        kind = 5;
        keycode = (uint16_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
        break;
    default:
        return event;
    }

    int swallow = goDarwinMasterEvent(kind, pt.x, pt.y, dx, dy, btn, down, keycode, flags, minX, minY, maxX, maxY);
    if (swallow != 0) {
        return NULL;
    }
    return event;
}

void mk_master_set_remote_cursor(int remote) {
    if (remote) {
        CGRect b = mk_master_display_bounds();
        CGWarpMouseCursorPosition(CGPointMake(b.origin.x + b.size.width - 1.0, b.origin.y + b.size.height - 1.0));
        CGAssociateMouseAndMouseCursorPosition(false);
    } else {
        CGAssociateMouseAndMouseCursorPosition(true);
    }
}

void mk_master_warp_to_edge_pos(int isRight, double normY, double *outX, double *outY) {
    CGRect b = mk_master_display_bounds();
    if (normY < 0.0) normY = 0.0;
    if (normY > 1.0) normY = 1.0;
    double x = isRight ? (b.origin.x + b.size.width - 40.0) : (b.origin.x + 40.0);
    double y = b.origin.y + normY * (b.size.height - 1.0);
    CGAssociateMouseAndMouseCursorPosition(true);
    CGWarpMouseCursorPosition(CGPointMake(x, y));
    if (outX != NULL) *outX = x;
    if (outY != NULL) *outY = y;
}

void mk_master_warp_to_edge(int isRight, double normY) {
    mk_master_warp_to_edge_pos(isRight, normY, NULL, NULL);
}

int mk_master_is_left_down(void) {
    return CGEventSourceButtonState(kCGEventSourceStateHIDSystemState, kCGMouseButtonLeft) ? 1 : 0;
}

void mk_master_cursor_pos(double *outX, double *outY) {
    CGEventRef cur = CGEventCreate(NULL);
    if (cur == NULL) {
        if (outX) *outX = 0;
        if (outY) *outY = 0;
        return;
    }
    CGPoint pt = CGEventGetLocation(cur);
    CFRelease(cur);
    if (outX) *outX = pt.x;
    if (outY) *outY = pt.y;
}

int mk_master_run_tap(void) {
    CGEventMask mask =
        CGEventMaskBit(kCGEventMouseMoved) |
        CGEventMaskBit(kCGEventLeftMouseDragged) |
        CGEventMaskBit(kCGEventRightMouseDragged) |
        CGEventMaskBit(kCGEventOtherMouseDragged) |
        CGEventMaskBit(kCGEventLeftMouseDown) |
        CGEventMaskBit(kCGEventLeftMouseUp) |
        CGEventMaskBit(kCGEventRightMouseDown) |
        CGEventMaskBit(kCGEventRightMouseUp) |
        CGEventMaskBit(kCGEventOtherMouseDown) |
        CGEventMaskBit(kCGEventOtherMouseUp) |
        CGEventMaskBit(kCGEventScrollWheel) |
        CGEventMaskBit(kCGEventKeyDown) |
        CGEventMaskBit(kCGEventKeyUp) |
        CGEventMaskBit(kCGEventFlagsChanged);

    gEventTap = CGEventTapCreate(
        kCGHIDEventTap,
        kCGHeadInsertEventTap,
        kCGEventTapOptionDefault,
        mask,
        masterTapCallback,
        NULL
    );
    if (gEventTap == NULL) {
        return -1;
    }

    CFRunLoopSourceRef src = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, gEventTap, 0);
    gTapRunLoop = CFRunLoopGetCurrent();
    CFRunLoopAddSource(gTapRunLoop, src, kCFRunLoopCommonModes);
    CGEventTapEnable(gEventTap, true);

    CFRunLoopRun();

    CGAssociateMouseAndMouseCursorPosition(true);
    CGEventTapEnable(gEventTap, false);
    CFRunLoopRemoveSource(gTapRunLoop, src, kCFRunLoopCommonModes);
    CFRelease(src);
    CFRelease(gEventTap);
    gEventTap = NULL;
    gTapRunLoop = NULL;
    return 0;
}

void mk_master_stop_tap(void) {
    if (gTapRunLoop != NULL) {
        CFRunLoopStop(gTapRunLoop);
    }
}
