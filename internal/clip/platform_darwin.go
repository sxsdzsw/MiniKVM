//go:build darwin

package clip

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>

extern long long mk_pb_change_count(void);
extern char* mk_pb_read_files(void);
extern void* mk_pb_read_image_png(int *outLen);
extern char* mk_pb_read_text(void);
extern void mk_pb_write_text(const char* text);
extern void mk_pb_write_image_png(const void* data, int length);
extern void mk_pb_write_files(const char* newlineSeparatedPaths);
*/
import "C"

import (
	"strings"
	"unsafe"

	"minikvm/internal/proto"
)

// ClipboardSeq returns macOS NSPasteboard.changeCount to avoid unnecessary reads or echo loops.
func ClipboardSeq() int64 {
	return int64(C.mk_pb_change_count())
}

// ReadLocalClipboard reads NSPasteboardTypeFileURL, PNG/TIFF image, or text on macOS.
func ReadLocalClipboard() (Snapshot, bool) {
	// 1. Files (lazy transfer metadata).
	if cFiles := C.mk_pb_read_files(); cFiles != nil {
		raw := C.GoString(cFiles)
		C.free(unsafe.Pointer(cFiles))
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		var files []string
		for _, l := range lines {
			if l != "" {
				files = append(files, l)
			}
		}
		if len(files) > 0 {
			return Snapshot{
				Kind:  proto.ClipKindFiles,
				Files: files,
				Hash:  HashBytes([]byte("files:" + strings.Join(files, "\n"))),
			}, true
		}
	}

	// 2. Image (PNG or TIFF converted to PNG).
	var imgLen C.int
	if cImg := C.mk_pb_read_image_png(&imgLen); cImg != nil && imgLen > 0 {
		raw := C.GoBytes(cImg, imgLen)
		C.free(cImg)
		return Snapshot{
			Kind: proto.ClipKindImage,
			Data: raw,
			Hash: HashBytes(raw),
		}, true
	}

	// 3. Plain text.
	if cText := C.mk_pb_read_text(); cText != nil {
		text := C.GoString(cText)
		C.free(unsafe.Pointer(cText))
		if text != "" {
			raw := []byte(text)
			return Snapshot{
				Kind: proto.ClipKindText,
				Data: raw,
				Hash: HashBytes(raw),
			}, true
		}
	}

	return Snapshot{}, false
}

// WriteLocalClipboard writes text, PNG image, or file URLs to macOS NSPasteboard.
func WriteLocalClipboard(kind proto.ClipKind, data []byte, files []string) error {
	switch kind {
	case proto.ClipKindText:
		cs := C.CString(string(data))
		defer C.free(unsafe.Pointer(cs))
		C.mk_pb_write_text(cs)
	case proto.ClipKindImage:
		if len(data) > 0 {
			C.mk_pb_write_image_png(unsafe.Pointer(&data[0]), C.int(len(data)))
		}
	case proto.ClipKindFiles:
		cs := C.CString(strings.Join(files, "\n"))
		defer C.free(unsafe.Pointer(cs))
		C.mk_pb_write_files(cs)
	}
	return nil
}
