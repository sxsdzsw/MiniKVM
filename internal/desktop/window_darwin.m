#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

@interface MiniKVMWinDelegate : NSObject <NSWindowDelegate>
@end

@implementation MiniKVMWinDelegate
- (BOOL)windowShouldClose:(NSWindow *)sender {
    [sender orderOut:nil];
    return NO;
}
@end

static NSWindow *gMainWin = nil;
static WKWebView *gWebView = nil;
static MiniKVMWinDelegate *gWinDel = nil;

void mk_darwin_open_window(const char *urlStr) {
    if (urlStr == NULL) return;
    NSString *nsURLStr = [NSString stringWithUTF8String:urlStr];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gMainWin == nil) {
            NSRect frame = NSMakeRect(0, 0, 680, 560);
            NSWindowStyleMask style = NSWindowStyleMaskTitled |
                                      NSWindowStyleMaskClosable |
                                      NSWindowStyleMaskMiniaturizable |
                                      NSWindowStyleMaskResizable;
            gMainWin = [[NSWindow alloc] initWithContentRect:frame
                                                   styleMask:style
                                                     backing:NSBackingStoreBuffered
                                                       defer:NO];
            [gMainWin setTitle:@"MiniKVM"];
            [gMainWin setMinSize:NSMakeSize(600, 500)];
            [gMainWin center];

            gWinDel = [[MiniKVMWinDelegate alloc] init];
            [gMainWin setDelegate:gWinDel];

            WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
            gWebView = [[WKWebView alloc] initWithFrame:[[gMainWin contentView] bounds] configuration:cfg];
            [gWebView setAutoresizingMask:(NSViewWidthSizable | NSViewHeightSizable)];
            [[gMainWin contentView] addSubview:gWebView];

            NSURL *url = [NSURL URLWithString:nsURLStr];
            if (url != nil) {
                [gWebView loadRequest:[NSURLRequest requestWithURL:url]];
            }
        }
        [gMainWin makeKeyAndOrderFront:nil];
    });
}
