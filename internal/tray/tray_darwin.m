#import <AppKit/AppKit.h>

extern void goTrayOnOpenUI(void);
extern void goTrayOnSessionLock(void);
extern void goTrayOnSessionUnlock(void);
extern void goTrayOnQuit(void);

@interface MiniKVMTrayDelegate : NSObject
@property (strong) NSStatusItem *statusItem;
@property (strong) NSMenuItem *statusMenuItem;
- (void)handleOpenUI:(id)sender;
- (void)handleQuit:(id)sender;
- (void)handleScreenLocked:(NSNotification *)note;
- (void)handleScreenUnlocked:(NSNotification *)note;
@end

@implementation MiniKVMTrayDelegate
- (void)handleOpenUI:(id)sender {
    goTrayOnOpenUI();
}
- (void)handleQuit:(id)sender {
    goTrayOnQuit();
    [NSApp terminate:nil];
}
- (void)handleScreenLocked:(NSNotification *)note {
    (void)note;
    goTrayOnSessionLock();
}
- (void)handleScreenUnlocked:(NSNotification *)note {
    (void)note;
    goTrayOnSessionUnlock();
}
@end

static MiniKVMTrayDelegate *gTrayDelegate = nil;

// Crisp 18x18pt Retina template icon for macOS menu bar (auto-adapts to Light/Dark menu bar).
static NSImage *mk_create_menubar_icon(BOOL active) {
    NSSize size = NSMakeSize(22.0, 18.0);
    NSImage *img = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [[NSColor blackColor] setStroke];
        [[NSColor blackColor] setFill];

        // Left monitor outline
        NSBezierPath *leftMon = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(1.0, 4.5, 9.0, 9.5) xRadius:1.6 yRadius:1.6];
        [leftMon setLineWidth:1.4];
        [leftMon stroke];
        // Left stand
        NSBezierPath *leftStand = [NSBezierPath bezierPath];
        [leftStand setLineWidth:1.4];
        [leftStand setLineCapStyle:NSLineCapStyleRound];
        [leftStand moveToPoint:NSMakePoint(5.5, 4.5)];
        [leftStand lineToPoint:NSMakePoint(5.5, 2.3)];
        [leftStand moveToPoint:NSMakePoint(3.4, 2.2)];
        [leftStand lineToPoint:NSMakePoint(7.6, 2.2)];
        [leftStand stroke];

        // Right monitor outline
        NSBezierPath *rightMon = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(12.0, 4.5, 9.0, 9.5) xRadius:1.6 yRadius:1.6];
        [rightMon setLineWidth:1.4];
        if (active) {
            [[NSColor colorWithWhite:0.0 alpha:0.25] setFill];
            [rightMon fill];
            [[NSColor blackColor] setFill];
        }
        [rightMon stroke];
        // Right stand
        NSBezierPath *rightStand = [NSBezierPath bezierPath];
        [rightStand setLineWidth:1.4];
        [rightStand setLineCapStyle:NSLineCapStyleRound];
        [rightStand moveToPoint:NSMakePoint(16.5, 4.5)];
        [rightStand lineToPoint:NSMakePoint(16.5, 2.3)];
        [rightStand moveToPoint:NSMakePoint(14.4, 2.2)];
        [rightStand lineToPoint:NSMakePoint(18.6, 2.2)];
        [rightStand stroke];

        // Crossing flow arc + pointer arrow from left monitor to right monitor
        NSBezierPath *arc = [NSBezierPath bezierPath];
        [arc setLineWidth:1.4];
        [arc setLineCapStyle:NSLineCapStyleRound];
        [arc moveToPoint:NSMakePoint(6.2, 9.2)];
        [arc curveToPoint:NSMakePoint(15.2, 9.8)
            controlPoint1:NSMakePoint(9.2, 11.4)
            controlPoint2:NSMakePoint(12.5, 11.4)];
        [arc stroke];

        // Small crisp arrow head / pointer on right screen
        NSBezierPath *ptr = [NSBezierPath bezierPath];
        [ptr moveToPoint:NSMakePoint(14.4, 11.6)];
        [ptr lineToPoint:NSMakePoint(17.8, 9.4)];
        [ptr lineToPoint:NSMakePoint(14.6, 7.6)];
        [ptr closePath];
        [ptr fill];

        // Active indicator dot at top-right when remote control is active
        if (active) {
            NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(18.0, 14.5, 3.0, 3.0)];
            [dot fill];
        }
        return YES;
    }];
    [img setTemplate:YES];
    return img;
}

void mk_tray_run(const char* title, const char* statusText) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];

        gTrayDelegate = [[MiniKVMTrayDelegate alloc] init];
        NSStatusBar *bar = [NSStatusBar systemStatusBar];
        NSStatusItem *item = [bar statusItemWithLength:NSVariableStatusItemLength];

        NSString *nsStatus = statusText ? [NSString stringWithUTF8String:statusText] : @"MiniKVM";

        item.button.image = mk_create_menubar_icon(NO);
        item.button.imagePosition = NSImageOnly;
        item.button.title = @"";
        item.button.toolTip = nsStatus;

        NSMenu *menu = [[NSMenu alloc] init];
        NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"打开 MiniKVM 主界面"
                                                          action:@selector(handleOpenUI:)
                                                   keyEquivalent:@"o"];
        openItem.target = gTrayDelegate;
        [menu addItem:openItem];
        [menu addItem:[NSMenuItem separatorItem]];

        NSMenuItem *statusItem = [[NSMenuItem alloc] initWithTitle:nsStatus action:nil keyEquivalent:@""];
        statusItem.enabled = NO;
        [menu addItem:statusItem];
        [menu addItem:[NSMenuItem separatorItem]];

        NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"退出 MiniKVM"
                                                          action:@selector(handleQuit:)
                                                   keyEquivalent:@"q"];
        quitItem.target = gTrayDelegate;
        [menu addItem:quitItem];

        item.menu = menu;
        gTrayDelegate.statusItem = item;
        gTrayDelegate.statusMenuItem = statusItem;

        // 监听 macOS 锁屏与解锁通知，支撑跨设备同步锁屏与同步解锁。
        NSDistributedNotificationCenter *dnc = [NSDistributedNotificationCenter defaultCenter];
        [dnc addObserver:gTrayDelegate selector:@selector(handleScreenLocked:) name:@"com.apple.screenIsLocked" object:nil];
        [dnc addObserver:gTrayDelegate selector:@selector(handleScreenUnlocked:) name:@"com.apple.screenIsUnlocked" object:nil];

        [NSApp run];
    }
}

void mk_tray_set_status(const char* title, const char* statusText) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : nil;
    NSString *nsStatus = statusText ? [NSString stringWithUTF8String:statusText] : nil;

    dispatch_async(dispatch_get_main_queue(), ^{
        if (gTrayDelegate == nil) return;
        if (nsTitle != nil && [nsTitle length] > 0) {
            BOOL isActive = [nsTitle containsString:@"*"];
            gTrayDelegate.statusItem.button.image = mk_create_menubar_icon(isActive);
            gTrayDelegate.statusItem.button.imagePosition = NSImageOnly;
            gTrayDelegate.statusItem.button.title = @"";
        }
        if (nsStatus != nil) {
            gTrayDelegate.statusItem.button.toolTip = nsStatus;
            gTrayDelegate.statusMenuItem.title = nsStatus;
        }
    });
}

void mk_tray_quit(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp terminate:nil];
    });
}
