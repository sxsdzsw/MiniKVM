package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/dnd"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
)

const (
	dragProbeTimeout          = 140 * time.Millisecond
	dragDownloadTimeout       = 5 * time.Minute
	ghostTrackInterval        = 16 * time.Millisecond
	ghostTrackTimeout         = 30 * time.Second
	nativeEarlyFallbackWindow = 400 * time.Millisecond
	loadingGhostDelay         = 180 * time.Millisecond
)

func (a *miniKVMApp) dragSettings() (enabled bool, maxDirectMB int, downloadDir string, clipMaxMB int, mode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	enabled = a.settings.DragDropEnabled
	maxDirectMB = a.settings.DragDropMaxMB
	if maxDirectMB <= 0 {
		maxDirectMB = 100
	}
	clipMaxMB = a.settings.ClipboardMaxMB
	if clipMaxMB <= 0 {
		clipMaxMB = 10
	}
	downloadDir = a.cfg.Clipboard.DownloadDir
	mode = normalizeDragDropMode(a.settings.DragDropMode)
	return
}

func (a *miniKVMApp) buildDragEnterEvent(
	fileSrv *netchan.FileServer,
	originID string,
	masterEdge string,
	normY float64,
	payload dnd.Payload,
	maxInlineMB int,
) (proto.DragEnterEvent, error) {
	ev := proto.DragEnterEvent{
		DragID:         dnd.NewDragID(),
		OriginDeviceID: originID,
		MasterEdge:     masterEdge,
		EntryNormY:     normY,
		Kind:           payload.Kind,
	}

	switch payload.Kind {
	case proto.ClipKindFiles:
		if fileSrv == nil || len(payload.Files) == 0 {
			return ev, fmt.Errorf("无可用文件服务或文件列表为空")
		}
		metas, err := fileSrv.RegisterFiles(payload.Files)
		if err != nil || len(metas) == 0 {
			return ev, fmt.Errorf("注册拖放文件失败: %v", err)
		}
		var total int64
		for _, m := range metas {
			total += m.Size
		}
		ev.Files = metas
		ev.TotalSize = total
	case proto.ClipKindText, proto.ClipKindImage:
		if len(payload.Data) == 0 {
			return ev, fmt.Errorf("拖放内容为空")
		}
		if int64(len(payload.Data)) > int64(maxInlineMB)*1024*1024 {
			return ev, fmt.Errorf("拖放数据超过内联上限 (%d MB)", maxInlineMB)
		}
		comp, err := clip.Compress(payload.Data)
		if err != nil {
			return ev, err
		}
		ev.Compressed = true
		ev.Data = comp
		ev.TotalSize = int64(len(payload.Data))
	default:
		return ev, fmt.Errorf("不支持的拖放数据类型: %s", payload.Kind)
	}
	return ev, nil
}

func describeDragEvent(ev proto.DragEnterEvent) string {
	switch ev.Kind {
	case proto.ClipKindFiles:
		if len(ev.Files) == 1 {
			if ev.Files[0].IsDir {
				return fmt.Sprintf("文件夹 %q (%.2f MB)", ev.Files[0].Name, float64(ev.TotalSize)/(1024*1024))
			}
			return fmt.Sprintf("文件 %q (%.2f MB)", ev.Files[0].Name, float64(ev.TotalSize)/(1024*1024))
		}
		return fmt.Sprintf("%d 个项目 (共 %.2f MB)", len(ev.Files), float64(ev.TotalSize)/(1024*1024))
	case proto.ClipKindImage:
		return fmt.Sprintf("图片 (%.1f KB)", float64(ev.TotalSize)/1024)
	case proto.ClipKindText:
		return fmt.Sprintf("文本 (%d 字节)", ev.TotalSize)
	default:
		return string(ev.Kind)
	}
}

func shortDragLabel(ev proto.DragEnterEvent) string {
	switch ev.Kind {
	case proto.ClipKindFiles:
		if len(ev.Files) == 1 {
			name := ev.Files[0].Name
			runes := []rune(name)
			if len(runes) > 22 {
				return string(runes[:21]) + "…"
			}
			return name
		}
		return fmt.Sprintf("%d 个项目", len(ev.Files))
	case proto.ClipKindImage:
		return "图片"
	case proto.ClipKindText:
		return "文本"
	default:
		return "内容"
	}
}

