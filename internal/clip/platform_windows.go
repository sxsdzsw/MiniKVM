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
	user32Clip               = syscall.NewLazyDLL("user32.dll")
	kernel32Clip             = syscall.NewLazyDLL("kernel32.dll")
	shell32Clip              = syscall.NewLazyDLL("shell32.dll")
	procOpenClipboard        = user32Clip.NewProc("OpenClipboard")
	procCloseClipboard       = user32Clip.NewProc("CloseClipboard")
	procEmptyClipboard       = user32Clip.NewProc("EmptyClipboard")
	procGetClipData          = user32Clip.NewProc("GetClipboardData")
	procSetClipData          = user32Clip.NewProc("SetClipboardData")
	procIsFormatAvail        = user32Clip.NewProc("IsClipboardFormatAvailable")
	procRegisterClipFormatW  = user32Clip.NewProc("RegisterClipboardFormatW")
	procGetClipSeqNum        = user32Clip.NewProc("GetClipboardSequenceNumber")
	procGlobalAlloc          = kernel32Clip.NewProc("GlobalAlloc")
	procGlobalLock           = kernel32Clip.NewProc("GlobalLock")
	procGlobalUnlock         = kernel32Clip.NewProc("GlobalUnlock")
	procGlobalSize           = kernel32Clip.NewProc("GlobalSize")
	procDragQueryFileW       = shell32Clip.NewProc("DragQueryFileW")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
	gmemMoveable  = 0x0002
)

var pngFormatID uintptr

func getPNGFormat() uintptr {
	if pngFormatID == 0 {
		name, _ := syscall.UTF16PtrFromString("PNG")
		pngFormatID, _, _ = procRegisterClipFormatW.Call(uintptr(unsafe.Pointer(name)))
	}
	return pngFormatID
}

// ClipboardSeq returns Windows GetClipboardSequenceNumber to avoid polling unchanged clipboards or echo loops.
func ClipboardSeq() int64 {
	if procGetClipSeqNum.Find() != nil {
		return 0
	}
	seq, _, _ := procGetClipSeqNum.Call()
	return int64(seq)
}

// ReadLocalClipboard reads CF_HDROP (files), PNG/CF_DIB (image), or CF_UNICODETEXT on Windows.
func ReadLocalClipboard() (Snapshot, bool) {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return Snapshot{}, false
	}
	defer procCloseClipboard.Call()

	// 1. Files (CF_HDROP) -> lazy transfer metadata.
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

	// 2. Native PNG format (if available).
	if pngFmt := getPNGFormat(); pngFmt != 0 {
		if avail, _, _ := procIsFormatAvail.Call(pngFmt); avail != 0 {
			if raw, ok := readGlobalBytes(pngFmt); ok && len(raw) > 0 {
				return Snapshot{
					Kind: proto.ClipKindImage,
					Data: raw,
					Hash: HashBytes(raw),
				}, true
			}
		}
	}

	// 3. Standard Windows CF_DIB bitmap -> convert to PNG.
	if avail, _, _ := procIsFormatAvail.Call(cfDIB); avail != 0 {
		if dib, ok := readGlobalBytes(cfDIB); ok && len(dib) >= 40 {
			if pngBytes, err := DIBToPNG(dib); err == nil && len(pngBytes) > 0 {
				return Snapshot{
					Kind: proto.ClipKindImage,
					Data: pngBytes,
					Hash: HashBytes(pngBytes),
				}, true
			}
		}
	}

	// 4. Plain UTF-16 text.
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

// WriteLocalClipboard writes text, PNG+CF_DIB image, or CF_HDROP files to the Windows clipboard.
func WriteLocalClipboard(kind proto.ClipKind, data []byte, files []string) error {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return errors.New("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	switch kind {
	case proto.ClipKindText:
		encoded := utf16.Encode([]rune(string(data)))
		encoded = append(encoded, 0)
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&encoded[0])), len(encoded)*2)
		return setGlobalBytes(cfUnicodeText, raw)

	case proto.ClipKindImage:
		// Write both PNG and CF_DIB for maximum compatibility across Windows apps.
		if pngFmt := getPNGFormat(); pngFmt != 0 {
			_ = setGlobalBytes(pngFmt, data)
		}
		dib, err := PNGToDIB(data)
		if err != nil {
			return err
		}
		return setGlobalBytes(cfDIB, dib)

	case proto.ClipKindFiles:
		if len(files) == 0 {
			return nil
		}
		// DROPFILES header (20 bytes): pFiles=20, pt=(0,0), fNC=0, fWide=1
		var u16 []uint16
		for _, f := range files {
			u16 = append(u16, utf16.Encode([]rune(f))...)
			u16 = append(u16, 0)
		}
		u16 = append(u16, 0) // double-null terminator

		buf := make([]byte, 20+len(u16)*2)
		buf[0] = 20 // pFiles offset (little-endian uint32 = 20)
		buf[16] = 1 // fWide = TRUE
		dst := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[20])), len(u16))
		copy(dst, u16)
		return setGlobalBytes(cfHDrop, buf)
	}
	return nil
}

func readGlobalBytes(format uintptr) ([]byte, bool) {
	hMem, _, _ := procGetClipData.Call(format)
	if hMem == 0 {
		return nil, false
	}
	size, _, _ := procGlobalSize.Call(hMem)
	if size == 0 {
		return nil, false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, false
	}
	defer procGlobalUnlock.Call(hMem)

	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))
	out := make([]byte, len(src))
	copy(out, src)
	return out, true
}

func setGlobalBytes(format uintptr, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return errors.New("GlobalAlloc failed")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return errors.New("GlobalLock failed")
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data))
	copy(dst, data)
	procGlobalUnlock.Call(hMem)

	if setRet, _, _ := procSetClipData.Call(format, hMem); setRet == 0 {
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
