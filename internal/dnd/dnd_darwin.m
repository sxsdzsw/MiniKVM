#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

extern void goDarwinDnDCaptured(int kind, const char *filesCStr, const void *dataPtr, int dataLen);
extern void goDarwinDnDTargetEnded(int completed, const char *detail);

static const int kMKDragFiles = 1;
static const int kMKDragImage = 2;
static const int kMKDragText  = 3;
static const int64_t kMKDndEventTag = 0x4D4B444E; // "MKDN"
static const CGFloat kMKInitiatorSize = 160.0;
static const CGFloat kMKCatcherW = 96.0;
static const CGFloat kMKCatcherH = 220.0;

static CGFloat mk_primary_display_height(void) {
    CGRect b = CGDisplayBounds(CGMainDisplayID());
    return b.size.height;
}

static NSRect mk_panel_rect_for_cg_point(double cgX, double cgY, CGFloat size) {
    CGFloat primaryH = mk_primary_display_height();
    CGFloat cocoaY = primaryH - (CGFloat)cgY;
    return NSMakeRect((CGFloat)cgX - size * 0.5, cocoaY - size * 0.5, size, size);
}

static CGRect mk_display_bounds_for_point(double cgX, double cgY) {
    CGDirectDisplayID disp = CGMainDisplayID();
    uint32_t count = 0;
    if (CGGetDisplaysWithPoint(CGPointMake(cgX, cgY), 1, &disp, &count) == kCGErrorSuccess && count > 0) {
        return CGDisplayBounds(disp);
    }
    return CGDisplayBounds(CGMainDisplayID());
}

static NSRect mk_catcher_rect_for_cg_point(double cgX, double cgY) {
    CGRect db = mk_display_bounds_for_point(cgX, cgY);
    CGFloat x = (CGFloat)cgX - kMKCatcherW * 0.5;
    if (x < db.origin.x) x = db.origin.x;
    if (x + kMKCatcherW > db.origin.x + db.size.width) {
        x = db.origin.x + db.size.width - kMKCatcherW;
    }
    CGFloat topY = (CGFloat)cgY - kMKCatcherH * 0.5;
    if (topY < db.origin.y) topY = db.origin.y;
    if (topY + kMKCatcherH > db.origin.y + db.size.height) {
        topY = db.origin.y + db.size.height - kMKCatcherH;
    }
    CGFloat primaryH = mk_primary_display_height();
    CGFloat cocoaY = primaryH - (topY + kMKCatcherH);
    return NSMakeRect(x, cocoaY, kMKCatcherW, kMKCatcherH);
}

static NSRect mk_ghost_rect_for_cg_point(double cgX, double cgY, CGFloat w, CGFloat h) {
    CGRect db = mk_display_bounds_for_point(cgX, cgY);
    CGFloat gx = (CGFloat)cgX + 18.0;
    CGFloat gy = (CGFloat)cgY + 18.0;
    CGFloat maxX = db.origin.x + db.size.width - w - 8.0;
    CGFloat maxY = db.origin.y + db.size.height - h - 8.0;
    if (gx > maxX) gx = maxX;
    if (gx < db.origin.x + 8.0) gx = db.origin.x + 8.0;
    if (gy > maxY) gy = maxY;
    if (gy < db.origin.y + 8.0) gy = db.origin.y + 8.0;

    CGFloat primaryH = mk_primary_display_height();
    CGFloat cocoaY = primaryH - (gy + h);
    return NSMakeRect(gx, cocoaY, w, h);
}

