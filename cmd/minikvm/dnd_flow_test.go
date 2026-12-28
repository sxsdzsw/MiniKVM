package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"minikvm/internal/dnd"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
)

func TestBuildAndMaterializeDragFlow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srcDir := t.TempDir()
	docDir := filepath.Join(srcDir, "项目资料")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "readme.txt"), []byte("hello drag folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	singleFile := filepath.Join(srcDir, "notes.md")
	if err := os.WriteFile(singleFile, []byte("# notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	fs := netchan.NewFileServer(addr, addr, 100)
	go func() {
		_ = fs.Serve(ctx)
	}()
	time.Sleep(40 * time.Millisecond)

	app := newMiniKVMApp(ctx)
	app.cfg.Clipboard.DownloadDir = t.TempDir()
	app.settings.DragDropMaxMB = 100

	// 1. 多选：同时拖放一个文件 + 一个文件夹。
	ev, err := app.buildDragEnterEvent(fs, "MacBook", "right", 0.5, dnd.Payload{
		Kind:  proto.ClipKindFiles,
		Files: []string{singleFile, docDir},
	}, 10)
	if err != nil {
		t.Fatalf("buildDragEnterEvent failed: %v", err)
	}
	if len(ev.Files) != 2 {
		t.Fatalf("expected 2 file metas, got %d", len(ev.Files))
	}

	out, fallback, err := app.materializeDragPayload(ctx, ev)
	if err != nil {
		t.Fatalf("materializeDragPayload failed: %v", err)
	}
	if fallback {
		t.Fatalf("expected direct drag for small payload")
	}
	if out.Kind != proto.ClipKindFiles || len(out.Files) != 2 {
		t.Fatalf("unexpected materialized payload: %+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(out.Files[1], "readme.txt")); err != nil || string(b) != "hello drag folder" {
		t.Fatalf("folder content mismatch: %q err=%v", string(b), err)
	}

	// 2. 文本拖放压缩与解压回环。
	txtEv, err := app.buildDragEnterEvent(fs, "Win11", "left", 0.3, dnd.Payload{
		Kind: proto.ClipKindText,
		Data: []byte("跨屏拖拽文本测试"),
	}, 10)
	if err != nil {
		t.Fatalf("build text drag failed: %v", err)
	}
	txtOut, _, err := app.materializeDragPayload(ctx, txtEv)
	if err != nil || string(txtOut.Data) != "跨屏拖拽文本测试" {
		t.Fatalf("text roundtrip mismatch: %+v err=%v", txtOut, err)
	}
}

func TestDragDropModeDefaultAndSwitching(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app := newMiniKVMApp(ctx)
	_, _, _, _, mode := app.dragSettings()
	if mode != "native" {
		t.Fatalf("expected default DragDropMode=native, got %q", mode)
	}

	if got := normalizeDragDropMode(""); got != "native" {
		t.Fatalf("empty mode should normalize to native, got %q", got)
	}
	if got := normalizeDragDropMode("ghost_paste"); got != "ghost_paste" {
		t.Fatalf("ghost_paste should stay ghost_paste, got %q", got)
	}
	if got := normalizeDragDropMode("invalid_mode"); got != "native" {
		t.Fatalf("unknown mode should fallback to native, got %q", got)
	}

	app.mu.Lock()
	app.settings.DragDropMode = "ghost_paste"
	app.mu.Unlock()
	_, _, _, _, mode = app.dragSettings()
	if mode != "ghost_paste" {
		t.Fatalf("expected switched DragDropMode=ghost_paste, got %q", mode)
	}
}

type mockDnDBackend struct {
	mu           sync.Mutex
	shownLabels  []string
	movedCount   int
	hideCount    int
	dropPastePts [][2]float64
}

func (m *mockDnDBackend) Start(context.Context) error                            { return nil }
func (m *mockDnDBackend) Stop()                                                  {}
func (m *mockDnDBackend) SetPhysicalLeftDownFunc(func() bool)                    {}
func (m *mockDnDBackend) ProbeCapture(float64, float64, time.Duration) (dnd.Payload, bool) {
	return dnd.Payload{}, false
}
func (m *mockDnDBackend) CancelSourceDrag() {}
func (m *mockDnDBackend) BeginTargetDrag(float64, float64, dnd.Payload, func(bool, string)) error {
	return nil
}
func (m *mockDnDBackend) CancelTargetDrag() {}
func (m *mockDnDBackend) ShowGhost(_, _ float64, label string) {
	m.mu.Lock()
	m.shownLabels = append(m.shownLabels, label)
	m.mu.Unlock()
}
func (m *mockDnDBackend) MoveGhost(_, _ float64) {
	m.mu.Lock()
	m.movedCount++
	m.mu.Unlock()
}
func (m *mockDnDBackend) HideGhost() {
	m.mu.Lock()
	m.hideCount++
	m.mu.Unlock()
}
func (m *mockDnDBackend) PerformDropPasteAt(x, y float64) {
	m.mu.Lock()
	m.dropPastePts = append(m.dropPastePts, [2]float64{x, y})
	m.mu.Unlock()
}

func TestGhostPasteTargetNormalDrop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{}
	ev := proto.DragEnterEvent{
		DragID: "drag-test-1",
		Kind:   proto.ClipKindFiles,
		Files:  []proto.FileMeta{{Name: "report.pdf", Size: 2048}},
	}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var curX, curY atomic.Int64
	curX.Store(100)
	curY.Store(200)

	var clipWritten atomic.Bool
	var endEv proto.DragEndEvent
	var endCalled atomic.Bool

	done := make(chan struct{})
	go func() {
		defer close(done)
		runGhostPasteTarget(
			ctx,
			mockBe,
			ev,
			100, 200,
			func() bool { return leftDown.Load() },
			func() (float64, float64) { return float64(curX.Load()), float64(curY.Load()) },
			func(context.Context, proto.DragEnterEvent) (dnd.Payload, bool, error) {
				time.Sleep(35 * time.Millisecond)
				return dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/report.pdf"}}, false, nil
			},
			func(dnd.Payload) error {
				clipWritten.Store(true)
				return nil
			},
			func(e proto.DragEndEvent) {
				endEv = e
				endCalled.Store(true)
			},
			func(string, ...any) {},
		)
	}()

	// Move cursor while holding, wait until download finishes & bubble updates, then release.
	time.Sleep(65 * time.Millisecond)
	curX.Store(480)
	curY.Store(360)
	time.Sleep(25 * time.Millisecond)
	leftDown.Store(false)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runGhostPasteTarget timed out")
	}

	if !clipWritten.Load() {
		t.Fatal("expected clipboard to be written")
	}
	if !endCalled.Load() || !endEv.Completed {
		t.Fatalf("expected DragEnd Completed=true, got called=%v ev=%+v", endCalled.Load(), endEv)
	}

	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.shownLabels) < 2 {
		t.Fatalf("expected at least 2 ghost labels (loading + ready), got %v", mockBe.shownLabels)
	}
	if !strings.Contains(mockBe.shownLabels[0], "正在接收") {
		t.Fatalf("expected initial loading label, got %q", mockBe.shownLabels[0])
	}
	if !strings.Contains(mockBe.shownLabels[1], "松手自动粘贴") {
		t.Fatalf("expected ready label, got %q", mockBe.shownLabels[1])
	}
	if len(mockBe.dropPastePts) != 1 || mockBe.dropPastePts[0][0] != 480 || mockBe.dropPastePts[0][1] != 360 {
		t.Fatalf("expected PerformDropPasteAt(480, 360), got %v", mockBe.dropPastePts)
	}
	if mockBe.hideCount == 0 {
		t.Fatal("expected HideGhost to be called")
	}
}

