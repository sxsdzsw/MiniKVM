#import <AppKit/AppKit.h>

extern void goTrayOnOpenUI(void);
extern void goTrayOnQuit(void);

@interface MiniKVMTrayDelegate : NSObject
@property (strong) NSStatusItem *statusItem;
@property (strong) NSMenuItem *statusMenuItem;
- (void)handleOpenUI:(id)sender;
- (void)handleQuit:(id)sender;
@end

@implementation MiniKVMTrayDelegate
- (void)handleOpenUI:(id)sender {
    goTrayOnOpenUI();
}
- (void)handleQuit:(id)sender {
    goTrayOnQuit();
    [NSApp terminate:nil];
}
@end

static MiniKVMTrayDelegate *gTrayDelegate = nil;

void mk_tray_run(const char* title, const char* statusText) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];

        gTrayDelegate = [[MiniKVMTrayDelegate alloc] init];
        NSStatusBar *bar = [NSStatusBar systemStatusBar];
        NSStatusItem *item = [bar statusItemWithLength:NSVariableStatusItemLength];

        NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : @"MK";
        NSString *nsStatus = statusText ? [NSString stringWithUTF8String:statusText] : @"MiniKVM";

        item.button.title = nsTitle;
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

        [NSApp run];
    }
}

void mk_tray_set_status(const char* title, const char* statusText) {
    NSString *nsTitle = title ? [NSString stringWithUTF8String:title] : nil;
    NSString *nsStatus = statusText ? [NSString stringWithUTF8String:statusText] : nil;

    dispatch_async(dispatch_get_main_queue(), ^{
        if (gTrayDelegate == nil) return;
        if (nsTitle != nil && [nsTitle length] > 0) {
            gTrayDelegate.statusItem.button.title = nsTitle;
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
