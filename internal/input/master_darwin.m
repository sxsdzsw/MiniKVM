#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreFoundation/CoreFoundation.h>
#include <dispatch/dispatch.h>
#include <dlfcn.h>
#include <math.h>
#include <stdint.h>

extern int goDarwinMasterEvent(
    int evType,
    double x, double y,
    int64_t dx, int64_t dy,
    int button, int down,
    uint16_t keycode, uint64_t flags,
    double minX, double minY, double maxX, double maxY
);

typedef uint32_t MKCGSConnectionID;
typedef MKCGSConnectionID (*MKCGSDefaultConnectionFn)(void);
typedef CGError (*MKCGSSetConnectionPropertyFn)(
    MKCGSConnectionID cid,
    MKCGSConnectionID targetCID,
    CFStringRef key,
    CFTypeRef value
);

static CFMachPortRef gEventTap = NULL;
static CFRunLoopRef gTapRunLoop = NULL;
static CGRect gCachedBounds = {{0, 0}, {0, 0}};
static CGRect gCachedDisplays[16];
static uint32_t gCachedDisplayCount = 0;
static CFAbsoluteTime gCachedBoundsAt = 0.0;

static volatile int gRemoteActive = 0;
static volatile int gCursorHidden = 0;
static CGPoint gRemoteAnchor = {0, 0};
static CFAbsoluteTime gRemoteEnteredAt = 0.0;

// 允许后台进程控制 macOS 系统光标可见性（Deskflow / Synergy 通用机制）。
static void mk_enable_background_cursor_control(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        MKCGSDefaultConnectionFn getConn =
            (MKCGSDefaultConnectionFn)dlsym(RTLD_DEFAULT, "_CGSDefaultConnection");
        MKCGSSetConnectionPropertyFn setProp =
            (MKCGSSetConnectionPropertyFn)dlsym(RTLD_DEFAULT, "CGSSetConnectionProperty");
        if (getConn != NULL && setProp != NULL) {
            MKCGSConnectionID cid = getConn();
            setProp(cid, cid, CFSTR("SetsCursorInBackground"), kCFBooleanTrue);
        }
    });
}

static void mk_apply_cursor_hidden(int hide) {
    if (hide) {
        if (!gCursorHidden) {
            mk_enable_background_cursor_control();
            CGDisplayHideCursor(kCGNullDirectDisplay);
            gCursorHidden = 1;
        }
    } else {
        if (gCursorHidden) {
            CGDisplayShowCursor(kCGNullDirectDisplay);
            gCursorHidden = 0;
        }
    }
}

static CGRect mk_master_display_bounds_force(void) {
    CGDirectDisplayID displays[16];
    uint32_t count = 0;
    CGRect total;
    if (CGGetActiveDisplayList(16, displays, &count) != kCGErrorSuccess || count == 0) {
        total = CGDisplayBounds(CGMainDisplayID());
        gCachedDisplays[0] = total;
        gCachedDisplayCount = 1;
    } else {
        if (count > 16) {
            count = 16;
        }
        gCachedDisplayCount = count;
        gCachedDisplays[0] = CGDisplayBounds(displays[0]);
        total = gCachedDisplays[0];
        for (uint32_t i = 1; i < count; i++) {
            gCachedDisplays[i] = CGDisplayBounds(displays[i]);
            total = CGRectUnion(total, gCachedDisplays[i]);
        }
    }
    gCachedBounds = total;
    gCachedBoundsAt = CFAbsoluteTimeGetCurrent();
    return total;
}

// 缓存显示器边界，避免在每次高频鼠标事件中都触发 CGGetActiveDisplayList IPC。
static CGRect mk_master_display_bounds(void) {
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    if (gCachedBoundsAt > 0.0 && (now - gCachedBoundsAt) < 2.0 && gCachedBounds.size.width > 0) {
        return gCachedBounds;
    }
    return mk_master_display_bounds_force();
}

// 查找包含指定点（或距离最近）的显示器边界，确保多屏纵坐标比例按当前屏幕精确映射。
static CGRect mk_display_bounds_for_point(CGPoint pt) {
    CGRect total = mk_master_display_bounds();
    if (gCachedDisplayCount == 0) {
        return total;
    }
    for (uint32_t i = 0; i < gCachedDisplayCount; i++) {
        CGRect r = gCachedDisplays[i];
        if (pt.x >= r.origin.x - 2.0 && pt.x <= r.origin.x + r.size.width + 2.0 &&
            pt.y >= r.origin.y - 2.0 && pt.y <= r.origin.y + r.size.height + 2.0) {
            return r;
        }
    }
    return total;
}

