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
	if got := unsafe.Sizeof(dndPoint{}); got != 8 {
		t.Fatalf("POINT size=%d want 8", got)
	}
	if got := unsafe.Sizeof(dndRect{}); got != 16 {
		t.Fatalf("RECT size=%d want 16", got)
	}
	if got := unsafe.Sizeof(dndPaintStruct{}); got != 72 {
		t.Fatalf("PAINTSTRUCT size=%d want 72", got)
	}
	if got := unsafe.Sizeof(dndGUIThreadInfo{}); got != 72 {
		t.Fatalf("GUITHREADINFO size=%d want 72", got)
	}
	if got := unsafe.Offsetof(dndGUIThreadInfo{}.HwndCapture); got != 24 {
		t.Fatalf("GUITHREADINFO.HwndCapture offset=%d want 24", got)
	}
	if got := unsafe.Sizeof(dndMouseInput{}); got != 40 {
		t.Fatalf("INPUT(mouse) size=%d want 40", got)
	}
	if got := unsafe.Offsetof(dndMouseInput{}.Mi); got != 8 {
		t.Fatalf("INPUT.Mi offset=%d want 8", got)
	}
	if got := unsafe.Sizeof(dndKeybdInput{}); got != 40 {
		t.Fatalf("INPUT(keybd) size=%d want 40", got)
	}
	if got := unsafe.Offsetof(dndKeybdInput{}.Ki); got != 8 {
		t.Fatalf("INPUT.Ki offset=%d want 8", got)
	}
}

func TestDSQueryContinueDragPhysicalLeftDown(t *testing.T) {
	b := &windowsBackend{}
	winBeMu.Lock()
	prev := winBe
	winBe = b
	winBeMu.Unlock()
	defer func() {
		winBeMu.Lock()
		winBe = prev
		winBeMu.Unlock()
	}()

	// 1. physicalLeftDownFn returns true -> sOK even when grfKeyState has MK_LBUTTON=0.
	b.SetPhysicalLeftDownFunc(func() bool { return true })
	if got := dsQueryContinueDrag(0, 0, 0); got != sOK {
		t.Fatalf("expected sOK when physical left down is true, got 0x%x", got)
	}

	// 2. physicalLeftDownFn returns false -> dragDropSDrop even when grfKeyState has MK_LBUTTON=1.
	b.SetPhysicalLeftDownFunc(func() bool { return false })
	if got := dsQueryContinueDrag(0, 0, uintptr(mkLButton)); got != dragDropSDrop {
		t.Fatalf("expected dragDropSDrop when physical left down is false, got 0x%x", got)
	}

	// 3. Escape pressed -> dragDropSCancel regardless of physical left button state.
	b.SetPhysicalLeftDownFunc(func() bool { return true })
	if got := dsQueryContinueDrag(0, 1, uintptr(mkLButton)); got != dragDropSCancel {
		t.Fatalf("expected dragDropSCancel on escape, got 0x%x", got)
	}

	// 4. targetCancel flag -> dragDropSCancel.
	b.targetCancel.Store(true)
	if got := dsQueryContinueDrag(0, 0, uintptr(mkLButton)); got != dragDropSCancel {
		t.Fatalf("expected dragDropSCancel on targetCancel, got 0x%x", got)
	}
	b.targetCancel.Store(false)

	// 5. Fallback to grfKeyState when physicalLeftDownFn is nil.
	b.SetPhysicalLeftDownFunc(nil)
	if got := dsQueryContinueDrag(0, 0, uintptr(mkLButton)); got != sOK {
		t.Fatalf("expected sOK fallback with MK_LBUTTON set, got 0x%x", got)
	}
	if got := dsQueryContinueDrag(0, 0, 0); got != dragDropSDrop {
		t.Fatalf("expected dragDropSDrop fallback with MK_LBUTTON cleared, got 0x%x", got)
	}
	if calls := b.targetQueryCalls.Load(); calls != 6 {
		t.Fatalf("expected 6 targetQueryCalls, got %d", calls)
	}
}

func TestBeginTargetDragValidationAndReentry(t *testing.T) {
	b := &windowsBackend{}
	if err := b.BeginTargetDrag(0, 0, Payload{}, nil); err == nil {
		t.Fatal("expected error for empty payload")
	}
	// 未启动 STA 时应清理 targetActive，避免永久锁死后续拖拽。
	p := Payload{Kind: "text", Data: []byte("hi")}
	if err := b.BeginTargetDrag(0, 0, p, nil); err == nil {
		t.Fatal("expected error when STA loop is not running")
	}
	if b.targetActive.Load() {
		t.Fatal("targetActive should be reset when postSTA fails")
	}
	// 活跃中重入应立即返回错误并标记取消。
	b.targetActive.Store(true)
	if err := b.BeginTargetDrag(0, 0, p, nil); err == nil {
		t.Fatal("expected error when target drag is already active")
	}
	if !b.targetCancel.Load() {
		t.Fatal("expected reentry rejection to trigger targetCancel")
	}
}
