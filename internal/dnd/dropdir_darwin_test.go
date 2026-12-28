//go:build darwin

package dnd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMatchFinderBoundsLine(t *testing.T) {
	d1 := filepath.Join(t.TempDir(), "skii拜访", "未命名文件夹")
	d2 := filepath.Join(t.TempDir(), "另一个目录")
	if err := os.MkdirAll(d1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d2, 0o755); err != nil {
		t.Fatal(err)
	}

	raw := "472,297,1680,1057|" + d1 + "/\n100,100,1200,900|" + d2 + "/\n"

	// 落在重叠区时，应优先命中排在前面的顶层 Finder 窗口 (d1)。
	got, ok := matchFinderBoundsLine(raw, 800, 600)
	if !ok || got != d1 {
		t.Fatalf("expected top window %q, got %q (ok=%v)", d1, got, ok)
	}
	// 落在仅 d2 覆盖的区域，应命中 d2。
	got, ok = matchFinderBoundsLine(raw, 200, 200)
	if !ok || got != d2 {
		t.Fatalf("expected second window %q, got %q (ok=%v)", d2, got, ok)
	}
	// 落在所有窗口之外，返回 false。
	if got, ok := matchFinderBoundsLine(raw, 2000, 1200); ok {
		t.Fatalf("expected no match outside bounds, got %q", got)
	}
}
