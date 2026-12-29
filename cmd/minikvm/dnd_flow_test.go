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

type progressUpdate struct {
	title string
	sub   string
	pct   int
	state int
}

type mockDnDBackend struct {
	mu           sync.Mutex
	shownLabels  []string
	movedCount   int
	hideCount    int
	dropPastePts [][2]float64
	progressLog  []progressUpdate
	progressHide int
	beginFn      func(x, y float64, payload dnd.Payload, onEnd func(bool, string)) error
}

func (m *mockDnDBackend) Start(context.Context) error                            { return nil }
func (m *mockDnDBackend) Stop()                                                  {}
func (m *mockDnDBackend) SetPhysicalLeftDownFunc(func() bool)                    {}
func (m *mockDnDBackend) ProbeCapture(float64, float64, time.Duration) (dnd.Payload, bool) {
	return dnd.Payload{}, false
}
func (m *mockDnDBackend) CancelSourceDrag() {}
func (m *mockDnDBackend) BeginTargetDrag(x, y float64, payload dnd.Payload, onEnd func(bool, string)) error {
	if m.beginFn != nil {
		return m.beginFn(x, y, payload, onEnd)
	}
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
func (m *mockDnDBackend) ShowProgress(title, sub string, pct int, state int) {
	m.mu.Lock()
	m.progressLog = append(m.progressLog, progressUpdate{title: title, sub: sub, pct: pct, state: state})
	m.mu.Unlock()
}
func (m *mockDnDBackend) HideProgress() {
	m.mu.Lock()
	m.progressHide++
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

func TestNativeDragFallbackToGhostPasteWhenEarlyFailAndStillHeld(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{
		beginFn: func(_, _ float64, _ dnd.Payload, onEnd func(bool, string)) error {
			// 模拟原生拖拽因 UIPI / 前台锁在 20ms 内秒退。
			time.AfterFunc(20*time.Millisecond, func() {
				onEnd(false, "hr=0x00040101 effect=0 fg=false q=0")
			})
			return nil
		},
	}
	ev := proto.DragEnterEvent{
		DragID: "drag-fallback-1",
		Kind:   proto.ClipKindFiles,
		Files:  []proto.FileMeta{{Name: "11.zip", Size: 640000}},
	}
	payload := dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/11.zip"}}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var curX, curY atomic.Int64
	curX.Store(200)
	curY.Store(200)

	var clipWritten atomic.Bool
	var aborted atomic.Bool
	var finished atomic.Bool
	var endEv proto.DragEndEvent
	done := make(chan struct{})

	runNativeTargetWithAutoFallback(
		ctx, mockBe, ev, payload, 200, 200,
		func() bool { return leftDown.Load() },
		func() (float64, float64) { return float64(curX.Load()), float64(curY.Load()) },
		func(dnd.Payload) error { clipWritten.Store(true); return nil },
		func(e proto.DragEndEvent) { endEv = e },
		nil,
		func() { aborted.Store(true) },
		func() { finished.Store(true); close(done) },
		func(string, ...any) {},
	)

	// 等原生秒退并无缝接力至跟手气泡后，移动鼠标至目标文件夹再松手。
	time.Sleep(80 * time.Millisecond)
	curX.Store(640)
	curY.Store(420)
	time.Sleep(30 * time.Millisecond)
	leftDown.Store(false)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("auto fallback to ghost paste timed out")
	}

	if !aborted.Load() || !finished.Load() || !clipWritten.Load() {
		t.Fatalf("expected abort+clip+finish, got aborted=%v finished=%v clip=%v", aborted.Load(), finished.Load(), clipWritten.Load())
	}
	if !endEv.Completed || endEv.Reason != "ghost_paste" {
		t.Fatalf("expected Completed=true ghost_paste, got %+v", endEv)
	}
	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 1 || mockBe.dropPastePts[0][0] != 640 || mockBe.dropPastePts[0][1] != 420 {
		t.Fatalf("expected PerformDropPasteAt(640, 420), got %v", mockBe.dropPastePts)
	}
}

func TestNativeDragEarlyFailAfterReleaseOnlyClipboardFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{
		beginFn: func(_, _ float64, _ dnd.Payload, onEnd func(bool, string)) error {
			time.AfterFunc(20*time.Millisecond, func() {
				onEnd(false, "released before DoDragDrop")
			})
			return nil
		},
	}
	ev := proto.DragEnterEvent{
		DragID: "drag-fallback-2",
		Kind:   proto.ClipKindFiles,
		Files:  []proto.FileMeta{{Name: "11.zip", Size: 640000}},
	}
	payload := dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/11.zip"}}

	var clipWritten atomic.Bool
	var endEv proto.DragEndEvent
	done := make(chan struct{})

	runNativeTargetWithAutoFallback(
		ctx, mockBe, ev, payload, 100, 100,
		func() bool { return false }, // 已提前松手
		func() (float64, float64) { return 100, 100 },
		func(dnd.Payload) error { clipWritten.Store(true); return nil },
		func(e proto.DragEndEvent) { endEv = e },
		nil, nil,
		func() { close(done) },
		func(string, ...any) {},
	)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("early release fallback timed out")
	}

	if !clipWritten.Load() {
		t.Fatal("expected clipboard fallback to be written")
	}
	if endEv.Completed {
		t.Fatalf("expected Completed=false when native ended after release, got %+v", endEv)
	}
	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 0 {
		t.Fatalf("must NOT blind paste after early release, got %v", mockBe.dropPastePts)
	}
}