static void mk_post_escape_key(void) {
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x35, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x35, false);
    if (down != NULL) {
        CGEventSetFlags(down, 0);
        CGEventSetIntegerValueField(down, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    if (up != NULL) {
        CGEventSetFlags(up, 0);
        CGEventSetIntegerValueField(up, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

// ───────────── Catcher View (Source Drag Interception) ─────────────

@interface MKDragCatcherView : NSView <NSDraggingDestination>
@property (nonatomic, assign) BOOL reportedThisProbe;
@end

@implementation MKDragCatcherView

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    if (!self.reportedThisProbe) {
        self.reportedThisProbe = YES;
        NSPasteboard *pb = [sender draggingPasteboard];
        [self extractFromPasteboard:pb];
    }
    // 始终回报 Copy，且不在本窗口 performDragOperation，防止源端移动或删除文件。
    return NSDragOperationCopy;
}

- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)sender {
    return NSDragOperationCopy;
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    (void)sender;
    return NO;
}

- (void)extractFromPasteboard:(NSPasteboard *)pb {
    if (pb == nil) return;

    // 1. 优先读取文件与文件夹 URL（同时兼容微信/钉钉/Electron 使用的 legacy NSFilenamesPboardType）。
    NSArray *classes = @[ [NSURL class] ];
    NSDictionary *opts = @{ NSPasteboardURLReadingFileURLsOnlyKey : @YES };
    NSArray *urls = [pb readObjectsForClasses:classes options:opts];
    if (urls != nil && [urls count] > 0) {
        NSMutableArray<NSString *> *paths = [NSMutableArray arrayWithCapacity:[urls count]];
        for (NSURL *u in urls) {
            if ([u isFileURL] && [u path] != nil) {
                [paths addObject:[u path]];
            }
        }
        if ([paths count] > 0) {
            NSString *joined = [paths componentsJoinedByString:@"\n"];
            const char *utf8 = [joined UTF8String];
            if (utf8 != NULL) {
                goDarwinDnDCaptured(kMKDragFiles, utf8, NULL, 0);
                return;
            }
        }
    }
    id legacyFiles = [pb propertyListForType:@"NSFilenamesPboardType"];
    if ([legacyFiles isKindOfClass:[NSArray class]] && [(NSArray *)legacyFiles count] > 0) {
        NSMutableArray<NSString *> *paths = [NSMutableArray arrayWithCapacity:[(NSArray *)legacyFiles count]];
        for (id item in (NSArray *)legacyFiles) {
            if ([item isKindOfClass:[NSString class]] && [(NSString *)item length] > 0) {
                [paths addObject:(NSString *)item];
            }
        }
        if ([paths count] > 0) {
            NSString *joined = [paths componentsJoinedByString:@"\n"];
            const char *utf8 = [joined UTF8String];
            if (utf8 != NULL) {
                goDarwinDnDCaptured(kMKDragFiles, utf8, NULL, 0);
                return;
            }
        }
    }

    // 2. 图片（PNG 或 TIFF 转 PNG）。
    NSData *pngData = [pb dataForType:NSPasteboardTypePNG];
    if (pngData == nil) {
        NSData *tiffData = [pb dataForType:NSPasteboardTypeTIFF];
        if (tiffData != nil) {
            NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:tiffData];
            if (rep != nil) {
                pngData = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
            }
        }
    }
    if (pngData != nil && [pngData length] > 0) {
        goDarwinDnDCaptured(kMKDragImage, NULL, [pngData bytes], (int)[pngData length]);
        return;
    }

    // 3. 纯文本。
    NSString *str = [pb stringForType:NSPasteboardTypeString];
    if (str != nil && [str length] > 0) {
        NSData *utf8Data = [str dataUsingEncoding:NSUTF8StringEncoding];
        if (utf8Data != nil && [utf8Data length] > 0) {
            goDarwinDnDCaptured(kMKDragText, NULL, [utf8Data bytes], (int)[utf8Data length]);
        }
    }
}

@end

// ───────────── Initiator View (Target Native Drag Session) ─────────────

@interface MKDragInitiatorView : NSView <NSDraggingSource>
@property (nonatomic, assign) int pendingKind;
@property (nonatomic, retain) NSArray<NSString *> *pendingFiles;
@property (nonatomic, retain) NSData *pendingData;
@property (nonatomic, assign) BOOL awaitingMouseDown;
@property (nonatomic, assign) BOOL sessionBegan;
@property (nonatomic, assign) uint64_t generation;
@end

static NSPanel *gCatcherPanel = nil;
static MKDragCatcherView *gCatcherView = nil;
static NSPanel *gInitiatorPanel = nil;
static MKDragInitiatorView *gInitiatorView = nil;
static NSPanel *gGhostPanel = nil;
static NSView *gGhostBgView = nil;
static NSTextField *gGhostText = nil;
static NSPanel *gProgressPanel = nil;
static NSView *gProgressBgView = nil;
static NSTextField *gProgressTitle = nil;
static NSTextField *gProgressPct = nil;
static NSView *gProgressTrack = nil;
static NSView *gProgressFill = nil;
static NSTextField *gProgressSub = nil;

static NSImage *mk_render_text_badge(NSString *text) {
    NSString *preview = text ?: @"Text";
    if ([preview length] > 28) {
        preview = [[preview substringToIndex:28] stringByAppendingString:@"..."];
    }
    NSSize size = NSMakeSize(160.0, 32.0);
    return [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect rect) {
        NSBezierPath *bg = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(rect, 1, 1) xRadius:7 yRadius:7];
        [[NSColor colorWithWhite:0.12 alpha:0.86] setFill];
        [bg fill];
        [[NSColor colorWithWhite:1.0 alpha:0.25] setStroke];
        [bg stroke];
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12.0 weight:NSFontWeightMedium],
            NSForegroundColorAttributeName: [NSColor whiteColor],
        };
        [preview drawInRect:NSMakeRect(10, 7, 140, 18) withAttributes:attrs];
        return YES;
    }];
}

@implementation MKDragInitiatorView

- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    (void)event;
    return YES;
}

- (BOOL)shouldDelayWindowOrderingForEvent:(NSEvent *)event {
    (void)event;
    return YES;
}

- (NSDragOperation)draggingSession:(NSDraggingSession *)session sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    (void)session;
    (void)context;
    return NSDragOperationCopy;
}

- (void)draggingSession:(NSDraggingSession *)session willBeginAtPoint:(NSPoint)screenPoint {
    (void)session;
    (void)screenPoint;
    self.sessionBegan = YES;
    // 会话已由 WindowServer 正式接管：将面板移出屏幕外但不 orderOut / 不改 ignoresMouseEvents，
    // 既不遮挡目标文件夹，也不破坏 AppKit 拖拽追踪回调。
    if (gInitiatorPanel != nil) {
        [gInitiatorPanel setFrame:NSMakeRect(-10000.0, -10000.0, 1.0, 1.0) display:NO];
    }
}

- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)screenPoint operation:(NSDragOperation)operation {
    (void)session;
    (void)screenPoint;
    self.sessionBegan = NO;
    self.awaitingMouseDown = NO;
    if (gInitiatorPanel != nil) {
        [gInitiatorPanel orderOut:nil];
    }
    char detailBuf[64];
    snprintf(detailBuf, sizeof(detailBuf), "op=%lu", (unsigned long)operation);
    goDarwinDnDTargetEnded(operation != NSDragOperationNone ? 1 : 0, detailBuf);
}

- (void)mouseDown:(NSEvent *)event {
    if (!self.awaitingMouseDown) {
        return;
    }
    self.awaitingMouseDown = NO;
    [NSApp preventWindowOrdering];

    NSMutableArray<NSDraggingItem *> *items = [NSMutableArray array];
    NSPoint localPt = [self convertPoint:[event locationInWindow] fromView:nil];

    if (self.pendingKind == kMKDragFiles && self.pendingFiles != nil) {
        CGFloat offset = 0.0;
        for (NSString *path in self.pendingFiles) {
            NSURL *url = [NSURL fileURLWithPath:path];
            if (url == nil) continue;
            NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:url];
            NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:path];
            if (icon == nil) {
                icon = [NSImage imageNamed:NSImageNameMultipleDocuments];
            }
            [icon setSize:NSMakeSize(48.0, 48.0)];
            NSRect dragRect = NSMakeRect(localPt.x - 24.0 + offset, localPt.y - 24.0 - offset, 48.0, 48.0);
            [item setDraggingFrame:dragRect contents:icon];
            [items addObject:item];
            [item release];
            offset += 4.0;
        }
    } else if (self.pendingKind == kMKDragImage && self.pendingData != nil) {
        NSPasteboardItem *pbItem = [[NSPasteboardItem alloc] init];
        [pbItem setData:self.pendingData forType:NSPasteboardTypePNG];
        NSImage *img = [[NSImage alloc] initWithData:self.pendingData];
        if (img != nil) {
            NSData *tiff = [img TIFFRepresentation];
            if (tiff != nil) {
                [pbItem setData:tiff forType:NSPasteboardTypeTIFF];
            }
        }
        NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:pbItem];
        NSSize thumbSz = NSMakeSize(64.0, 64.0);
        if (img != nil && img.size.width > 0 && img.size.height > 0) {
            CGFloat scale = MIN(96.0 / img.size.width, 96.0 / img.size.height);
            if (scale > 1.0) scale = 1.0;
            thumbSz = NSMakeSize(MAX(24.0, img.size.width * scale), MAX(24.0, img.size.height * scale));
            [img setSize:thumbSz];
        }
        [item setDraggingFrame:NSMakeRect(localPt.x - thumbSz.width * 0.5, localPt.y - thumbSz.height * 0.5, thumbSz.width, thumbSz.height)
                      contents:img];
        [items addObject:item];
        [item release];
        [img release];
        [pbItem release];
    } else if (self.pendingKind == kMKDragText && self.pendingData != nil) {
        NSString *text = [[NSString alloc] initWithData:self.pendingData encoding:NSUTF8StringEncoding];
        if (text != nil && [text length] > 0) {
            NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:text];
            NSImage *badge = mk_render_text_badge(text);
            [item setDraggingFrame:NSMakeRect(localPt.x - 80.0, localPt.y - 16.0, 160.0, 32.0) contents:badge];
            [items addObject:item];
            [item release];
        }
        [text release];
    }

    if ([items count] == 0) {
        if (gInitiatorPanel != nil) {
            [gInitiatorPanel orderOut:nil];
        }
        goDarwinDnDTargetEnded(0, "empty dragging items");
        return;
    }

    NSDraggingSession *sess = [self beginDraggingSessionWithItems:items event:event source:self];
    if (sess == nil) {
        if (gInitiatorPanel != nil) {
            [gInitiatorPanel orderOut:nil];
        }
        goDarwinDnDTargetEnded(0, "beginDraggingSession returned nil");
        return;
    }

    // 微推 2pt LeftMouseDragged，使 macOS 立即进入 willBeginAtPoint 并浮现拖拽预览图标。
    CGPoint curPt = CGEventGetLocation([event CGEvent]);
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(15 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
        CGPoint moved = CGPointMake(curPt.x + 2.0, curPt.y);
        CGEventRef dragEv = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDragged, moved, kCGMouseButtonLeft);
        if (dragEv != NULL) {
            CGEventSetIntegerValueField(dragEv, kCGEventSourceUserData, kMKDndEventTag);
            CGEventPost(kCGHIDEventTap, dragEv);
            CFRelease(dragEv);
        }
    });
}

@end

static NSPanel *mk_create_overlay_panel(NSView *contentView, CGFloat size) {
    NSWindowStyleMask style = NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel;
    NSPanel *panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, size, size)
                                                styleMask:style
                                                  backing:NSBackingStoreBuffered
                                                    defer:NO];
    [panel setLevel:NSPopUpMenuWindowLevel];
    [panel setOpaque:NO];
    [panel setHasShadow:NO];
    [panel setHidesOnDeactivate:NO];
    [panel setFloatingPanel:YES];
    [panel setBecomesKeyOnlyIfNeeded:YES];
    // Alpha=0.01 视觉完全不可见，但仍参与 WindowServer 鼠标/拖拽命中测试。
    [panel setBackgroundColor:[NSColor colorWithWhite:0.0 alpha:0.01]];
    [panel setCollectionBehavior:(NSWindowCollectionBehaviorCanJoinAllSpaces |
                                  NSWindowCollectionBehaviorFullScreenAuxiliary |
                                  NSWindowCollectionBehaviorTransient)];
    [panel setContentView:contentView];
    return panel;
}

