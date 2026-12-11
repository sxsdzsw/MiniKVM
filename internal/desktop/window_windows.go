//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	shell32Desktop    = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32Desktop.NewProc("ShellExecuteW")
)

const swShowNormal = 1

// OpenAppWindow opens the MiniKVM management UI in a standalone Windows desktop app window
// using Windows 11's built-in Edge App Mode (no address bar, no browser tabs).
func OpenAppWindow(url string) {
	edgePaths := []string{
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}

	verb, _ := syscall.UTF16PtrFromString("open")
	profileDir := filepath.Join(os.TempDir(), "MiniKVM-UI-Profile")

	for _, ep := range edgePaths {
		if _, err := os.Stat(ep); err == nil {
			exePtr, _ := syscall.UTF16PtrFromString(ep)
			args := `--app=` + url + ` --window-size=860,680 --user-data-dir="` + profileDir + `"`
			argsPtr, _ := syscall.UTF16PtrFromString(args)
			procShellExecuteW.Call(
				0,
				uintptr(unsafe.Pointer(verb)),
				uintptr(unsafe.Pointer(exePtr)),
				uintptr(unsafe.Pointer(argsPtr)),
				0,
				swShowNormal,
			)
			return
		}
	}

	// Fallback: open with default handler if Edge is unavailable.
	urlPtr, _ := syscall.UTF16PtrFromString(url)
	procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		0,
		swShowNormal,
	)
}
