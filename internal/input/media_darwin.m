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
