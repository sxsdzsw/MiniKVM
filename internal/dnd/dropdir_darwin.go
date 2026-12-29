//go:build darwin

package dnd

/*
#include <stdint.h>
#include <stdlib.h>
extern int mk_dnd_inspect_window_at(double cgX, double cgY, uint64_t *outWinID, char *outAppName, int outAppCap);
extern char* mk_dnd_query_finder_windows(void);
*/
import "C"

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"
)

// InspectDropTargetAt 识别 macOS 光标 (x, y) 下方的落点：
// - 桌面/访达文件夹窗口：返回 Dir（可直接后台落盘）
// - 微信/钉钉等聊天或普通 App 窗口：返回 WindowID + AppName（传完后核验仍是同一窗口再自动粘贴）
func InspectDropTargetAt(x, y float64) DropTarget {
	var winID C.uint64_t
	var appBuf [128]C.char
	role := int(C.mk_dnd_inspect_window_at(C.double(x), C.double(y), &winID, &appBuf[0], C.int(len(appBuf))))
	appName := strings.TrimSpace(C.GoString(&appBuf[0]))

	switch role {
	case 0:
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			desk := filepath.Join(home, "Desktop")
			if st, serr := os.Stat(desk); serr == nil && st.IsDir() {
				return DropTarget{Dir: desk, AppName: "桌面"}
			}
		}
		return DropTarget{}
	case 1:
		if dir, ok := resolveFinderWindowDirAt(x, y); ok {
			return DropTarget{Dir: dir, WindowID: uint64(winID), AppName: "访达"}
		}
		// 若用户未授权控制访达或落在虚拟视图，保留 WindowID 退化为自动粘贴到该访达窗口。
		if appName == "" {
			appName = "访达"
		}
		return DropTarget{WindowID: uint64(winID), AppName: appName}
	default:
		return DropTarget{WindowID: uint64(winID), AppName: appName}
	}
}

func resolveFinderWindowDirAt(x, y float64) (string, bool) {
	cRes := C.mk_dnd_query_finder_windows()
	if cRes == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(cRes))
	return matchFinderBoundsLine(C.GoString(cRes), x, y)
}

func matchFinderBoundsLine(raw string, x, y float64) (string, bool) {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		coords := strings.Split(parts[0], ",")
		if len(coords) != 4 {
			continue
		}
		l, e1 := strconv.ParseFloat(strings.TrimSpace(coords[0]), 64)
		t, e2 := strconv.ParseFloat(strings.TrimSpace(coords[1]), 64)
		r, e3 := strconv.ParseFloat(strings.TrimSpace(coords[2]), 64)
		b, e4 := strconv.ParseFloat(strings.TrimSpace(coords[3]), 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			continue
		}
		if x >= l && x <= r && y >= t && y <= b {
			dir := filepath.Clean(strings.TrimSpace(parts[1]))
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				return dir, true
			}
		}
	}
	return "", false
}
