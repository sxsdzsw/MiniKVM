//go:build windows

package clip

import (
	"errors"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"minikvm/internal/proto"
)

var (
	user32Clip          = syscall.NewLazyDLL("user32.dll")
	kernel32Clip        = syscall.NewLazyDLL("kernel32.dll")
	shell32Clip         = syscall.NewLazyDLL("shell32.dll")
	procOpenClipboard   = user32Clip.NewProc("OpenClipboard")
	procCloseClipboard  = user32Clip.NewProc("CloseClipboard")
	procEmptyClipboard  = user32Clip.NewProc("EmptyClipboard")
	procGetClipData     = user32Clip.NewProc("GetClipboardData")
	procSetClipData     = user32Clip.NewProc("SetClipboardData")
	procIsFormatAvail   = user32Clip.NewProc("IsClipboardFormatAvailable")
	procGlobalAlloc     = kernel32Clip.NewProc("GlobalAlloc")
	procGlobalLock      = kernel32Clip.NewProc("GlobalLock")
	procGlobalUnlock    = kernel32Clip.NewProc("GlobalUnlock")
	procDragQueryFileW  = shell32Clip.NewProc("DragQueryFileW")
)

const (
	cfUnicodeText = 13
	cfHDrop       = 15
	gmemMoveable  = 0x0002
)

// ReadLocalClipboard reads CF_HDROP (files) or CF_UNICODETEXT from the Windows clipboard.
func ReadLocalClipboard() (Snapshot, bool) {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return Snapshot{}, false
	}
	defer procCloseClipboard.Call()

	// 1. Prefer CF_HDROP (copied files -> lazy transfer metadata).
	if avail, _, _ := procIsFormatAvail.Call(cfHDrop); avail != 0 {
		hDrop, _, _ := procGetClipData.Call(cfHDrop)
		if hDrop != 0 {
			count, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
			if count > 0 {
				files := make([]string, 0, count)
				for i := uintptr(0); i < count; i++ {
					buf := make([]uint16, 1024)
					n, _, _ := procDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
					if n > 0 {
						files = append(files, syscall.UTF16ToString(buf[:n]))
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
		}
	}

	// 2. Plain UTF-16 text.
	if avail, _, _ := procIsFormatAvail.Call(cfUnicodeText); avail != 0 {
		hMem, _, _ := procGetClipData.Call(cfUnicodeText)
		if hMem != 0 {
			ptr, _, _ := procGlobalLock.Call(hMem)
			if ptr != 0 {
				defer procGlobalUnlock.Call(hMem)
				text := utf16PtrToString((*uint16)(unsafe.Pointer(ptr)))
				raw := []byte(text)
				return Snapshot{
					Kind: proto.ClipKindText,
					Data: raw,
					Hash: HashBytes(raw),
				}, true
			}
		}
	}

	return Snapshot{}, false
}

// WriteLocalClipboard writes text to the Windows clipboard (image/file drop stubs ready for Phase 2 extension).
func WriteLocalClipboard(kind proto.ClipKind, data []byte, _ []string) error {
	if kind != proto.ClipKindText {
		return nil
	}
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return errors.New("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	encoded := utf16.Encode([]rune(string(data)))
	encoded = append(encoded, 0)
	size := uintptr(len(encoded) * 2)

	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return errors.New("GlobalAlloc failed")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return errors.New("GlobalLock failed")
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(encoded))
	copy(dst, encoded)
	procGlobalUnlock.Call(hMem)

	if setRet, _, _ := procSetClipData.Call(cfUnicodeText, hMem); setRet == 0 {
		return errors.New("SetClipboardData failed")
	}
	return nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var out []uint16
	for cur := p; *cur != 0; cur = (*uint16)(unsafe.Add(unsafe.Pointer(cur), 2)) {
		out = append(out, *cur)
	}
	return string(utf16.Decode(out))
}