func (a *miniKVMApp) materializeDragPayload(ctx context.Context, ev proto.DragEnterEvent) (payload dnd.Payload, fallbackOnly bool, err error) {
	_, maxDirectMB, downloadDir, _, _ := a.dragSettings()

	switch ev.Kind {
	case proto.ClipKindText, proto.ClipKindImage:
		data := ev.Data
		if ev.Compressed {
			data, err = clip.Decompress(ev.Data)
			if err != nil {
				return dnd.Payload{}, false, fmt.Errorf("解压拖放数据失败: %w", err)
			}
		}
		return dnd.Payload{Kind: ev.Kind, Data: data}, false, nil

	case proto.ClipKindFiles:
		if len(ev.Files) == 0 {
			return dnd.Payload{}, false, fmt.Errorf("拖放文件清单为空")
		}
		exceedsDirect := ev.TotalSize > int64(maxDirectMB)*1024*1024
		baseDir := downloadDir
		if baseDir == "" {
			baseDir = defaultTempFilesDir()
		}
		stageDir := filepath.Join(baseDir, "drag-"+ev.DragID)

		dlCtx, cancel := context.WithTimeout(ctx, dragDownloadTimeout)
		defer cancel()

		paths := make([]string, 0, len(ev.Files))
		for _, meta := range ev.Files {
			p, derr := netchan.DownloadFile(dlCtx, meta, stageDir)
			if derr != nil {
				return dnd.Payload{}, false, fmt.Errorf("拉取 %s 失败: %w", meta.Name, derr)
			}
			paths = append(paths, p)
		}
		return dnd.Payload{Kind: proto.ClipKindFiles, Files: paths}, exceedsDirect, nil
	default:
		return dnd.Payload{}, false, fmt.Errorf("不支持的拖放类型: %s", ev.Kind)
	}
}

func defaultTempFilesDir() string {
	return filepath.Join(filepath.Clean(filepath.Dir(stateFilePath())), ".minikvm-drag-cache")
}

func writeDragFallbackClipboard(cm *clip.Manager, payload dnd.Payload) error {
	if payload.Empty() {
		return nil
	}
	if cm != nil {
		if payload.Kind == proto.ClipKindFiles {
			return cm.WriteLocalSuppressed(proto.ClipKindFiles, nil, payload.Files)
		}
		return cm.WriteLocalSuppressed(payload.Kind, payload.Data, nil)
	}
	if payload.Kind == proto.ClipKindFiles {
		return clip.WriteLocalClipboard(proto.ClipKindFiles, nil, payload.Files)
	}
	return clip.WriteLocalClipboard(payload.Kind, payload.Data, nil)
}

type ghostMaterializeResult struct {
	payload      dnd.Payload
	fallbackOnly bool
	err          error
}

func uniqueDestPath(destDir, baseName string, isDir bool) string {
	candidate := filepath.Join(destDir, baseName)
	if _, err := os.Lstat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := ""
	stem := baseName
	if !isDir {
		ext = filepath.Ext(baseName)
		if ext != "" && ext != baseName {
			stem = strings.TrimSuffix(baseName, ext)
		} else {
			ext = ""
		}
	}
	for i := 1; i < 10000; i++ {
		p := filepath.Join(destDir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
	}
	return filepath.Join(destDir, fmt.Sprintf("%s_%d%s", stem, time.Now().UnixNano(), ext))
}

func copySingleFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func copyPathRecursive(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copySingleFile(src, dst, info.Mode())
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := copyPathRecursive(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// moveOrCopyIntoDir 将已下载的源路径安全移入目标目录（同卷瞬移、跨卷拷贝、同名自动加 (1) 不覆盖）。
func moveOrCopyIntoDir(srcPaths []string, destDir string) ([]string, error) {
	if len(srcPaths) == 0 || destDir == "" {
		return nil, fmt.Errorf("源路径或目标目录为空")
	}
	placed := make([]string, 0, len(srcPaths))
	for _, src := range srcPaths {
		info, err := os.Lstat(src)
		if err != nil {
			return placed, err
		}
		dst := uniqueDestPath(destDir, filepath.Base(src), info.IsDir())
		if rerr := os.Rename(src, dst); rerr == nil {
			placed = append(placed, dst)
			continue
		}
		if cerr := copyPathRecursive(src, dst); cerr != nil {
			return placed, cerr
		}
		_ = os.RemoveAll(src)
		placed = append(placed, dst)
	}
	return placed, nil
}

func formatLoadingLabel(ev proto.DragEnterEvent) string {
	label := shortDragLabel(ev)
	if ev.Kind == proto.ClipKindFiles && ev.TotalSize >= 5*1024*1024 {
		return fmt.Sprintf("⏳ 接收 %s (%.0fMB)…", label, float64(ev.TotalSize)/(1024*1024))
	}
	return "⏳ 正在接收 " + label + "..."
}

func deliverDeferredDrop(
	ev proto.DragEnterEvent,
	payload dnd.Payload,
	destDir string,
	reason string,
	writeClip func(dnd.Payload) error,
	sendEnd func(proto.DragEndEvent),
	logf func(string, ...any),
) {
	if payload.Kind == proto.ClipKindFiles && destDir != "" {
		placed, err := moveOrCopyIntoDir(payload.Files, destDir)
		if err == nil && len(placed) > 0 {
			_ = writeClip(dnd.Payload{Kind: proto.ClipKindFiles, Files: placed})
			logf("跨屏传输完成，已自动放入「%s」 ✓ (%s)", filepath.Base(destDir), describeDragEvent(ev))
			sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "auto_dir:" + filepath.Base(destDir)})
			return
		}
		logf("自动放入目录「%s」失败 (%v)，已改为剪贴板兜底", destDir, err)
	}
	if werr := writeClip(payload); werr != nil {
		logf("写入剪贴板兜底失败: %v", werr)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: werr.Error()})
		return
	}
	logf("拖放内容已就绪（%s），已写入本机剪贴板，按粘贴即可使用 (%s)", reason, describeDragEvent(ev))
	sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
}