func TestMoveOrCopyIntoDirConflictSafe(t *testing.T) {
	srcRoot := t.TempDir()
	destDir := t.TempDir()

	// 预先在目标目录放置同名文件与同名文件夹，验证自动重命名绝不覆盖。
	if err := os.WriteFile(filepath.Join(destDir, "demo.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destDir, "设计稿"), 0o755); err != nil {
		t.Fatal(err)
	}

	srcFile := filepath.Join(srcRoot, "demo.txt")
	if err := os.WriteFile(srcFile, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	srcFolder := filepath.Join(srcRoot, "设计稿")
	if err := os.MkdirAll(srcFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcFolder, "a.psd"), []byte("psd-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	placed, err := moveOrCopyIntoDir([]string{srcFile, srcFolder}, destDir)
	if err != nil {
		t.Fatalf("moveOrCopyIntoDir failed: %v", err)
	}
	if len(placed) != 2 {
		t.Fatalf("expected 2 placed paths, got %v", placed)
	}
	if filepath.Base(placed[0]) != "demo (1).txt" {
		t.Fatalf("expected conflict-safe file name demo (1).txt, got %s", placed[0])
	}
	if filepath.Base(placed[1]) != "设计稿 (1)" {
		t.Fatalf("expected conflict-safe dir name 设计稿 (1), got %s", placed[1])
	}
	if b, err := os.ReadFile(filepath.Join(destDir, "demo.txt")); err != nil || string(b) != "old" {
		t.Fatalf("existing file must not be overwritten, got %q err=%v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(placed[1], "a.psd")); err != nil || string(b) != "psd-data" {
		t.Fatalf("moved folder content mismatch: %q err=%v", string(b), err)
	}
}

func TestMaterializeEarlyReleaseIntoDropDirAutoDelivers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	srcRoot := t.TempDir()
	destDir := t.TempDir()
	srcFolder := filepath.Join(srcRoot, "MAIAACTIVE官方旗舰店")
	if err := os.MkdirAll(srcFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcFolder, "banner.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	mockBe := &mockDnDBackend{}
	ev := proto.DragEnterEvent{
		DragID:    "drag-big-1",
		Kind:      proto.ClipKindFiles,
		Files:     []proto.FileMeta{{Name: "MAIAACTIVE官方旗舰店", Size: 244 * 1024 * 1024, IsDir: true}},
		TotalSize: 244 * 1024 * 1024,
	}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var earlyReleased atomic.Bool
	var endEv proto.DragEndEvent

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _, _, handled, err := materializeWithTracking(
			ctx, mockBe, ev, 100, 100, false,
			func() bool { return leftDown.Load() },
			func() (float64, float64) { return 520, 380 },
			func(context.Context, proto.DragEnterEvent, func(int64)) (dnd.Payload, bool, error) {
				time.Sleep(160 * time.Millisecond)
				return dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{srcFolder}}, false, nil
			},
			func(x, y float64) dnd.DropTarget {
				if x == 520 && y == 380 {
					return dnd.DropTarget{Dir: destDir, AppName: "桌面"}
				}
				return dnd.DropTarget{}
			},
			func() { earlyReleased.Store(true) },
			func(dnd.Payload) error { return nil },
			func(e proto.DragEndEvent) { endEv = e },
			func(string, ...any) {},
		)
		if err != nil || !handled {
			t.Errorf("expected handled=true err=nil, got handled=%v err=%v", handled, err)
		}
	}()

	// 模拟用户把大文件夹拖到 Mac 桌面后 40ms 就松手，不等后台传输结束。
	time.Sleep(40 * time.Millisecond)
	leftDown.Store(false)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("early release auto-dir delivery timed out")
	}

	if !earlyReleased.Load() {
		t.Fatal("expected onEarlyRelease to be called immediately upon release")
	}
	if !endEv.Completed || !strings.HasPrefix(endEv.Reason, "auto_dir:") {
		t.Fatalf("expected Completed=true auto_dir reason, got %+v", endEv)
	}
	gotFile := filepath.Join(destDir, "MAIAACTIVE官方旗舰店", "banner.png")
	if b, err := os.ReadFile(gotFile); err != nil || string(b) != "png" {
		t.Fatalf("expected auto-delivered folder at %s, err=%v", gotFile, err)
	}
	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 0 {
		t.Fatalf("auto-dir delivery must NOT blind-click paste, got %v", mockBe.dropPastePts)
	}
	if len(mockBe.progressLog) == 0 {
		t.Fatal("expected ShowProgress to be called during background transfer")
	}
	last := mockBe.progressLog[len(mockBe.progressLog)-1]
	if last.pct != 100 || last.state != 1 {
		t.Fatalf("expected final progress 100%% state=1(done), got %+v", last)
	}
}

func TestMaterializeEarlyReleaseIntoChatWindowAutoPastes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{}
	ev := proto.DragEnterEvent{
		DragID:    "drag-chat-1",
		Kind:      proto.ClipKindFiles,
		Files:     []proto.FileMeta{{Name: "莱家项目KOC资源.pptx", Size: 158 * 1024 * 1024}},
		TotalSize: 158 * 1024 * 1024,
	}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var clipWritten atomic.Bool
	var endEv proto.DragEndEvent
	done := make(chan struct{})

	go func() {
		defer close(done)
		_, _, _, _, handled, err := materializeWithTracking(
			ctx, mockBe, ev, 100, 100, false,
			func() bool { return leftDown.Load() },
			func() (float64, float64) { return 880, 620 },
			func(_ context.Context, _ proto.DragEnterEvent, onProg func(int64)) (dnd.Payload, bool, error) {
				time.Sleep(80 * time.Millisecond)
				if onProg != nil {
					onProg(80 * 1024 * 1024)
				}
				time.Sleep(80 * time.Millisecond)
				return dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/koc.pptx"}}, false, nil
			},
			func(x, y float64) dnd.DropTarget {
				if x == 880 && y == 620 {
					return dnd.DropTarget{WindowID: 9988, AppName: "微信"}
				}
				return dnd.DropTarget{}
			},
			nil,
			func(dnd.Payload) error { clipWritten.Store(true); return nil },
			func(e proto.DragEndEvent) { endEv = e },
			func(string, ...any) {},
		)
		if err != nil || !handled {
			t.Errorf("expected handled=true err=nil, got handled=%v err=%v", handled, err)
		}
	}()

	time.Sleep(35 * time.Millisecond)
	leftDown.Store(false)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("chat window auto-paste timed out")
	}

	if !clipWritten.Load() {
		t.Fatal("expected clipboard to be populated before auto-paste")
	}
	if !endEv.Completed || endEv.Reason != "auto_paste:微信" {
		t.Fatalf("expected Completed=true auto_paste:微信, got %+v", endEv)
	}
	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 1 || mockBe.dropPastePts[0][0] != 880 || mockBe.dropPastePts[0][1] != 620 {
		t.Fatalf("expected PerformDropPasteAt(880, 620), got %v", mockBe.dropPastePts)
	}
}

