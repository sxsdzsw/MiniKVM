#import <AppKit/AppKit.h>
#import <IOKit/hidsystem/ev_keymap.h>

// Posts a macOS system-defined media key event (volume, mute, play/pause, next, previous).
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
