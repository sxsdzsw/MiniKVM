#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

char* mk_pb_read_files(void) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        NSArray *classes = @[ [NSURL class] ];
        NSDictionary *options = @{ NSPasteboardURLReadingFileURLsOnlyKey : @YES };
        NSArray *urls = [pb readObjectsForClasses:classes options:options];
        if (urls == nil || [urls count] == 0) {
            return NULL;
        }
        NSMutableArray *paths = [NSMutableArray arrayWithCapacity:[urls count]];
        for (NSURL *u in urls) {
            if ([u isFileURL] && [u path] != nil) {
                [paths addObject:[u path]];
            }
        }
        if ([paths count] == 0) {
            return NULL;
        }
        NSString *joined = [paths componentsJoinedByString:@"\n"];
        const char *utf8 = [joined UTF8String];
        return utf8 ? strdup(utf8) : NULL;
    }
}

void* mk_pb_read_image_png(int *outLen) {
    @autoreleasepool {
        *outLen = 0;
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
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
        if (pngData == nil || [pngData length] == 0) {
            return NULL;
        }
        NSUInteger len = [pngData length];
        void *buf = malloc(len);
        if (buf == NULL) {
            return NULL;
        }
        memcpy(buf, [pngData bytes], len);
        *outLen = (int)len;
        return buf;
    }
}

char* mk_pb_read_text(void) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        NSString *str = [pb stringForType:NSPasteboardTypeString];
        if (str == nil) {
            return NULL;
        }
        const char *utf8 = [str UTF8String];
        return utf8 ? strdup(utf8) : NULL;
    }
}

void mk_pb_write_text(const char* text) {
    @autoreleasepool {
        if (text == NULL) return;
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        NSString *str = [NSString stringWithUTF8String:text];
        if (str != nil) {
            [pb setString:str forType:NSPasteboardTypeString];
        }
    }
}

void mk_pb_write_image_png(const void* data, int length) {
    @autoreleasepool {
        if (data == NULL || length <= 0) return;
        NSData *nsData = [NSData dataWithBytes:data length:(NSUInteger)length];
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        [pb setData:nsData forType:NSPasteboardTypePNG];
    }
}

void mk_pb_write_files(const char* newlineSeparatedPaths) {
    @autoreleasepool {
        if (newlineSeparatedPaths == NULL) return;
        NSString *raw = [NSString stringWithUTF8String:newlineSeparatedPaths];
        if (raw == nil) return;
        NSArray<NSString *> *lines = [raw componentsSeparatedByString:@"\n"];
        NSMutableArray<NSURL *> *urls = [NSMutableArray arrayWithCapacity:[lines count]];
        for (NSString *line in lines) {
            if ([line length] > 0) {
                [urls addObject:[NSURL fileURLWithPath:line]];
            }
        }
        if ([urls count] == 0) return;
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        [pb writeObjects:urls];
    }
}
