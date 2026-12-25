//go:build darwin

package tray

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation
#include <stdlib.h>

extern void mk_tray_run(const char* title, const char* statusText);
extern void mk_tray_set_status(const char* title, const char* statusText);
extern void mk_tray_quit(void);
*/
import "C"

import (
	"context"
	"sync"
	"unsafe"
)

var (
	mu              sync.Mutex
	onOpenUI        func()
	onSessionLock   func()
	onSessionUnlock func()
	onQuit          func()
)

//export goTrayOnOpenUI
func goTrayOnOpenUI() {
	mu.Lock()
	cb := onOpenUI
	mu.Unlock()
	if cb != nil {
		go cb()
	}
}

//export goTrayOnSessionLock
func goTrayOnSessionLock() {
	mu.Lock()
	cb := onSessionLock
	mu.Unlock()
	if cb != nil {
		go cb()
	}
}

//export goTrayOnSessionUnlock
func goTrayOnSessionUnlock() {
	mu.Lock()
	cb := onSessionUnlock
	mu.Unlock()
	if cb != nil {
		go cb()
	}
}

//export goTrayOnQuit
func goTrayOnQuit() {
	mu.Lock()
	cb := onQuit
	mu.Unlock()
	if cb != nil {
		go cb()
	}
}

// Run starts the macOS NSStatusBar menu bar icon on the calling (main) OS thread.
// It blocks until ctx is canceled or the user clicks Quit.
func Run(ctx context.Context, opts Options) {
	mu.Lock()
	onOpenUI = opts.OnOpenUI
	onSessionLock = opts.OnSessionLock
	onSessionUnlock = opts.OnSessionUnlock
	onQuit = opts.OnQuit
	mu.Unlock()

	go func() {
		<-ctx.Done()
		C.mk_tray_quit()
	}()

	title := opts.Title
	if title == "" {
		title = "MK"
	}
	status := opts.Tooltip
	if status == "" {
		status = "MiniKVM"
	}

	cTitle := C.CString(title)
	cStatus := C.CString(status)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cStatus))

	C.mk_tray_run(cTitle, cStatus)
}

// SetStatus updates the menu bar label and status line (safe to call from any goroutine).
func SetStatus(title, status string) {
	cTitle := C.CString(title)
	cStatus := C.CString(status)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cStatus))
	C.mk_tray_set_status(cTitle, cStatus)
}