func TestMaterializeEarlyReleaseWindowChangedSkipsAutoPaste(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	mockBe := &mockDnDBackend{}
	ev := proto.DragEnterEvent{
		DragID:    "drag-chat-2",
		Kind:      proto.ClipKindFiles,
		Files:     []proto.FileMeta{{Name: "big.pptx", Size: 158 * 1024 * 1024}},
		TotalSize: 158 * 1024 * 1024,
	}

	var leftDown atomic.Bool
	leftDown.Store(true)
	var winID atomic.Uint64
	winID.Store(9988)
	var endEv proto.DragEndEvent
	done := make(chan struct{})

	go func() {
		defer close(done)
		_, _, _, _, _, _ = materializeWithTracking(
			ctx, mockBe, ev, 100, 100, false,
			func() bool { return leftDown.Load() },
			func() (float64, float64) { return 880, 620 },
			func(_ context.Context, _ proto.DragEnterEvent, _ func(int64)) (dnd.Payload, bool, error) {
				time.Sleep(150 * time.Millisecond)
				return dnd.Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/big.pptx"}}, false, nil
			},
			func(_, _ float64) dnd.DropTarget {
				return dnd.DropTarget{WindowID: winID.Load(), AppName: "微信"}
			},
			nil,
			func(dnd.Payload) error { return nil },
			func(e proto.DragEndEvent) { endEv = e },
			func(string, ...any) {},
		)
	}()

	time.Sleep(35 * time.Millisecond)
	leftDown.Store(false)
	// 传输期间原微信窗口被其他窗口遮挡（WindowID 变化）。
	time.Sleep(40 * time.Millisecond)
	winID.Store(7766)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("window changed guard timed out")
	}

	if !endEv.Completed || !strings.Contains(endEv.Reason, "window_changed") {
		t.Fatalf("expected clipboard_fallback:window_changed, got %+v", endEv)
	}
	mockBe.mu.Lock()
	defer mockBe.mu.Unlock()
	if len(mockBe.dropPastePts) != 0 {
		t.Fatalf("must NOT auto-paste when target window changed/occluded, got %v", mockBe.dropPastePts)
	}
}
