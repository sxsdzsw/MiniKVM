//go:build windows

package unlock

import (
	"strings"
	"testing"
	"unsafe"
)

func TestWTSInfoExHeaderLayout64Bit(t *testing.T) {
	// 64-bit Windows WTSINFOEXW has 4-byte padding after DWORD Level before the 8-byte-aligned union.
	if unsafe.Sizeof(uintptr(0)) == 8 {
		var h wtsInfoExHeader
		if got := unsafe.Offsetof(h.SessionId); got != 8 {
			t.Fatalf("expected SessionId offset 8 on 64-bit Windows, got %d", got)
		}
		if got := unsafe.Offsetof(h.SessionFlags); got != 16 {
			t.Fatalf("expected SessionFlags offset 16 on 64-bit Windows, got %d", got)
		}
	}
}

func TestHelperBinaryPathStable(t *testing.T) {
	p := helperBinaryPath()
	if !strings.HasSuffix(strings.ToLower(p), `\minikvm\minikvmhelper.exe`) {
		t.Fatalf("unexpected helper binary path: %q", p)
	}
}