static void mk_ensure_ghost_on_main(void) {
    if (gGhostPanel != nil) {
        return;
    }
    NSWindowStyleMask style = NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel;
    gGhostPanel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 220, 34)
                                             styleMask:style
                                               backing:NSBackingStoreBuffered
                                                 defer:NO];
    [gGhostPanel setLevel:NSPopUpMenuWindowLevel];
    [gGhostPanel setOpaque:NO];
    [gGhostPanel setHasShadow:YES];
    [gGhostPanel setHidesOnDeactivate:NO];
    [gGhostPanel setFloatingPanel:YES];
    [gGhostPanel setIgnoresMouseEvents:YES];
    [gGhostPanel setBackgroundColor:[NSColor clearColor]];
    [gGhostPanel setCollectionBehavior:(NSWindowCollectionBehaviorCanJoinAllSpaces |
                                        NSWindowCollectionBehaviorFullScreenAuxiliary |
                                        NSWindowCollectionBehaviorTransient)];

    gGhostBgView = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 220, 34)];
    [gGhostBgView setWantsLayer:YES];
    gGhostBgView.layer.backgroundColor = [[NSColor colorWithWhite:0.10 alpha:0.88] CGColor];
    gGhostBgView.layer.cornerRadius = 10.0;
    gGhostBgView.layer.borderWidth = 1.0;
    gGhostBgView.layer.borderColor = [[NSColor colorWithWhite:1.0 alpha:0.22] CGColor];

    gGhostText = [[NSTextField alloc] initWithFrame:NSMakeRect(12, 8, 196, 18)];
    [gGhostText setEditable:NO];
    [gGhostText setSelectable:NO];
    [gGhostText setBordered:NO];
    [gGhostText setDrawsBackground:NO];
    [gGhostText setTextColor:[NSColor whiteColor]];
    [gGhostText setFont:[NSFont systemFontOfSize:12.5 weight:NSFontWeightMedium]];
    [[gGhostText cell] setLineBreakMode:NSLineBreakByTruncatingTail];
    [gGhostBgView addSubview:gGhostText];

    [gGhostPanel setContentView:gGhostBgView];
}

static void mk_ensure_panels_on_main(void) {
    if (gCatcherPanel == nil) {
        gCatcherView = [[MKDragCatcherView alloc] initWithFrame:NSMakeRect(0, 0, kMKCatcherW, kMKCatcherH)];
        [gCatcherView registerForDraggedTypes:@[
            NSPasteboardTypeFileURL,
            @"NSFilenamesPboardType",
            NSPasteboardTypePNG,
            NSPasteboardTypeTIFF,
            NSPasteboardTypeString
        ]];
        gCatcherPanel = mk_create_overlay_panel(gCatcherView, kMKCatcherW);
    }
    if (gInitiatorPanel == nil) {
        gInitiatorView = [[MKDragInitiatorView alloc] initWithFrame:NSMakeRect(0, 0, kMKInitiatorSize, kMKInitiatorSize)];
        gInitiatorPanel = mk_create_overlay_panel(gInitiatorView, kMKInitiatorSize);
    }
    mk_ensure_ghost_on_main();
}

void mk_dnd_init(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_panels_on_main();
    });
}

static void mk_post_probe_drag_nudge(double x, double y) {
    CGEventRef dragEv = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDragged, CGPointMake(x, y), kCGMouseButtonLeft);
    if (dragEv != NULL) {
        CGEventSetIntegerValueField(dragEv, kCGMouseEventButtonNumber, 0);
        CGEventSetDoubleValueField(dragEv, kCGMouseEventPressure, 1.0);
        CGEventSetIntegerValueField(dragEv, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, dragEv);
        CFRelease(dragEv);
    }
}

void mk_dnd_probe_show(double cgX, double cgY) {
    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_panels_on_main();
        gCatcherView.reportedThisProbe = NO;

        // 实时重读当前真实系统光标坐标，保证 96x220 贴边捕获区 100% 包住鼠标。
        double px = cgX, py = cgY;
        CGEventRef curEv = CGEventCreate(NULL);
        if (curEv != NULL) {
            CGPoint live = CGEventGetLocation(curEv);
            CFRelease(curEv);
            px = live.x;
            py = live.y;
        }
        [gCatcherPanel setIgnoresMouseEvents:NO];
        [gCatcherPanel setFrame:mk_catcher_rect_for_cg_point(px, py) display:NO];
        [gCatcherPanel orderFrontRegardless];

        // 10ms 和 35ms 各向屏内微推一次真实拖拽事件，确保 WindowServer 立刻对 Catcher 回调 draggingEntered:。
        CGRect db = mk_display_bounds_for_point(px, py);
        double dir = (px >= db.origin.x + db.size.width - 12.0) ? -1.0 : 1.0;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(10 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gCatcherView != nil && !gCatcherView.reportedThisProbe) {
                mk_post_probe_drag_nudge(px + dir * 3.0, py);
            }
        });
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(35 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gCatcherView != nil && !gCatcherView.reportedThisProbe) {
                mk_post_probe_drag_nudge(px + dir * 6.0, py);
            }
        });
    });
}

