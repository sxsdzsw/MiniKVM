//go:build darwin

package clip

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>

extern char* mk_pb_read_files(void);
extern char* mk_pb_read_text(void);
extern void mk_pb_write_text(const char* text);
extern void mk_pb_write_files(const char* newlineSeparatedPaths);
*/
import "C"

import (
	"strings"
	"unsafe"

	"minikvm/internal/proto"
)

// ReadLocalClipboard reads NSPasteboardTypeFileURL or NSPasteboardTypeString on macOS.
func ReadLocalClipboard() (Snapshot, bool) {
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

// WriteLocalClipboard writes text or file URLs to macOS NSPasteboard.
func WriteLocalClipboard(kind proto.ClipKind, data []byte, files []string) error {
	switch kind {
	case proto.ClipKindText:
		cs := C.CString(string(data))
		defer C.free(unsafe.Pointer(cs))
		C.mk_pb_write_text(cs)
	case proto.ClipKindFiles:
		cs := C.CString(strings.Join(files, "\n"))
		defer C.free(unsafe.Pointer(cs))
		C.mk_pb_write_files(cs)
	}
	return nil
}
