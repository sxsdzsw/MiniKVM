//go:build darwin

package dnd

/*
extern int mk_dnd_window_role_at(double cgX, double cgY);
*/
import "C"

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ResolveDropDirAt 判断 macOS 光标 (x, y) 所在位置是否对应桌面或打开的 Finder 文件夹窗口，
// 若命中则返回该目标本地目录路径（用于大文件提前松手时后台静默落盘）。
func ResolveDropDirAt(x, y float64) (string, bool) {
	role := int(C.mk_dnd_window_role_at(C.double(x), C.double(y)))
	switch role {
	case 0:
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		desk := filepath.Join(home, "Desktop")
		if st, err := os.Stat(desk); err == nil && st.IsDir() {
			return desk, true
		}
		return "", false
	case 1:
		return resolveFinderWindowDirAt(x, y)
	default:
		return "", false
	}
}

func resolveFinderWindowDirAt(x, y float64) (string, bool) {
	// 放宽至 10s：正常查询约 80ms，首次触发 macOS「允许控制访达」系统弹窗时留足用户点击时间（已异步执行不卡鼠标）。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 注意：AppleScript 中必须按索引访问 Finder window i，直接 repeat with w in every Finder window
	// 会返回引用导致 target of w 转 alias 失败。
	const script = `tell application "Finder"
set out to ""
set n to count of Finder windows
repeat with i from 1 to n
	try
		set w to Finder window i
		set b to bounds of w
		set p to POSIX path of ((target of w) as alias)
		set out to out & (item 1 of b) & "," & (item 2 of b) & "," & (item 3 of b) & "," & (item 4 of b) & "|" & p & linefeed
	end try
end repeat
return out
end tell`

	out, err := exec.CommandContext(ctx, "osascript", "-e", script).Output()
	if err != nil {
		return "", false
	}
	return matchFinderBoundsLine(string(out), x, y)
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