void mk_dnd_probe_hide(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gCatcherPanel != nil) {
            [gCatcherPanel orderOut:nil];
        }
    });
}

void mk_dnd_cancel_source(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gCatcherPanel != nil) {
            [gCatcherPanel orderOut:nil];
        }
        mk_post_escape_key();
    });
}

int mk_dnd_begin_target(double cgX, double cgY, int kind, const char *filesNewline, const void *data, int dataLen) {
    NSArray<NSString *> *filesCopy = nil;
    NSData *dataCopy = nil;

    if (kind == kMKDragFiles && filesNewline != NULL) {
        NSString *raw = [NSString stringWithUTF8String:filesNewline];
        if (raw != nil && [raw length] > 0) {
            filesCopy = [[raw componentsSeparatedByString:@"\n"] retain];
        }
    } else if (data != NULL && dataLen > 0) {
        dataCopy = [[NSData dataWithBytes:data length:(NSUInteger)dataLen] retain];
    }

    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_panels_on_main();
        gInitiatorView.pendingKind = kind;
        gInitiatorView.pendingFiles = filesCopy;
        gInitiatorView.pendingData = dataCopy;
        if (filesCopy != nil) [filesCopy release];
        if (dataCopy != nil) [dataCopy release];

        gInitiatorView.generation += 1;
        uint64_t gen = gInitiatorView.generation;
        gInitiatorView.awaitingMouseDown = YES;
        gInitiatorView.sessionBegan = NO;

        CGPoint livePt = CGPointMake(cgX, cgY);
        CGEventRef posEv = CGEventCreate(NULL);
        if (posEv != NULL) {
            livePt = CGEventGetLocation(posEv);
            CFRelease(posEv);
        }
        [gInitiatorPanel setIgnoresMouseEvents:NO];
        [gInitiatorPanel setFrame:mk_panel_rect_for_cg_point(livePt.x, livePt.y, kMKInitiatorSize) display:NO];
        [gInitiatorPanel orderFrontRegardless];

        // 等待 20ms 让透明面板生效后重对齐实时光标并注入真实 WindowServer LeftMouseDown 以获取 CoreDrag 令牌。
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(20 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gInitiatorView.generation != gen || !gInitiatorView.awaitingMouseDown) {
                return;
            }
            CGPoint pt = livePt;
            CGEventRef curEv = CGEventCreate(NULL);
            if (curEv != NULL) {
                pt = CGEventGetLocation(curEv);
                CFRelease(curEv);
            }
            [gInitiatorPanel setFrame:mk_panel_rect_for_cg_point(pt.x, pt.y, kMKInitiatorSize) display:NO];
            [gInitiatorPanel orderFrontRegardless];

            CGEventRef downEv = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, pt, kCGMouseButtonLeft);
            if (downEv != NULL) {
                CGEventSetIntegerValueField(downEv, kCGEventSourceUserData, kMKDndEventTag);
                CGEventSetIntegerValueField(downEv, kCGMouseEventClickState, 1);
                CGEventPost(kCGHIDEventTap, downEv);
                CFRelease(downEv);
            }
        });

        // 250ms 存活验证：若 willBeginAtPoint 未触发，立即清理并通知上层无缝接力方案 A（跟手气泡自动粘贴），绝不挂死回边！
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(250 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gInitiatorView.generation == gen && !gInitiatorView.sessionBegan) {
                gInitiatorView.awaitingMouseDown = NO;
                [gInitiatorPanel orderOut:nil];
                goDarwinDnDTargetEnded(0, "macos native session did not begin");
            }
        });
    });
    return 0;
}

void mk_dnd_cancel_target(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gInitiatorView != nil) {
            gInitiatorView.awaitingMouseDown = NO;
            gInitiatorView.sessionBegan = NO;
        }
        if (gInitiatorPanel != nil) {
            [gInitiatorPanel orderOut:nil];
        }
        mk_post_escape_key();
    });
}

void mk_dnd_ghost_show(double cgX, double cgY, const char *labelUTF8) {
    NSString *labelCopy = nil;
    if (labelUTF8 != NULL) {
        NSString *s = [NSString stringWithUTF8String:labelUTF8];
        if (s != nil) {
            labelCopy = [s retain];
        }
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_ghost_on_main();
        NSString *text = labelCopy ?: @"";
        [gGhostText setStringValue:text];
        NSDictionary *attrs = @{ NSFontAttributeName: [gGhostText font] };
        NSSize sz = [text sizeWithAttributes:attrs];
        CGFloat w = ceil(sz.width) + 28.0;
        if (w < 150.0) w = 150.0;
        if (w > 340.0) w = 340.0;
        CGFloat h = 34.0;
        [gGhostBgView setFrame:NSMakeRect(0, 0, w, h)];
        [gGhostText setFrame:NSMakeRect(12, 8, w - 24.0, 18)];
        [gGhostPanel setFrame:mk_ghost_rect_for_cg_point(cgX, cgY, w, h) display:YES];
        [gGhostPanel orderFrontRegardless];
        if (labelCopy != nil) {
            [labelCopy release];
        }
    });
}

