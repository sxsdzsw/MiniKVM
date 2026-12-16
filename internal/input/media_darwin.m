#import <AppKit/AppKit.h>
#import <IOKit/hidsystem/ev_keymap.h>
#include <dlfcn.h>

// Posts a macOS system-defined media key event (volume, brightness, mute, play/pause, next, previous).
void mk_post_media_key(int nxKeyType, int down) {
    @autoreleasepool {
        NSInteger flags = down ? 0x0a00 : 0x0b00;
        NSInteger data1 = ((NSInteger)nxKeyType << 16) | flags;
        NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeSystemDefined
                                         location:NSZeroPoint
                                    modifierFlags:flags
                                        timestamp:0
                                     windowNumber:0
                                          context:nil
                                          subtype:8
                                            data1:data1
                                            data2:-1];
        CGEventRef cgEv = [ev CGEvent];
        if (cgEv != NULL) {
            CGEventPost(kCGHIDEventTap, cgEv);
        }
    }
}

// Immediately locks the macOS screen using Apple's login.framework SACLockScreenImmediate.
void mk_lock_screen_now(void) {
    void *handle = dlopen("/System/Library/PrivateFrameworks/login.framework/Versions/Current/login", RTLD_LAZY);
    if (handle != NULL) {
        typedef void (*SACLockScreenImmediateFn)(void);
        SACLockScreenImmediateFn fn = (SACLockScreenImmediateFn)dlsym(handle, "SACLockScreenImmediate");
        if (fn != NULL) {
            fn();
            dlclose(handle);
            return;
        }
        dlclose(handle);
    }

    // Fallback: post Ctrl + Cmd + Q
    CGEventFlags flags = kCGEventFlagMaskControl | kCGEventFlagMaskCommand;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x0C, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x0C, false);
    if (down != NULL) {
        CGEventSetFlags(down, flags);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    if (up != NULL) {
        CGEventSetFlags(up, flags);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

// 检查点击坐标 (x, y) 最顶层命中的可见窗口：
// 若命中系统浮层/菜单栏/Dock (layer > 0) 则不干预；
// 若命中后台普通应用窗口 (layer == 0) 且非当前活跃应用，则立即激活该应用，解决 macOS 合成左键点击后台窗口不置顶的问题。
void mk_activate_window_at(double x, double y) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (list == NULL) {
            return;
        }
        CGPoint pt = CGPointMake(x, y);
        pid_t frontPid = 0;
        NSRunningApplication *frontApp = [NSWorkspace sharedWorkspace].frontmostApplication;
        if (frontApp != nil) {
            frontPid = frontApp.processIdentifier;
        }

        CFIndex count = CFArrayGetCount(list);
        for (CFIndex i = 0; i < count; i++) {
            NSDictionary *info = (__bridge NSDictionary *)CFArrayGetValueAtIndex(list, i);
            if (info == nil) {
                continue;
            }
            NSNumber *alphaNum = info[(id)kCGWindowAlpha];
            if (alphaNum != nil && alphaNum.doubleValue <= 0.01) {
                continue;
            }
            NSDictionary *boundsDict = info[(id)kCGWindowBounds];
            CGRect bounds = CGRectZero;
            if (boundsDict == nil || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &bounds)) {
                continue;
            }
            if (bounds.size.width < 2.0 || bounds.size.height < 2.0 || !CGRectContainsPoint(bounds, pt)) {
                continue;
            }

            NSInteger layer = [info[(id)kCGWindowLayer] integerValue];
            // 命中菜单栏、Dock、弹出菜单、状态栏悬浮窗等高层 UI，交由系统原生处理，不强行激活底层窗口
            if (layer > 0) {
                break;
            }
            // 忽略桌面背景层
            if (layer < 0) {
                continue;
            }

            pid_t pid = (pid_t)[info[(id)kCGWindowOwnerPID] intValue];
            if (pid <= 0) {
                continue;
            }
            if (pid != frontPid) {
                // macOS 14+ 引入了 Cooperative Activation，NSApplicationActivateIgnoringOtherApps 已被弃用且对后台进程无效；
                // 使用辅助功能权限的 kAXFrontmostAttribute 置顶目标应用，并辅以 activateWithOptions:0 双保险。
                AXUIElementRef appElem = AXUIElementCreateApplication(pid);
                if (appElem != NULL) {
                    AXUIElementSetAttributeValue(appElem, kAXFrontmostAttribute, kCFBooleanTrue);
                    CFRelease(appElem);
                }
                NSRunningApplication *target = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
                if (target != nil && !target.active) {
                    [target activateWithOptions:0];
                }
            }
            break;
        }
        CFRelease(list);
    }
}