// materializeWithTracking 负责在下载载荷期间展示跟手进度浮标并追踪用户是否提前松手：
// 1) 若下载完成时用户仍按着左键，返回 handled=false 让上层继续原生拖拽或松手自动粘贴；
// 2) 若下载期间用户已提前松手（如拖几百 MB 文件夹到桌面/Finder 文件夹后立刻松手），
//    立刻识别松手坐标下的桌面/文件夹目录并释放回边锁，待后台传完直接静默放入目标文件夹。
func materializeWithTracking(
	ctx context.Context,
	dndBe dnd.Backend,
	ev proto.DragEnterEvent,
	startX, startY float64,
	showImmediately bool,
	isLeftDown func() bool,
	getCursorPos func() (float64, float64),
	materialize func(context.Context, proto.DragEnterEvent) (dnd.Payload, bool, error),
	resolveDropDir func(x, y float64) (string, bool),
	onEarlyRelease func(),
	writeClip func(dnd.Payload) error,
	sendEnd func(proto.DragEndEvent),
	logf func(string, ...any),
) (payload dnd.Payload, fallbackOnly bool, lastX, lastY float64, handled bool, err error) {
	lastX, lastY = startX, startY
	loadingLabel := formatLoadingLabel(ev)
	ghostShown := false
	if showImmediately && dndBe != nil {
		dndBe.ShowGhost(lastX, lastY, loadingLabel)
		ghostShown = true
	}

	doneCh := make(chan ghostMaterializeResult, 1)
	go func() {
		p, fb, merr := materialize(ctx, ev)
		doneCh <- ghostMaterializeResult{payload: p, fallbackOnly: fb, err: merr}
	}()

	ticker := time.NewTicker(ghostTrackInterval)
	defer ticker.Stop()

	startedAt := time.Now()
	for {
		select {
		case <-ctx.Done():
			if ghostShown && dndBe != nil {
				dndBe.HideGhost()
			}
			return dnd.Payload{}, false, lastX, lastY, true, ctx.Err()

		case res := <-doneCh:
			if ghostShown && dndBe != nil && !showImmediately {
				dndBe.HideGhost()
			}
			if res.err != nil {
				if ghostShown && dndBe != nil {
					dndBe.HideGhost()
				}
				return dnd.Payload{}, false, lastX, lastY, false, res.err
			}
			if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
				lastX, lastY = cx, cy
			}
			return res.payload, res.fallbackOnly, lastX, lastY, false, nil

		case <-ticker.C:
			if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
				lastX, lastY = cx, cy
			}
			if !isLeftDown() {
				if ghostShown && dndBe != nil {
					dndBe.HideGhost()
				}
				// 松手瞬间立刻锁定桌面/文件夹目录并释放回边，用户无需原地等待大文件传完即可滑回原电脑继续工作。
				var destDir string
				if ev.Kind == proto.ClipKindFiles && resolveDropDir != nil {
					if d, ok := resolveDropDir(lastX, lastY); ok {
						destDir = d
						logf("已锁定落点文件夹「%s」，后台传完后将自动放入（可先切回继续其他操作）", filepath.Base(destDir))
					}
				}
				if onEarlyRelease != nil {
					onEarlyRelease()
				}
				select {
				case <-ctx.Done():
					return dnd.Payload{}, false, lastX, lastY, true, ctx.Err()
				case res := <-doneCh:
					if res.err != nil {
						logf("拉取跨屏拖放内容失败: %v", res.err)
						sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: res.err.Error()})
						return dnd.Payload{}, false, lastX, lastY, true, res.err
					}
					deliverDeferredDrop(ev, res.payload, destDir, "已提前松开鼠标", writeClip, sendEnd, logf)
					return dnd.Payload{}, false, lastX, lastY, true, nil
				}
			}
			if !ghostShown && dndBe != nil && time.Since(startedAt) >= loadingGhostDelay {
				dndBe.ShowGhost(lastX, lastY, loadingLabel)
				ghostShown = true
			} else if ghostShown && dndBe != nil {
				dndBe.MoveGhost(lastX, lastY)
			}
		}
	}
}