void mk_dnd_ghost_move(double cgX, double cgY) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gGhostPanel != nil && [gGhostPanel isVisible]) {
            NSRect cur = [gGhostPanel frame];
            [gGhostPanel setFrame:mk_ghost_rect_for_cg_point(cgX, cgY, cur.size.width, cur.size.height) display:NO];
        }
    });
}

void mk_dnd_ghost_hide(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gGhostPanel != nil) {
            [gGhostPanel orderOut:nil];
        }
    });
}

static void mk_dnd_activate_window_at(double x, double y) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (list == NULL) return;
        CGPoint pt = CGPointMake(x, y);
        pid_t frontPid = 0;
        NSRunningApplication *frontApp = [NSWorkspace sharedWorkspace].frontmostApplication;
        if (frontApp != nil) {
            frontPid = frontApp.processIdentifier;
        }
        CFIndex count = CFArrayGetCount(list);
        for (CFIndex i = 0; i < count; i++) {
            NSDictionary *info = (NSDictionary *)CFArrayGetValueAtIndex(list, i);
            if (info == nil) continue;
            NSNumber *alphaNum = info[(id)kCGWindowAlpha];
            if (alphaNum != nil && alphaNum.doubleValue <= 0.01) continue;
            NSDictionary *boundsDict = info[(id)kCGWindowBounds];
            CGRect bounds = CGRectZero;
            if (boundsDict == nil || !CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)boundsDict, &bounds)) continue;
            if (bounds.size.width < 2.0 || bounds.size.height < 2.0 || !CGRectContainsPoint(bounds, pt)) continue;
            NSInteger layer = [info[(id)kCGWindowLayer] integerValue];
            if (layer > 0) break;
            if (layer < 0) continue;
            pid_t pid = (pid_t)[info[(id)kCGWindowOwnerPID] intValue];
            if (pid > 0 && pid != frontPid) {
                AXUIElementRef appElem = AXUIElementCreateApplication(pid);
                if (appElem != NULL) {
                    AXUIElementSetAttributeValue(appElem, kAXFrontmostAttribute, kCFBooleanTrue);
                    CFRelease(appElem);
                }
                NSRunningApplication *target = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
                if (target != nil && !target.active) {
                    [target activateWithOptions:(1 << 1)];
                }
            }
            break;
        }
        CFRelease(list);
    }
}

void mk_dnd_drop_paste_at(double cgX, double cgY) {
    mk_dnd_ghost_hide();
    mk_dnd_activate_window_at(cgX, cgY);

    CGPoint pt = CGPointMake(cgX, cgY);
    CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, pt, kCGMouseButtonLeft);
    CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, pt, kCGMouseButtonLeft);
    if (down != NULL) {
        CGEventSetIntegerValueField(down, kCGEventSourceUserData, kMKDndEventTag);
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    if (up != NULL) {
        CGEventSetIntegerValueField(up, kCGEventSourceUserData, kMKDndEventTag);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }

    usleep(100000);

    // 规范发送 Command FlagsChanged -> V Down/Up -> Command FlagsChanged(0)，兼容 Finder/微信/Electron。
    CGEventRef cmdDown = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x37, false);
    if (cmdDown != NULL) {
        CGEventSetType(cmdDown, kCGEventFlagsChanged);
        CGEventSetFlags(cmdDown, kCGEventFlagMaskCommand);
        CGEventSetIntegerValueField(cmdDown, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, cmdDown);
        CFRelease(cmdDown);
    }
    usleep(10000);

    CGEventRef vDown = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x09, true);
    CGEventRef vUp = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x09, false);
    if (vDown != NULL) {
        CGEventSetFlags(vDown, kCGEventFlagMaskCommand);
        CGEventSetIntegerValueField(vDown, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, vDown);
        CFRelease(vDown);
    }
    usleep(10000);
    if (vUp != NULL) {
        CGEventSetFlags(vUp, kCGEventFlagMaskCommand);
        CGEventSetIntegerValueField(vUp, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, vUp);
        CFRelease(vUp);
    }
    usleep(10000);

    CGEventRef cmdUp = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)0x37, false);
    if (cmdUp != NULL) {
        CGEventSetType(cmdUp, kCGEventFlagsChanged);
        CGEventSetFlags(cmdUp, 0);
        CGEventSetIntegerValueField(cmdUp, kCGEventSourceUserData, kMKDndEventTag);
        CGEventPost(kCGHIDEventTap, cmdUp);
        CFRelease(cmdUp);
    }
}

