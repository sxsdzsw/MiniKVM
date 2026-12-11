//go:build darwin

package desktop

/*
#cgo LDFLAGS: -framework AppKit -framework WebKit -framework Foundation
#include <stdlib.h>

extern void mk_darwin_open_window(const char *urlStr);
*/
import "C"

import "unsafe"

// OpenAppWindow creates or focuses the native macOS NSWindow + WKWebView desktop window.
func OpenAppWindow(url string) {
	cs := C.CString(url)
	defer C.free(unsafe.Pointer(cs))
	C.mk_darwin_open_window(cs)
}