// runGhostPasteWithPayload 在载荷已经下载就绪的前提下运行方案 A 跟手气泡并松手自动粘贴。
// 同时用于方案 B 原生拖拽秒退（如遇到 UIPI/前景锁）且用户仍按住左键时的无缝接力兜底。
func runGhostPasteWithPayload(
	ctx context.Context,
	dndBe dnd.Backend,
	ev proto.DragEnterEvent,
	payload dnd.Payload,
	startX, startY float64,
	isLeftDown func() bool,
	getCursorPos func() (float64, float64),
	writeClip func(dnd.Payload) error,
	sendEnd func(proto.DragEndEvent),
	logf func(string, ...any),
) {
	if werr := writeClip(payload); werr != nil {
		logf("写入剪贴板失败: %v", werr)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: werr.Error()})
		return
	}
	if !isLeftDown() {
		logf("拖放内容已就绪（已提前松手），已写入本机剪贴板，按粘贴即可使用 (%s)", describeDragEvent(ev))
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
		return
	}

	label := shortDragLabel(ev)
	lastX, lastY := startX, startY
	if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
		lastX, lastY = cx, cy
	}

	if dndBe != nil {
		dndBe.ShowGhost(lastX, lastY, "📄 "+label+" · 松手自动粘贴")
		defer dndBe.HideGhost()
	}

	ticker := time.NewTicker(ghostTrackInterval)
	defer ticker.Stop()

	timeout := time.NewTimer(ghostTrackTimeout)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timeout.C:
			if dndBe != nil {
				dndBe.HideGhost()
			}
			logf("跟手拖放超时，内容已在剪贴板可直接粘贴 (%s)", describeDragEvent(ev))
			sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "ghost_timeout"})
			return
		case <-ticker.C:
			if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
				lastX, lastY = cx, cy
			}
			if !isLeftDown() {
				if dndBe != nil {
					dndBe.HideGhost()
					dndBe.PerformDropPasteAt(lastX, lastY)
				}
				logf("跟手拖放已在落点自动粘贴 ✓ (%s)", describeDragEvent(ev))
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "ghost_paste"})
				return
			}
			if dndBe != nil {
				dndBe.MoveGhost(lastX, lastY)
			}
		}
	}
}

