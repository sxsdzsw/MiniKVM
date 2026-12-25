//go:build windows

package dnd

import (
	"testing"
	"unsafe"
)

func TestWindowsCOMStructLayouts(t *testing.T) {
	if got := unsafe.Sizeof(comGUID{}); got != 16 {
		t.Fatalf("GUID size=%d want 16", got)
	}
	if got := unsafe.Sizeof(formatEtc{}); got != 32 {
		t.Fatalf("FORMATETC size=%d want 32", got)
	}
	if got := unsafe.Offsetof(formatEtc{}.ptd); got != 8 {
		t.Fatalf("FORMATETC.ptd offset=%d want 8", got)
	}
	if got := unsafe.Offsetof(formatEtc{}.dwAspect); got != 16 {
		t.Fatalf("FORMATETC.dwAspect offset=%d want 16", got)
	}
	if got := unsafe.Offsetof(formatEtc{}.lindex); got != 20 {
		t.Fatalf("FORMATETC.lindex offset=%d want 20", got)
	}
	if got := unsafe.Offsetof(formatEtc{}.tymed); got != 24 {
		t.Fatalf("FORMATETC.tymed offset=%d want 24", got)
	}
	if got := unsafe.Sizeof(stgMedium{}); got != 24 {
		t.Fatalf("STGMEDIUM size=%d want 24", got)
	}
	if got := unsafe.Offsetof(stgMedium{}.data); got != 8 {
		t.Fatalf("STGMEDIUM.data offset=%d want 8", got)
	}
	if got := unsafe.Offsetof(stgMedium{}.pUnkForRelease); got != 16 {
		t.Fatalf("STGMEDIUM.pUnkForRelease offset=%d want 16", got)
	}
}
