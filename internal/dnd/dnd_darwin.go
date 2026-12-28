//go:build darwin

package dnd

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation -framework CoreGraphics -framework ApplicationServices
#include <stdlib.h>
#include <stdint.h>

extern void mk_dnd_init(void);
extern void mk_dnd_probe_show(double cgX, double cgY);
extern void mk_dnd_probe_hide(void);
extern void mk_dnd_cancel_source(void);
extern int mk_dnd_begin_target(double cgX, double cgY, int kind, const char *filesNewline, const void *data, int dataLen);
extern void mk_dnd_cancel_target(void);
extern void mk_dnd_ghost_show(double cgX, double cgY, const char *labelUTF8);
extern void mk_dnd_ghost_move(double cgX, double cgY);
extern void mk_dnd_ghost_hide(void);
extern void mk_dnd_drop_paste_at(double cgX, double cgY);
extern void mk_dnd_progress_show(const char *titleUTF8, const char *subUTF8, int percent, int state);
extern void mk_dnd_progress_hide(void);
extern void mk_dnd_shutdown(void);
*/
import "C"

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unsafe"

	"minikvm/internal/proto"
)

const (
	cKindFiles = 1
	cKindImage = 2
	cKindText  = 3
)

type darwinBackend struct {
	mu                 sync.Mutex
	probeCh            chan Payload
	probeActive        bool
	onTargetEnd        func(completed bool, detail string)
	physicalLeftDownFn func() bool
}

var (
	darwinMu sync.Mutex
	darwinBe *darwinBackend
)

// NewBackend returns the macOS AppKit dual-NSPanel drag-and-drop backend.
func NewBackend() Backend {
	return &darwinBackend{}
}

func (b *darwinBackend) Start(_ context.Context) error {
	darwinMu.Lock()
	darwinBe = b
	darwinMu.Unlock()
	C.mk_dnd_init()
	return nil
}

func (b *darwinBackend) SetPhysicalLeftDownFunc(fn func() bool) {
	b.mu.Lock()
	b.physicalLeftDownFn = fn
	b.mu.Unlock()
}

func (b *darwinBackend) Stop() {
	b.mu.Lock()
	b.probeActive = false
	b.onTargetEnd = nil
	b.mu.Unlock()
	C.mk_dnd_shutdown()
	darwinMu.Lock()
	if darwinBe == b {
		darwinBe = nil
	}
	darwinMu.Unlock()
}

func (b *darwinBackend) ProbeCapture(x, y float64, timeout time.Duration) (Payload, bool) {
	if timeout <= 0 {
		timeout = 140 * time.Millisecond
	}
	ch := make(chan Payload, 1)
	b.mu.Lock()
	b.probeCh = ch
	b.probeActive = true
	b.mu.Unlock()

	C.mk_dnd_probe_show(C.double(x), C.double(y))

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case payload := <-ch:
		b.mu.Lock()
		b.probeActive = false
		b.probeCh = nil
		b.mu.Unlock()
		C.mk_dnd_probe_hide()
		if payload.Empty() {
			return Payload{}, false
		}
		return payload, true
	case <-timer.C:
		b.mu.Lock()
		b.probeActive = false
		b.probeCh = nil
		b.mu.Unlock()
		C.mk_dnd_probe_hide()
		return Payload{}, false
	}
}

func (b *darwinBackend) CancelSourceDrag() {
	C.mk_dnd_cancel_source()
}