// runNativeTargetWithAutoFallback 尝试拉起系统原生拖拽（方案 B）；
// 若原生会话因系统前景锁/UIPI 等原因在 400ms 内秒退且用户手指仍按住左键，则无缝接力至跟手气泡自动粘贴（方案 A）。
func runNativeTargetWithAutoFallback(
	ctx context.Context,
	dndBe dnd.Backend,
	ev proto.DragEnterEvent,
	payload dnd.Payload,
	startX, startY float64,
	isLeftDown func() bool,
	getCursorPos func() (float64, float64),
	writeClip func(dnd.Payload) error,
	sendEnd func(proto.DragEndEvent),
	onNativeStart func(stillActive func() bool),
	onNativeAbort func(),
	onDone func(),
	logf func(string, ...any),
) {
	var finishOnce sync.Once
	finish := func() {
		finishOnce.Do(func() {
			if onDone != nil {
				onDone()
			}
		})
	}

	var nativeRunning atomic.Bool
	nativeRunning.Store(true)
	startedAt := time.Now()

	handoffOrClip := func(reason string) {
		nativeRunning.Store(false)
		if onNativeAbort != nil {
			onNativeAbort()
		}
		if isLeftDown() {
			logf("原生拖拽未接管 [%s]，已自动切换跟手气泡接力，继续移至目标位置松手即可自动粘贴 (%s)", reason, describeDragEvent(ev))
			runGhostPasteWithPayload(
				ctx, dndBe, ev, payload, startX, startY,
				isLeftDown, getCursorPos, writeClip, sendEnd, logf,
			)
			finish()
			return
		}
		_ = writeClip(payload)
		logf("跨屏拖放已结束 [%s]（内容已放入剪贴板可直接粘贴）", reason)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback:" + reason})
		finish()
	}

	logf("已在本机发起原生拖拽，请继续移动鼠标到目标文件夹/应用并松手投放 (%s)", describeDragEvent(ev))
	err := dndBe.BeginTargetDrag(startX, startY, payload, func(completed bool, detail string) {
		nativeRunning.Store(false)
		if completed {
			logf("跨屏拖放投放完成 ✓ (%s | %s)", describeDragEvent(ev), detail)
			sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: detail})
			finish()
			return
		}
		if time.Since(startedAt) < nativeEarlyFallbackWindow && isLeftDown() {
			handoffOrClip(detail)
			return
		}
		// 若未投放到有效窗口（如已提前松手或按 Esc 取消），同步放进本机剪贴板兜底防止白传。
		_ = writeClip(payload)
		logf("跨屏拖放已结束 [%s]（如未落入目标窗口，内容已放入剪贴板可直接粘贴）", detail)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: detail})
		finish()
	})
	if err != nil {
		handoffOrClip(err.Error())
		return
	}
	if onNativeStart != nil {
		onNativeStart(nativeRunning.Load)
	}
}

// runGhostPasteTarget implements Scheme A ("ghost_paste"):
// shows a click-through floating bubble following the cursor, downloads the payload
// into local clipboard, and auto clicks + pastes at the drop point when the user releases.
func runGhostPasteTarget(
	ctx context.Context,
	dndBe dnd.Backend,
	ev proto.DragEnterEvent,
	startX, startY float64,
	isLeftDown func() bool,
	getCursorPos func() (float64, float64),
	materialize func(context.Context, proto.DragEnterEvent) (dnd.Payload, bool, error),
	writeClip func(dnd.Payload) error,
	sendEnd func(proto.DragEndEvent),
	logf func(string, ...any),
) {
	label := shortDragLabel(ev)
	lastX, lastY := startX, startY

	if dndBe != nil {
		dndBe.ShowGhost(lastX, lastY, "⏳ 正在接收 "+label+"...")
		defer dndBe.HideGhost()
	}

	doneCh := make(chan ghostMaterializeResult, 1)
	go func() {
		p, _, err := materialize(ctx, ev)
		doneCh <- ghostMaterializeResult{payload: p, err: err}
	}()

	ticker := time.NewTicker(ghostTrackInterval)
	defer ticker.Stop()

	timeout := time.NewTimer(ghostTrackTimeout)
	defer timeout.Stop()

	ready := false
	for {
		select {
		case <-ctx.Done():
			return

		case <-timeout.C:
			if dndBe != nil {
				dndBe.HideGhost()
			}
			if ready {
				logf("跟手拖放超时，内容已在剪贴板可直接粘贴 (%s)", describeDragEvent(ev))
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "ghost_timeout"})
			} else {
				logf("跟手拖放超时未完成 (%s)", describeDragEvent(ev))
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: "ghost_timeout"})
			}
			return

		case res := <-doneCh:
			if res.err != nil {
				if dndBe != nil {
					dndBe.HideGhost()
				}
				logf("拉取跨屏拖放内容失败: %v", res.err)
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: res.err.Error()})
				return
			}
			if werr := writeClip(res.payload); werr != nil {
				if dndBe != nil {
					dndBe.HideGhost()
				}
				logf("写入剪贴板失败: %v", werr)
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: werr.Error()})
				return
			}
			ready = true
			if !isLeftDown() {
				// 下载完成前用户已松手：仅保留剪贴板兜底，绝不盲点/盲粘贴。
				if dndBe != nil {
					dndBe.HideGhost()
				}
				logf("拖放内容已就绪（已提前松手），已写入本机剪贴板，按粘贴即可使用 (%s)", describeDragEvent(ev))
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
				return
			}
			if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
				lastX, lastY = cx, cy
			}
			if dndBe != nil {
				dndBe.ShowGhost(lastX, lastY, "📄 "+label+" · 松手自动粘贴")
			}

		case <-ticker.C:
			if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
				lastX, lastY = cx, cy
			}
			if !isLeftDown() {
				if !ready {
					// 用户在下载完成前松手：立即隐藏浮标，静默等待下载写入剪贴板，绝不盲点/盲粘贴。
					if dndBe != nil {
						dndBe.HideGhost()
					}
					select {
					case <-ctx.Done():
						return
					case <-timeout.C:
						logf("拉取跨屏拖放内容超时 (%s)", describeDragEvent(ev))
						sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: "download_timeout"})
						return
					case res := <-doneCh:
						if res.err != nil {
							logf("拉取跨屏拖放内容失败: %v", res.err)
							sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: res.err.Error()})
							return
						}
						if werr := writeClip(res.payload); werr != nil {
							logf("写入剪贴板兜底失败: %v", werr)
							sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: werr.Error()})
							return
						}
						logf("拖放内容已就绪（已提前松手），已写入本机剪贴板，按粘贴即可使用 (%s)", describeDragEvent(ev))
						sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
						return
					}
				}
				// 下载已就绪且用户在目标落点松手：隐藏浮标 -> 点击聚焦 -> 自动粘贴。
				if dndBe != nil {
					dndBe.HideGhost()
					dndBe.PerformDropPasteAt(lastX, lastY)
				}
				logf("跟手拖放已在落点自动粘贴 ✓ (%s)", describeDragEvent(ev))
				sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: true})
				return
			}
			if dndBe != nil {
				dndBe.MoveGhost(lastX, lastY)
			}
		}
	}
}

