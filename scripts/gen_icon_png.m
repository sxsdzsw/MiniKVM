#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <math.h>

static void addSquirclePath(CGContextRef ctx, CGRect rect, CGFloat radius) {
    // Smooth macOS-style superellipse rounded rect
    CGPathRef path = CGPathCreateWithRoundedRect(rect, radius, radius, NULL);
    CGContextAddPath(ctx, path);
    CGPathRelease(path);
}

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        if (argc < 2) {
            fprintf(stderr, "usage: gen_icon_png <out.png>\n");
            return 1;
        }
        NSString *outPath = [NSString stringWithUTF8String:argv[1]];
        const int S = 1024;

        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
            initWithBitmapDataPlanes:NULL
                          pixelsWide:S
                          pixelsHigh:S
                       bitsPerSample:8
                     samplesPerPixel:4
                            hasAlpha:YES
                            isPlanar:NO
                      colorSpaceName:NSCalibratedRGBColorSpace
                         bytesPerRow:0
                        bitsPerPixel:0];
        [rep setSize:NSMakeSize(S, S)];

        NSGraphicsContext *nsCtx = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
        [NSGraphicsContext saveGraphicsState];
        [NSGraphicsContext setCurrentContext:nsCtx];

        CGContextRef ctx = [nsCtx CGContext];
        CGContextSetAllowsAntialiasing(ctx, true);
        CGContextSetShouldAntialias(ctx, true);
        CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);

        // macOS HIG icon canvas: 824x824 centered inside 1024x1024 (100px safe margin)
        CGRect tile = CGRectMake(100, 100, 824, 824);
        CGFloat cornerR = 186.0;

        // 1. Soft outer drop shadow for the squircle tile
        CGContextSaveGState(ctx);
        CGColorRef shadowCol = CGColorCreateGenericRGB(0.02, 0.10, 0.24, 0.32);
        CGContextSetShadowWithColor(ctx, CGSizeMake(0, -18), 34, shadowCol);
        CGColorRelease(shadowCol);
        addSquirclePath(ctx, tile, cornerR);
        CGContextSetRGBFillColor(ctx, 0.04, 0.22, 0.48, 1.0);
        CGContextFillPath(ctx);
        CGContextRestoreGState(ctx);

        // 2. Clip to squircle and paint deep ocean blue -> electric cyan diagonal gradient
        CGContextSaveGState(ctx);
        addSquirclePath(ctx, tile, cornerR);
        CGContextClip(ctx);

        CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
        CGFloat gradColors[] = {
            0.03, 0.14, 0.36, 1.0,  // deep ocean navy (bottom-left)
            0.04, 0.34, 0.62, 1.0,  // mid marine blue
            0.00, 0.68, 0.92, 1.0,  // vivid cyan
            0.05, 0.85, 0.99, 1.0   // luminous sky cyan (top-right)
        };
        CGFloat gradLocs[] = {0.0, 0.36, 0.74, 1.0};
        CGGradientRef bgGrad = CGGradientCreateWithColorComponents(cs, gradColors, gradLocs, 4);
        CGContextDrawLinearGradient(ctx, bgGrad,
                                    CGPointMake(120, 120),
                                    CGPointMake(900, 910),
                                    kCGGradientDrawsBeforeStartLocation | kCGGradientDrawsAfterEndLocation);
        CGGradientRelease(bgGrad);

        // Subtle radial glow in upper-right
        CGFloat glowColors[] = {
            0.40, 0.94, 1.00, 0.32,
            0.00, 0.75, 0.96, 0.00
        };
        CGFloat glowLocs[] = {0.0, 1.0};
        CGGradientRef glowGrad = CGGradientCreateWithColorComponents(cs, glowColors, glowLocs, 2);
        CGContextDrawRadialGradient(ctx, glowGrad,
                                    CGPointMake(760, 790), 0,
                                    CGPointMake(760, 790), 460, 0);
        CGGradientRelease(glowGrad);

        // Subtle inner rim specular border
        addSquirclePath(ctx, CGRectInset(tile, 3, 3), cornerR - 3);
        CGContextSetRGBStrokeColor(ctx, 1.0, 1.0, 1.0, 0.24);
        CGContextSetLineWidth(ctx, 5.0);
        CGContextStrokePath(ctx);

        // 3. Draw two sleek frosted translucent monitors side by side
        // Coordinates in CoreGraphics: origin is bottom-left.
        CGFloat monW = 316.0;
        CGFloat monH = 224.0;
        CGFloat gap = 28.0;
        CGFloat leftX = 512.0 - gap / 2.0 - monW;
        CGFloat rightX = 512.0 + gap / 2.0;
        CGFloat monY = 430.0;
        CGFloat monR = 24.0;

        CGFloat xs[2] = {leftX, rightX};
        for (int i = 0; i < 2; i++) {
            CGFloat mx = xs[i];
            CGRect body = CGRectMake(mx, monY, monW, monH);

            // Monitor stand neck & base
            CGContextSaveGState(ctx);
            CGColorRef mShadow = CGColorCreateGenericRGB(0.01, 0.08, 0.20, 0.28);
            CGContextSetShadowWithColor(ctx, CGSizeMake(0, -10), 18, mShadow);
            CGColorRelease(mShadow);

            // Neck
            CGFloat neckW = 54.0, neckH = 38.0;
            CGRect neck = CGRectMake(mx + (monW - neckW) / 2.0, monY - neckH + 4.0, neckW, neckH);
            CGContextSetRGBFillColor(ctx, 0.85, 0.95, 1.0, 0.55);
            CGContextFillRect(ctx, neck);

            // Base pill
            CGFloat baseW = 118.0, baseH = 16.0;
            CGRect baseRect = CGRectMake(mx + (monW - baseW) / 2.0, monY - neckH - 6.0, baseW, baseH);
            CGPathRef basePath = CGPathCreateWithRoundedRect(baseRect, 8.0, 8.0, NULL);
            CGContextAddPath(ctx, basePath);
            CGContextSetRGBFillColor(ctx, 0.90, 0.97, 1.0, 0.72);
            CGContextFillPath(ctx);
            CGPathRelease(basePath);

            // Monitor outer frosted shell
            CGPathRef bodyPath = CGPathCreateWithRoundedRect(body, monR, monR, NULL);
            CGContextAddPath(ctx, bodyPath);
            CGContextSetRGBFillColor(ctx, 0.88, 0.96, 1.0, 0.26);
            CGContextFillPath(ctx);

            // Bottom chin highlight
            CGContextSaveGState(ctx);
            CGContextAddPath(ctx, bodyPath);
            CGContextClip(ctx);
            CGContextSetRGBFillColor(ctx, 0.92, 0.98, 1.0, 0.42);
            CGContextFillRect(ctx, CGRectMake(mx, monY, monW, 38.0));

            // Inner screen glass pane
            CGRect screen = CGRectMake(mx + 14.0, monY + 38.0, monW - 28.0, monH - 52.0);
            CGPathRef screenPath = CGPathCreateWithRoundedRect(screen, 10.0, 10.0, NULL);
            CGContextAddPath(ctx, screenPath);
            CGContextSetRGBFillColor(ctx, 0.05, 0.25, 0.50, 0.22);
            CGContextFillPath(ctx);

            // Diagonal glass sheen on screen
            CGContextAddPath(ctx, screenPath);
            CGContextClip(ctx);
            CGContextBeginPath(ctx);
            CGContextMoveToPoint(ctx, screen.origin.x + screen.size.width * 0.35, screen.origin.y + screen.size.height);
            CGContextAddLineToPoint(ctx, screen.origin.x + screen.size.width, screen.origin.y + screen.size.height);
            CGContextAddLineToPoint(ctx, screen.origin.x + screen.size.width, screen.origin.y);
            CGContextAddLineToPoint(ctx, screen.origin.x + screen.size.width * 0.72, screen.origin.y);
            CGContextClosePath(ctx);
            CGContextSetRGBFillColor(ctx, 1.0, 1.0, 1.0, 0.14);
            CGContextFillPath(ctx);
            CGPathRelease(screenPath);
            CGContextRestoreGState(ctx);

            // Crisp white translucent frame stroke
            CGContextAddPath(ctx, bodyPath);
            CGContextSetRGBStrokeColor(ctx, 0.95, 0.99, 1.0, 0.82);
            CGContextSetLineWidth(ctx, 7.0);
            CGContextStrokePath(ctx);
            CGPathRelease(bodyPath);
            CGContextRestoreGState(ctx);
        }

        // 4. Luminous curved flow arc bridging from left monitor into right monitor
        CGContextSaveGState(ctx);
        CGColorRef arcGlow = CGColorCreateGenericRGB(0.35, 0.96, 1.0, 0.95);
        CGContextSetShadowWithColor(ctx, CGSizeMake(0, 0), 22, arcGlow);
        CGColorRelease(arcGlow);

        // Soft outer glow stroke
        CGContextBeginPath(ctx);
        CGContextMoveToPoint(ctx, leftX + 145, monY + 102);
        CGContextAddQuadCurveToPoint(ctx, 512, monY + 185, rightX + 112, monY + 146);
        CGContextSetRGBStrokeColor(ctx, 0.60, 0.97, 1.0, 0.55);
        CGContextSetLineWidth(ctx, 20.0);
        CGContextSetLineCap(ctx, kCGLineCapRound);
        CGContextStrokePath(ctx);

        // Crisp bright white-cyan core beam
        CGContextBeginPath(ctx);
        CGContextMoveToPoint(ctx, leftX + 165, monY + 110);
        CGContextAddQuadCurveToPoint(ctx, 512, monY + 182, rightX + 112, monY + 146);
        CGContextSetRGBStrokeColor(ctx, 0.96, 1.0, 1.0, 0.96);
        CGContextSetLineWidth(ctx, 9.0);
        CGContextSetLineCap(ctx, kCGLineCapRound);
        CGContextStrokePath(ctx);
        CGContextRestoreGState(ctx);

        // 5. Crisp classic pointer cursor arrow landing on the right monitor
        CGContextSaveGState(ctx);
        CGColorRef curGlow = CGColorCreateGenericRGB(0.0, 0.14, 0.34, 0.45);
        CGContextSetShadowWithColor(ctx, CGSizeMake(0, -8), 16, curGlow);
        CGColorRelease(curGlow);

        CGFloat cx = rightX + 96.0;
        CGFloat cy = monY + 166.0;
        CGContextBeginPath(ctx);
        CGContextMoveToPoint(ctx, cx, cy);                    // Tip (top-left of arrow)
        CGContextAddLineToPoint(ctx, cx, cy - 108);           // Left vertical edge
        CGContextAddLineToPoint(ctx, cx + 29, cy - 82);       // Inner notch left
        CGContextAddLineToPoint(ctx, cx + 48, cy - 118);      // Tail left
        CGContextAddLineToPoint(ctx, cx + 67, cy - 108);      // Tail right
        CGContextAddLineToPoint(ctx, cx + 48, cy - 72);       // Inner notch right
        CGContextAddLineToPoint(ctx, cx + 84, cy - 72);       // Right wing
        CGContextClosePath(ctx);

        CGContextSetRGBFillColor(ctx, 1.0, 1.0, 1.0, 0.98);
        CGContextFillPath(ctx);

        // Crisp light cyan-white outline
        CGContextBeginPath(ctx);
        CGContextMoveToPoint(ctx, cx, cy);
        CGContextAddLineToPoint(ctx, cx, cy - 108);
        CGContextAddLineToPoint(ctx, cx + 29, cy - 82);
        CGContextAddLineToPoint(ctx, cx + 48, cy - 118);
        CGContextAddLineToPoint(ctx, cx + 67, cy - 108);
        CGContextAddLineToPoint(ctx, cx + 48, cy - 72);
        CGContextAddLineToPoint(ctx, cx + 84, cy - 72);
        CGContextClosePath(ctx);
        CGContextSetRGBStrokeColor(ctx, 0.72, 0.97, 1.0, 0.95);
        CGContextSetLineWidth(ctx, 4.0);
        CGContextSetLineJoin(ctx, kCGLineJoinRound);
        CGContextStrokePath(ctx);
        CGContextRestoreGState(ctx);

        CGColorSpaceRelease(cs);
        CGContextRestoreGState(ctx);
        [NSGraphicsContext restoreGraphicsState];

        NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        if (![png writeToFile:outPath atomically:YES]) {
            fprintf(stderr, "failed to write %s\n", argv[1]);
            return 1;
        }
        return 0;
    }
}