func TestGhostPasteTargetEarlyReleaseNoBlindPaste(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{}
	ev := proto.DragEnterEvent{
		DragID: "drag-test-2",
		Kind:   proto.ClipKindFiles,
		Files:  []proto.FileMeta{{Name: "video.mp4", Size: 1024 * 1024}},
	}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var clipWritten atomic.Bool
	var endEv proto.DragEndEvent

	done := make(chan struct{})
	go func() {
		defer close(done)
		runGhostPasteTarget(
			ctx,
			mockBe,
			ev,
			120, 220,
			func() bool { return leftDown.Load() },
			func() (float64, float64) { return 300, 400 },
			func(context.Context, proto.DragEnterEvent) (dnd.Payload, bool, error) {
				time.Sleep(120 * time.Millisecond)
				return dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/video.mp4"}}, false, nil
			},
			func(dnd.Payload) error {
				clipWritten.Store(true)
				return nil
			},
			func(e proto.DragEndEvent) {
				endEv = e
			},
			func(string, ...any) {},
		)
	}()

	// Release left button BEFORE download completes.
	time.Sleep(30 * time.Millisecond)
	leftDown.Store(false)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runGhostPasteTarget early release timed out")
	}

	if !clipWritten.Load() {
		t.Fatal("expected clipboard fallback to still be written after early release")
	}
	if !endEv.Completed || endEv.Reason != "clipboard_fallback" {
		t.Fatalf("expected clipboard_fallback DragEnd, got %+v", endEv)
	}

	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 0 {
		t.Fatalf("must NOT call PerformDropPasteAt on early release, got %v", mockBe.dropPastePts)
	}
	if mockBe.hideCount == 0 {
		t.Fatal("expected HideGhost to be called on early release")
	}
}