// handleMasterDragEdgeHit probes whether the user is dragging transferable content across Master's edge.
func (a *miniKVMApp) handleMasterDragEdgeHit(edge string, normY, screenX, screenY float64) {
	enabled, _, _, maxInlineMB, _ := a.dragSettings()
	if !enabled {
		return
	}
	ep, ok := a.clientByEdge(edge)
	if !ok {
		return
	}

	a.mu.Lock()
	srv := a.tcpSrv
	fileSrv := a.fileSrv
	dndBe := a.dndBe
	compName := a.computerName
	if a.dragProbing {
		a.mu.Unlock()
		return
	}
	a.dragProbing = true
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.dragProbing = false
		a.mu.Unlock()
	}()

	if srv == nil || dndBe == nil {
		return
	}
	peer, online := srv.Peer(ep.ID)
	if !online {
		return
	}

	payload, captured := dndBe.ProbeCapture(screenX, screenY, dragProbeTimeout)
	if !captured || payload.Empty() {
		// 非可跨屏拖拽（例如普通拖动软件标题栏），直接保持本机焦点不切屏。
		return
	}

	ev, err := a.buildDragEnterEvent(fileSrv, compName, edge, normY, payload, maxInlineMB)
	if err != nil {
		dndBe.CancelSourceDrag()
		a.addLog("跨屏拖放准备失败: %v", err)
		return
	}

	// 1. 优雅取消本机源端拖拽（绝不移动或删除源文件），并等待 25ms 让本机先消费 Escape 再切屏，避免 Escape 泄漏至对端。
	dndBe.CancelSourceDrag()
	time.Sleep(25 * time.Millisecond)
	// 2. 切入目标端屏幕，后续物理鼠标移动和左键抬起流向目标端。
	a.switchToClient(ep, edge, normY, false)
	// 3. 发送跨屏拖放交接包。
	if err := peer.SendJSON(proto.PacketDragEnter, ev); err != nil {
		a.addLog("发送跨屏拖放到 %s 失败: %v", ep.Name, err)
		return
	}
	a.addLog("跨屏拖放 → %s：%s", ep.Name, describeDragEvent(ev))
}