// 检测光标 (cgX, cgY) 下方的窗口角色（排除本进程浮标窗与桌面背景）：
// 0 = 落在桌面空白处；1 = 落在 Finder 普通窗口上；2 = 落在其他应用窗口（如微信/钉钉）上。
// 同时输出命中的窗口唯一 ID (CGWindowNumber) 与应用名，用于大文件传完时核验是否仍是同一窗口。
int mk_dnd_inspect_window_at(double cgX, double cgY, uint64_t *outWinID, char *outAppName, int outAppCap) {
    if (outWinID != NULL) *outWinID = 0;
    if (outAppName != NULL && outAppCap > 0) outAppName[0] = '\0';
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (list == NULL) return 0;
        CGPoint pt = CGPointMake(cgX, cgY);
        pid_t selfPid = getpid();
        int role = 0;
        CFIndex count = CFArrayGetCount(list);
        for (CFIndex i = 0; i < count; i++) {
            NSDictionary *info = (NSDictionary *)CFArrayGetValueAtIndex(list, i);
            if (info == nil) continue;
            pid_t pid = (pid_t)[info[(id)kCGWindowOwnerPID] intValue];
            if (pid == selfPid) continue;
            NSNumber *alphaNum = info[(id)kCGWindowAlpha];
            if (alphaNum != nil && alphaNum.doubleValue <= 0.01) continue;
            NSInteger layer = [info[(id)kCGWindowLayer] integerValue];
            if (layer != 0) continue;
            NSDictionary *boundsDict = info[(id)kCGWindowBounds];
            CGRect bounds = CGRectZero;
            if (boundsDict == nil || !CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)boundsDict, &bounds)) continue;
            if (bounds.size.width < 2.0 || bounds.size.height < 2.0 || !CGRectContainsPoint(bounds, pt)) continue;

            if (outWinID != NULL) {
                NSNumber *num = info[(id)kCGWindowNumber];
                if (num != nil) *outWinID = (uint64_t)[num unsignedLongLongValue];
            }
            NSString *ownerName = info[(id)kCGWindowOwnerName];
            if (outAppName != NULL && outAppCap > 1 && ownerName != nil) {
                const char *u = [ownerName UTF8String];
                if (u != NULL) {
                    strncpy(outAppName, u, (size_t)(outAppCap - 1));
                    outAppName[outAppCap - 1] = '\0';
                }
            }

            NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
            NSString *bid = app ? app.bundleIdentifier : nil;
            if (bid != nil && [bid isEqualToString:@"com.apple.finder"]) {
                role = 1;
            } else {
                role = 2;
            }
            break;
        }
        CFRelease(list);
        return role;
    }
}

// 进程内直接通过 NSAppleScript 读取所有访达窗口坐标与目录路径，归属本 App 以正常触发系统自动化授权。
char* mk_dnd_query_finder_windows(void) {
    @autoreleasepool {
        NSString *src =
            @"tell application \"Finder\"\n"
            @"set out to \"\"\n"
            @"set n to count of Finder windows\n"
            @"repeat with i from 1 to n\n"
            @"  try\n"
            @"    set w to Finder window i\n"
            @"    set b to bounds of w\n"
            @"    set p to POSIX path of ((target of w) as alias)\n"
            @"    set out to out & (item 1 of b) & \",\" & (item 2 of b) & \",\" & (item 3 of b) & \",\" & (item 4 of b) & \"|\" & p & linefeed\n"
            @"  end try\n"
            @"end repeat\n"
            @"return out\n"
            @"end tell";
        NSAppleScript *sc = [[NSAppleScript alloc] initWithSource:src];
        if (sc == nil) {
            return NULL;
        }
        NSDictionary *errInfo = nil;
        NSAppleEventDescriptor *desc = [sc executeAndReturnError:&errInfo];
        NSString *val = (desc != nil) ? [desc stringValue] : nil;
        char *result = NULL;
        if (val != nil && [val length] > 0) {
            const char *utf8 = [val UTF8String];
            if (utf8 != NULL) {
                result = strdup(utf8);
            }
        }
        [sc release];
        return result;
    }
}

