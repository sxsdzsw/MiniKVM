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

    // 1. 优先读取文件与文件夹 URL。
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
@property (nonatomic, assign) BOOL sessionActive;
@property (nonatomic, assign) uint64_t generation;
@end

static NSPanel *gCatcherPanel = nil;
static MKDragCatcherView *gCatcherView = nil;
static NSPanel *gInitiatorPanel = nil;
static MKDragInitiatorView *gInitiatorView = nil;
static NSPanel *gGhostPanel = nil;
static NSView *gGhostBgView = nil;
static NSTextField *gGhostText = nil;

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

- (NSDragOperation)draggingSession:(NSDraggingSession *)session sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    (void)session;
    (void)context;
    return NSDragOperationCopy;
}

- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)screenPoint operation:(NSDragOperation)operation {
    (void)session;
    (void)screenPoint;
    self.sessionActive = NO;
    self.awaitingMouseDown = NO;
    if (gInitiatorPanel != nil) {
        [gInitiatorPanel setIgnoresMouseEvents:NO];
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

    self.sessionActive = YES;
    // 启动拖拽后立刻让 Initiator 透明面板透传鼠标，避免遮挡目标窗口，但不 orderOut 以免打断 session。
    if (gInitiatorPanel != nil) {
        [gInitiatorPanel setIgnoresMouseEvents:YES];
    }
    [self beginDraggingSessionWithItems:items event:event source:self];

    // 紧接着微推 2pt LeftMouseDragged，使 macOS 立即浮现拖拽文件图标预览跟随鼠标。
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
        gCatcherView = [[MKDragCatcherView alloc] initWithFrame:NSMakeRect(0, 0, 64, 64)];
        [gCatcherView registerForDraggedTypes:@[
            NSPasteboardTypeFileURL,
            NSPasteboardTypePNG,
            NSPasteboardTypeTIFF,
            NSPasteboardTypeString
        ]];
        gCatcherPanel = mk_create_overlay_panel(gCatcherView, 64.0);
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

void mk_dnd_probe_show(double cgX, double cgY) {
    dispatch_async(dispatch_get_main_queue(), ^{
        mk_ensure_panels_on_main();
        gCatcherView.reportedThisProbe = NO;
        [gCatcherPanel setIgnoresMouseEvents:NO];
        [gCatcherPanel setFrame:mk_panel_rect_for_cg_point(cgX, cgY, 64.0) display:NO];
        [gCatcherPanel orderFrontRegardless];

        // 轻推 2pt LeftMouseDragged（向屏内偏移再推回）触发 WindowServer 立即对 Catcher 进行拖拽命中测试。
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(12 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            CGRect mainB = CGDisplayBounds(CGMainDisplayID());
            double nudgeX = (cgX >= mainB.origin.x + mainB.size.width - 10.0) ? (cgX - 2.0) : (cgX + 2.0);
            CGPoint pt = CGPointMake(nudgeX, cgY);
            CGEventRef dragEv = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDragged, pt, kCGMouseButtonLeft);
            if (dragEv != NULL) {
                CGEventSetIntegerValueField(dragEv, kCGEventSourceUserData, kMKDndEventTag);
                CGEventPost(kCGHIDEventTap, dragEv);
                CFRelease(dragEv);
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
        gInitiatorView.sessionActive = NO;

        [gInitiatorPanel setIgnoresMouseEvents:NO];
        [gInitiatorPanel setFrame:mk_panel_rect_for_cg_point(cgX, cgY, kMKInitiatorSize) display:NO];
        [gInitiatorPanel orderFrontRegardless];

        // 稍等 WindowServer 完成面板呈现，重新读取实时光标位置并居中面板后再注入合成左键按下。
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(20 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gInitiatorView.generation != gen || !gInitiatorView.awaitingMouseDown) {
                return;
            }
            CGPoint livePt = CGPointMake(cgX, cgY);
            CGEventRef posEv = CGEventCreate(NULL);
            if (posEv != NULL) {
                livePt = CGEventGetLocation(posEv);
                CFRelease(posEv);
            }
            [gInitiatorPanel setFrame:mk_panel_rect_for_cg_point(livePt.x, livePt.y, kMKInitiatorSize) display:NO];
            [gInitiatorPanel orderFrontRegardless];

            CGEventRef downEv = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, livePt, kCGMouseButtonLeft);
            if (downEv != NULL) {
                CGEventSetIntegerValueField(downEv, kCGEventSourceUserData, kMKDndEventTag);
                CGEventSetIntegerValueField(downEv, kCGMouseEventClickState, 1);
                CGEventPost(kCGHIDEventTap, downEv);
                CFRelease(downEv);
            }
        });

        // 看门狗：若 600ms 内未成功拉起原生拖拽会话，自动隐藏面板并通知上层回退，避免残留透明遮罩。
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(600 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
            if (gInitiatorView.generation == gen && gInitiatorView.awaitingMouseDown && !gInitiatorView.sessionActive) {
                gInitiatorView.awaitingMouseDown = NO;
                [gInitiatorPanel setIgnoresMouseEvents:NO];
                [gInitiatorPanel orderOut:nil];
                goDarwinDnDTargetEnded(0, "watchdog timeout: mouseDown not received");
            }
        });
    });
    return 0;
}

void mk_dnd_cancel_target(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gInitiatorView != nil) {
            gInitiatorView.awaitingMouseDown = NO;
        }
        if (gInitiatorPanel != nil) {
            [gInitiatorPanel setIgnoresMouseEvents:NO];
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
                    [target activateWithOptions:0];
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
    });
}