// handleServerDragEnterFromClient receives a drag handoff coming from a Client back onto Master.
func (a *miniKVMApp) handleServerDragEnterFromClient(ctx context.Context, peer *netchan.ControlPeer, ev proto.DragEnterEvent) {
	_, _, _, _, mode := a.dragSettings()

	a.mu.Lock()
	var retEdge string
	if a.activeClient != nil && a.activeClient.ID == peer.DeviceID {
		retEdge = a.activeClient.Edge
	}
	dndBe := a.dndBe
	cm := a.clipMgr
	hook := a.hook
	a.mu.Unlock()

	if retEdge == "" {
		// 若未精确匹配 activeClient，回退查找该 peer 配置的边缘。
		a.mu.Lock()
		for _, ep := range a.clients {
			if ep.ID == peer.DeviceID {
				retEdge = ep.Edge
				break
			}
		}
		a.mu.Unlock()
	}

	entryX, entryY := a.switchToLocalForDrag(retEdge, ev.EntryNormY)
	a.addLog("收到来自 %s 的跨屏拖放：%s（模式=%s），正在准备投放...", peer.DeviceID, describeDragEvent(ev), mode)

	isLeftDown := func() bool {
		if hook != nil {
			return hook.IsLocalLeftButtonDown()
		}
		return false
	}
	getCursorPos := func() (float64, float64) {
		if hook != nil {
			return hook.LocalCursorPos()
		}
		return entryX, entryY
	}
	writeClip := func(p dnd.Payload) error {
		return writeDragFallbackClipboard(cm, p)
	}
	sendEnd := func(endEv proto.DragEndEvent) {
		_ = peer.SendJSONAsync(proto.PacketDragEnd, endEv)
	}

	if mode == "ghost_paste" && dndBe != nil {
		payload, _, lx, ly, handled, err := materializeWithTracking(
			ctx, dndBe, ev, entryX, entryY, true,
			isLeftDown, getCursorPos, a.materializeDragPayload, dnd.ResolveDropDirAt,
			nil, writeClip, sendEnd, a.addLog,
		)
		if handled {
			return
		}
		if err != nil {
			a.addLog("拉取跨屏拖放内容失败: %v", err)
			sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
			return
		}
		runGhostPasteWithPayload(ctx, dndBe, ev, payload, lx, ly, isLeftDown, getCursorPos, writeClip, sendEnd, a.addLog)
		return
	}

	payload, fallbackOnly, lx, ly, handled, err := materializeWithTracking(
		ctx, dndBe, ev, entryX, entryY, false,
		isLeftDown, getCursorPos, a.materializeDragPayload, dnd.ResolveDropDirAt,
		nil, writeClip, sendEnd, a.addLog,
	)
	if handled {
		return
	}
	if err != nil {
		a.addLog("拉取跨屏拖放内容失败: %v", err)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
		return
	}
	entryX, entryY = lx, ly

	if fallbackOnly || dndBe == nil {
		var destDir string
		if ev.Kind == proto.ClipKindFiles {
			destDir, _ = dnd.ResolveDropDirAt(entryX, entryY)
		}
		deliverDeferredDrop(ev, payload, destDir, "超过直拖大小上限", writeClip, sendEnd, a.addLog)
		return
	}

	// 下载完成后实时核验物理左键状态与最新光标位置：
	// 若下载完成的瞬间用户恰好刚松手，尝试直接放入落点文件夹，否则启动原生拖拽（秒退自动无缝接力跟手气泡）。
	if hook != nil {
		if !isLeftDown() {
			var destDir string
			if ev.Kind == proto.ClipKindFiles {
				destDir, _ = dnd.ResolveDropDirAt(entryX, entryY)
			}
			deliverDeferredDrop(ev, payload, destDir, "已提前松手", writeClip, sendEnd, a.addLog)
			return
		}
		if cx, cy := getCursorPos(); cx != 0 || cy != 0 {
			entryX, entryY = cx, cy
		}
	}

	runNativeTargetWithAutoFallback(
		ctx, dndBe, ev, payload, entryX, entryY,
		isLeftDown, getCursorPos, writeClip, sendEnd,
		nil, nil, nil, a.addLog,
	)
}

// handleClientDragReturnEdge probes a drag hitting the Client's return edge toward Master.
func (a *miniKVMApp) handleClientDragReturnEdge(
	normY, screenX, screenY float64,
	injector *input.ClientInjector,
	fileSrv *netchan.FileServer,
	tcpClient *netchan.ControlClient,
) {
	enabled, _, _, maxInlineMB, _ := a.dragSettings()
	if !enabled {
		return
	}

	a.mu.Lock()
	dndBe := a.dndBe
	compName := a.computerName
	if a.dragProbing {
		a.mu.Unlock()
		return
	}
	a.dragProbing = true
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.dragProbing = false
		a.mu.Unlock()
	}()

	if dndBe == nil || tcpClient == nil {
		return
	}

	payload, captured := dndBe.ProbeCapture(screenX, screenY, dragProbeTimeout)
	if !captured || payload.Empty() {
		return
	}

	ev, err := a.buildDragEnterEvent(fileSrv, compName, "", normY, payload, maxInlineMB)
	if err != nil {
		dndBe.CancelSourceDrag()
		a.addLog("跨屏拖放准备失败: %v", err)
		return
	}

	dndBe.CancelSourceDrag()
	injector.LeaveForDragHandoff()
	if err := tcpClient.SendJSON(proto.PacketDragEnter, ev); err != nil {
		a.addLog("发送跨屏拖放到主控端失败: %v", err)
		return
	}
	a.addLog("跨屏拖放 → 主控端：%s", describeDragEvent(ev))
}

