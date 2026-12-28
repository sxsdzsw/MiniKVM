//go:build windows

package dnd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	procWindowFromPointDnd  = user32Dnd.NewProc("WindowFromPoint")
	procGetAncestorDnd      = user32Dnd.NewProc("GetAncestor")
	procGetClassNameWDnd    = user32Dnd.NewProc("GetClassNameW")
	procSHGetFolderPathWDnd = shell32Dnd.NewProc("SHGetFolderPathW")
)

const (
	gaRootDnd               = 2
	csidlDesktopDirectoryDnd = 0x0010
	createNoWindowDnd       = 0x08000000
)

func winDesktopDir() (string, bool) {
	if procSHGetFolderPathWDnd.Find() == nil {
		var buf [260]uint16
		hr, _, _ := procSHGetFolderPathWDnd.Call(0, csidlDesktopDirectoryDnd, 0, 0, uintptr(unsafe.Pointer(&buf[0])))
		if hr == sOK {
			p := syscall.UTF16ToString(buf[:])
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return p, true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		p := filepath.Join(home, "Desktop")
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// ResolveDropDirAt 判断 Windows 光标 (x, y) 是否落在桌面或资源管理器文件夹窗口中，
// 若命中则返回目标目录路径（用于大文件提前松手时后台静默落盘）。
func ResolveDropDirAt(x, y float64) (string, bool) {
	ix, iy := int32(x), int32(y)
	// Win64 ABI: 8-byte POINT passed by value in a single register.
	ptPacked := uintptr(uint32(ix)) | (uintptr(uint32(iy)) << 32)
	hwnd, _, _ := procWindowFromPointDnd.Call(ptPacked)
	if hwnd == 0 {
		return "", false
	}
	root, _, _ := procGetAncestorDnd.Call(hwnd, gaRootDnd)
	if root == 0 {
		root = hwnd
	}

	var clsBuf [128]uint16
	n, _, _ := procGetClassNameWDnd.Call(root, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	cls := syscall.UTF16ToString(clsBuf[:n])

	switch cls {
	case "Progman", "WorkerW":
		return winDesktopDir()
	case "CabinetWClass":
		return resolveExplorerDirByHWND(root)
	default:
		return "", false
	}
}

func resolveExplorerDirByHWND(rootHwnd uintptr) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2000*time.Millisecond)
	defer cancel()

	ps := fmt.Sprintf(
		`[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; (New-Object -ComObject Shell.Application).Windows() | Where-Object { $_.HWND -eq %d } | Select-Object -First 1 -ExpandProperty Document | ForEach-Object { $_.Folder.Self.Path }`,
		uint64(rootHwnd),
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindowDnd}
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	dir := filepath.Clean(strings.TrimSpace(string(out)))
	if dir == "" || dir == "." {
		return "", false
	}
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return dir, true
	}
	return "", false
}