func (b *darwinBackend) BeginTargetDrag(x, y float64, payload Payload, onEnd func(completed bool, detail string)) error {
	if payload.Empty() {
		return errors.New("empty drag payload")
	}

	var cKind C.int
	var cFiles *C.char
	var cData unsafe.Pointer
	var cDataLen C.int

	switch payload.Kind {
	case proto.ClipKindFiles:
		cKind = cKindFiles
		cFiles = C.CString(strings.Join(payload.Files, "\n"))
		defer C.free(unsafe.Pointer(cFiles))
	case proto.ClipKindImage:
		cKind = cKindImage
		if len(payload.Data) > 0 {
			cData = C.CBytes(payload.Data)
			defer C.free(cData)
			cDataLen = C.int(len(payload.Data))
		}
	case proto.ClipKindText:
		cKind = cKindText
		if len(payload.Data) > 0 {
			cData = C.CBytes(payload.Data)
			defer C.free(cData)
			cDataLen = C.int(len(payload.Data))
		}
	default:
		return errors.New("unsupported drag payload kind")
	}

	b.mu.Lock()
	b.onTargetEnd = onEnd
	b.mu.Unlock()

	if rc := C.mk_dnd_begin_target(C.double(x), C.double(y), cKind, cFiles, cData, cDataLen); rc != 0 {
		b.mu.Lock()
		b.onTargetEnd = nil
		b.mu.Unlock()
		return errors.New("failed to start macOS native dragging session")
	}
	return nil
}

func (b *darwinBackend) CancelTargetDrag() {
	C.mk_dnd_cancel_target()
}

func (b *darwinBackend) ShowGhost(x, y float64, label string) {
	cLabel := C.CString(label)
	defer C.free(unsafe.Pointer(cLabel))
	C.mk_dnd_ghost_show(C.double(x), C.double(y), cLabel)
}

func (b *darwinBackend) MoveGhost(x, y float64) {
	C.mk_dnd_ghost_move(C.double(x), C.double(y))
}

func (b *darwinBackend) HideGhost() {
	C.mk_dnd_ghost_hide()
}

func (b *darwinBackend) PerformDropPasteAt(x, y float64) {
	C.mk_dnd_drop_paste_at(C.double(x), C.double(y))
}

func (b *darwinBackend) ShowProgress(title, subtitle string, percent int, state int) {
	cTitle := C.CString(title)
	cSub := C.CString(subtitle)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cSub))
	C.mk_dnd_progress_show(cTitle, cSub, C.int(percent), C.int(state))
}

func (b *darwinBackend) HideProgress() {
	C.mk_dnd_progress_hide()
}

//export goDarwinDnDCaptured
func goDarwinDnDCaptured(kind C.int, filesCStr *C.char, dataPtr unsafe.Pointer, dataLen C.int) {
	darwinMu.Lock()
	b := darwinBe
	darwinMu.Unlock()
	if b == nil {
		return
	}

	var p Payload
	switch int(kind) {
	case cKindFiles:
		if filesCStr != nil {
			raw := C.GoString(filesCStr)
			for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
				if line != "" {
					p.Files = append(p.Files, line)
				}
			}
			if len(p.Files) > 0 {
				p.Kind = proto.ClipKindFiles
			}
		}
	case cKindImage:
		if dataPtr != nil && dataLen > 0 {
			p.Kind = proto.ClipKindImage
			p.Data = C.GoBytes(dataPtr, dataLen)
		}
	case cKindText:
		if dataPtr != nil && dataLen > 0 {
			p.Kind = proto.ClipKindText
			p.Data = C.GoBytes(dataPtr, dataLen)
		}
	}

	if p.Empty() {
		return
	}

	b.mu.Lock()
	ch := b.probeCh
	active := b.probeActive
	b.mu.Unlock()
	if active && ch != nil {
		select {
		case ch <- p:
		default:
		}
	}
}

//export goDarwinDnDTargetEnded
func goDarwinDnDTargetEnded(completed C.int, detail *C.char) {
	darwinMu.Lock()
	b := darwinBe
	darwinMu.Unlock()
	if b == nil {
		return
	}
	var detailStr string
	if detail != nil {
		detailStr = C.GoString(detail)
	}
	b.mu.Lock()
	cb := b.onTargetEnd
	b.onTargetEnd = nil
	b.mu.Unlock()
	if cb != nil {
		go cb(completed != 0, detailStr)
	}
}