static void mk_ensure_progress_on_main(void) {
    if (gProgressPanel != nil) {
        return;
    }
    const CGFloat w = 324.0;
    const CGFloat h = 76.0;
    NSWindowStyleMask style = NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel;
    gProgressPanel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, w, h)
                                                styleMask:style
                                                  backing:NSBackingStoreBuffered
                                                    defer:NO];
    [gProgressPanel setLevel:NSPopUpMenuWindowLevel];
    [gProgressPanel setOpaque:NO];
    [gProgressPanel setHasShadow:YES];
    [gProgressPanel setHidesOnDeactivate:NO];
    [gProgressPanel setFloatingPanel:YES];
    [gProgressPanel setIgnoresMouseEvents:YES];
    [gProgressPanel setBackgroundColor:[NSColor clearColor]];
    [gProgressPanel setCollectionBehavior:(NSWindowCollectionBehaviorCanJoinAllSpaces |
                                           NSWindowCollectionBehaviorFullScreenAuxiliary |
                                           NSWindowCollectionBehaviorTransient)];

    gProgressBgView = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
    [gProgressBgView setWantsLayer:YES];
    gProgressBgView.layer.backgroundColor = [[NSColor colorWithWhite:0.11 alpha:0.93] CGColor];
    gProgressBgView.layer.cornerRadius = 12.0;
    gProgressBgView.layer.borderWidth = 1.0;
    gProgressBgView.layer.borderColor = [[NSColor colorWithWhite:1.0 alpha:0.18] CGColor];

    gProgressTitle = [[NSTextField alloc] initWithFrame:NSMakeRect(14, 48, w - 76, 18)];
    [gProgressTitle setEditable:NO];
    [gProgressTitle setSelectable:NO];
    [gProgressTitle setBordered:NO];
    [gProgressTitle setDrawsBackground:NO];
    [gProgressTitle setTextColor:[NSColor whiteColor]];
    [gProgressTitle setFont:[NSFont systemFontOfSize:13.0 weight:NSFontWeightSemibold]];
    [[gProgressTitle cell] setLineBreakMode:NSLineBreakByTruncatingTail];
    [gProgressBgView addSubview:gProgressTitle];

    gProgressPct = [[NSTextField alloc] initWithFrame:NSMakeRect(w - 60, 48, 46, 18)];
    [gProgressPct setEditable:NO];
    [gProgressPct setSelectable:NO];
    [gProgressPct setBordered:NO];
    [gProgressPct setDrawsBackground:NO];
    [gProgressPct setAlignment:NSTextAlignmentRight];
    [gProgressPct setTextColor:[NSColor colorWithWhite:0.92 alpha:1.0]];
    [gProgressPct setFont:[NSFont monospacedDigitSystemFontOfSize:12.5 weight:NSFontWeightSemibold]];
    [gProgressBgView addSubview:gProgressPct];

    gProgressTrack = [[NSView alloc] initWithFrame:NSMakeRect(14, 34, w - 28, 7)];
    [gProgressTrack setWantsLayer:YES];
    gProgressTrack.layer.backgroundColor = [[NSColor colorWithWhite:1.0 alpha:0.16] CGColor];
    gProgressTrack.layer.cornerRadius = 3.5;
    [gProgressBgView addSubview:gProgressTrack];

    gProgressFill = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 0, 7)];
    [gProgressFill setWantsLayer:YES];
    gProgressFill.layer.backgroundColor = [[NSColor colorWithRed:0.04 green:0.52 blue:1.0 alpha:1.0] CGColor];
    gProgressFill.layer.cornerRadius = 3.5;
    [gProgressTrack addSubview:gProgressFill];

    gProgressSub = [[NSTextField alloc] initWithFrame:NSMakeRect(14, 10, w - 28, 16)];
    [gProgressSub setEditable:NO];
    [gProgressSub setSelectable:NO];
    [gProgressSub setBordered:NO];
    [gProgressSub setDrawsBackground:NO];
    [gProgressSub setTextColor:[NSColor colorWithWhite:0.75 alpha:1.0]];
    [gProgressSub setFont:[NSFont systemFontOfSize:11.5 weight:NSFontWeightRegular]];
    [[gProgressSub cell] setLineBreakMode:NSLineBreakByTruncatingTail];
    [gProgressBgView addSubview:gProgressSub];

    [gProgressPanel setContentView:gProgressBgView];
}

void mk_dnd_progress_show(const char *titleUTF8, const char *subUTF8, int percent, int state) {
    NSString *titleCopy = nil;
    NSString *subCopy = nil;
    if (titleUTF8 != NULL) {
        NSString *s = [NSString stringWithUTF8String:titleUTF8];
        if (s != nil) titleCopy = [s retain];
    }
    if (subUTF8 != NULL) {
        NSString *s = [NSString stringWithUTF8String:subUTF8];
        if (s != nil) subCopy = [s retain];
    }
    int pct = percent;
    if (pct < 0) pct = 0;
    if (pct > 100) pct = 100;

    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_progress_on_main();
        const CGFloat w = 324.0;
        const CGFloat h = 76.0;
        NSScreen *scr = [NSScreen mainScreen];
        NSRect vis = scr ? [scr visibleFrame] : NSMakeRect(0, 0, 1440, 900);
        NSRect frame = NSMakeRect(NSMaxX(vis) - w - 16.0, NSMaxY(vis) - h - 16.0, w, h);

        [gProgressTitle setStringValue:(titleCopy ?: @"")];
        [gProgressSub setStringValue:(subCopy ?: @"")];

        NSColor *barColor = [NSColor colorWithRed:0.04 green:0.52 blue:1.0 alpha:1.0];
        if (state > 0) {
            barColor = [NSColor colorWithRed:0.19 green:0.82 blue:0.35 alpha:1.0];
            [gProgressPct setStringValue:@"✓"];
            [gProgressPct setTextColor:barColor];
        } else if (state < 0) {
            barColor = [NSColor colorWithRed:1.0 green:0.27 blue:0.23 alpha:1.0];
            [gProgressPct setStringValue:@"✕"];
            [gProgressPct setTextColor:barColor];
        } else {
            [gProgressPct setStringValue:[NSString stringWithFormat:@"%d%%", pct]];
            [gProgressPct setTextColor:[NSColor colorWithWhite:0.92 alpha:1.0]];
        }
        gProgressFill.layer.backgroundColor = [barColor CGColor];
        CGFloat trackW = w - 28.0;
        CGFloat fillW = trackW * ((CGFloat)pct / 100.0);
        if (pct > 0 && fillW < 7.0) fillW = 7.0;
        [gProgressFill setFrame:NSMakeRect(0, 0, fillW, 7.0)];

        [gProgressPanel setFrame:frame display:YES];
        [gProgressPanel orderFrontRegardless];
        if (titleCopy != nil) [titleCopy release];
        if (subCopy != nil) [subCopy release];
    });
}

void mk_dnd_progress_hide(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gProgressPanel != nil) {
            [gProgressPanel orderOut:nil];
        }
    });
}

void mk_dnd_shutdown(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gCatcherPanel != nil) {
            [gCatcherPanel orderOut:nil];
        }
        if (gInitiatorPanel != nil) {
            [gInitiatorPanel orderOut:nil];
        }
        if (gGhostPanel != nil) {
            [gGhostPanel orderOut:nil];
        }
        if (gProgressPanel != nil) {
            [gProgressPanel orderOut:nil];
        }
    });
}