// handleClientDragEnter receives a drag handoff from Master onto this Client.
func (a *miniKVMApp) handleClientDragEnter(
	ctx context.Context,
	ev proto.DragEnterEvent,
	injector *input.ClientInjector,
	tcpClient *netchan.ControlClient,
	cm *clip.Manager,
	dragReleasedFlag *atomic.Bool,
) {
	_, _, _, _, mode := a.dragSettings()

	a.mu.Lock()
	dndBe := a.dndBe
	a.mu.Unlock()

	dragReleasedFlag.Store(false)
	// 整个接收与投放期间禁止空手回边把焦点弹回主控端，防止下载或跟手气泡中途被打断。
	injector.SetSuppressReturnEdge(true)
	a.addLog("收到来自 %s 的跨屏拖放：%s（模式=%s），正在准备投放...", ev.OriginDeviceID, describeDragEvent(ev), mode)

	isLeftDown := func() bool { return !dragReleasedFlag.Load() }
	writeClip := func(p dnd.Payload) error { return writeDragFallbackClipboard(cm, p) }
	sendEnd := func(endEv proto.DragEndEvent) { _ = tcpClient.SendJSONAsync(proto.PacketDragEnd, endEv) }

	startX, startY := injector.CurrentCursorPos()
	onEarlyRelease := func() {
		injector.SetDragButtonActive(false)
		injector.SetSuppressReturnEdge(false)
	}

	if mode == "ghost_paste" && dndBe != nil {
		defer injector.SetSuppressReturnEdge(false)
		payload, _, lx, ly, handled, err := materializeWithTracking(
			ctx, dndBe, ev, startX, startY, true,
			isLeftDown, injector.CurrentCursorPos, a.materializeDragPayload, dnd.ResolveDropDirAt,
			onEarlyRelease, writeClip, sendEnd, a.addLog,
		)
		if handled {
			return
		}
		if err != nil {
			a.addLog("拉取跨屏拖放内容失败: %v", err)
			sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
			return
		}
		runGhostPasteWithPayload(ctx, dndBe, ev, payload, lx, ly, isLeftDown, injector.CurrentCursorPos, writeClip, sendEnd, a.addLog)
		return
	}

	payload, fallbackOnly, lx, ly, handled, err := materializeWithTracking(
		ctx, dndBe, ev, startX, startY, false,
		isLeftDown, injector.CurrentCursorPos, a.materializeDragPayload, dnd.ResolveDropDirAt,
		onEarlyRelease, writeClip, sendEnd, a.addLog,
	)
	if handled {
		return
	}
	if err != nil {
		injector.SetSuppressReturnEdge(false)
		a.addLog("拉取跨屏拖放内容失败: %v", err)
		sendEnd(proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
		return
	}

	// 如果文件超过直拖阈值，或在下载完成瞬间用户刚好松开左键，优先自动放入目标桌面/文件夹，否则写剪贴板兜底。
	if fallbackOnly || dragReleasedFlag.Load() || dndBe == nil {
		injector.SetSuppressReturnEdge(false)
		reason := "已提前松开鼠标"
		if fallbackOnly {
			reason = "超过直拖大小上限"
		}
		var destDir string
		if ev.Kind == proto.ClipKindFiles {
			destDir, _ = dnd.ResolveDropDirAt(lx, ly)
		}
		deliverDeferredDrop(ev, payload, destDir, reason, writeClip, sendEnd, a.addLog)
		return
	}

	cx, cy := lx, ly
	if nx, ny := injector.CurrentCursorPos(); nx != 0 || ny != 0 {
		cx, cy = nx, ny
	}
	runNativeTargetWithAutoFallback(
		ctx, dndBe, ev, payload, cx, cy,
		isLeftDown, injector.CurrentCursorPos, writeClip, sendEnd,
		func(stillActive func() bool) {
			time.AfterFunc(45*time.Millisecond, func() {
				if stillActive() && !dragReleasedFlag.Load() {
					injector.SetDragButtonActive(true)
				}
			})
		},
		func() {
			injector.SetDragButtonActive(false)
		},
		func() {
			injector.SetDragButtonActive(false)
			injector.SetSuppressReturnEdge(false)
		},
		a.addLog,
	)
}

func sanitizeEdgeForLog(edge string) string {
	edge = strings.TrimSpace(edge)
	if edge == "" {
		return "none"
	}
	return edge
}