// 查找最左或最右外边缘对应的显示器边界，用于从副机返回 Mac 时精确还原纵坐标。
static CGRect mk_display_bounds_for_edge(int isRight) {
    CGRect total = mk_master_display_bounds();
    if (gCachedDisplayCount == 0) {
        return total;
    }
    CGRect best = gCachedDisplays[0];
    for (uint32_t i = 1; i < gCachedDisplayCount; i++) {
        CGRect r = gCachedDisplays[i];
        if (isRight) {
            if ((r.origin.x + r.size.width) > (best.origin.x + best.size.width)) {
                best = r;
            }
        } else {
            if (r.origin.x < best.origin.x) {
                best = r;
            }
        }
    }
    return best;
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

    CGRect total = mk_master_display_bounds();
    CGPoint pt = CGEventGetLocation(event);
    CGRect curDisplay = mk_display_bounds_for_point(pt);

    double minX = total.origin.x;
    double maxX = total.origin.x + total.size.width - 1.0;
    double minY = curDisplay.origin.y;
    double maxY = curDisplay.origin.y + curDisplay.size.height - 1.0;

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

    // 远端控制期间：屏蔽刚切入瞬间 warp 引发的虚假大位移，并在系统恢复光标关联时强行钉回锚点。
    if (kind == 1 && gRemoteActive) {
        CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
        if ((now - gRemoteEnteredAt) < 0.06 && (llabs(dx) > 180 || llabs(dy) > 180)) {
            dx = 0;
            dy = 0;
        }
        if (fabs(pt.x - gRemoteAnchor.x) > 1.0 || fabs(pt.y - gRemoteAnchor.y) > 1.0) {
            CGAssociateMouseAndMouseCursorPosition(false);
            CGWarpMouseCursorPosition(gRemoteAnchor);
        }
    }

    int swallow = goDarwinMasterEvent(kind, pt.x, pt.y, dx, dy, btn, down, keycode, flags, minX, minY, maxX, maxY);
    if (swallow != 0) {
        return NULL;
    }
    return event;
}

void mk_master_set_remote_cursor(int remote) {
    CGEventSourceSetLocalEventsSuppressionInterval(NULL, 0.0);
    if (remote) {
        CGRect mainB = CGDisplayBounds(CGMainDisplayID());
        // 将锚点固定在主屏中心，彻底避开 macOS 四角触发角与 Dock。
        gRemoteAnchor = CGPointMake(
            mainB.origin.x + floor(mainB.size.width * 0.5),
            mainB.origin.y + floor(mainB.size.height * 0.5)
        );
        gRemoteEnteredAt = CFAbsoluteTimeGetCurrent();
        gRemoteActive = 1;
        CGAssociateMouseAndMouseCursorPosition(false);
        CGWarpMouseCursorPosition(gRemoteAnchor);
        mk_apply_cursor_hidden(1);
    } else {
        gRemoteActive = 0;
        CGAssociateMouseAndMouseCursorPosition(true);
        mk_apply_cursor_hidden(0);
    }
}

void mk_master_warp_to_edge_pos(int isRight, double normY, double *outX, double *outY) {
    CGRect edgeB = mk_display_bounds_for_edge(isRight);
    if (normY < 0.0) normY = 0.0;
    if (normY > 1.0) normY = 1.0;
    double x = isRight ? (edgeB.origin.x + edgeB.size.width - 12.0) : (edgeB.origin.x + 12.0);
    double y = edgeB.origin.y + normY * (edgeB.size.height - 1.0);
    if (y < edgeB.origin.y + 8.0) y = edgeB.origin.y + 8.0;
    if (y > edgeB.origin.y + edgeB.size.height - 9.0) y = edgeB.origin.y + edgeB.size.height - 9.0;

    gRemoteActive = 0;
    CGEventSourceSetLocalEventsSuppressionInterval(NULL, 0.0);
    CGAssociateMouseAndMouseCursorPosition(true);
    mk_apply_cursor_hidden(0);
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
    mk_enable_background_cursor_control();
    CGEventSourceSetLocalEventsSuppressionInterval(NULL, 0.0);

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

    gRemoteActive = 0;
    CGAssociateMouseAndMouseCursorPosition(true);
    mk_apply_cursor_hidden(0);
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
