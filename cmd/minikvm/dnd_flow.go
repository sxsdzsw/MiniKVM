package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/dnd"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
)

const (
	dragProbeTimeout    = 140 * time.Millisecond
	dragDownloadTimeout = 25 * time.Second
)

func (a *miniKVMApp) dragSettings() (enabled bool, maxDirectMB int, downloadDir string, clipMaxMB int) {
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

func (a *miniKVMApp) materializeDragPayload(ctx context.Context, ev proto.DragEnterEvent) (payload dnd.Payload, fallbackOnly bool, err error) {
	_, maxDirectMB, downloadDir, _ := a.dragSettings()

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

// handleMasterDragEdgeHit probes whether the user is dragging transferable content across Master's edge.
func (a *miniKVMApp) handleMasterDragEdgeHit(edge string, normY, screenX, screenY float64) {
	enabled, _, _, maxInlineMB := a.dragSettings()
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

	// 1. 优雅取消本机源端拖拽（绝不移动或删除源文件）。
	dndBe.CancelSourceDrag()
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
	a.mu.Lock()
	var retEdge string
	if a.activeClient != nil && a.activeClient.ID == peer.DeviceID {
		retEdge = a.activeClient.Edge
	}
	dndBe := a.dndBe
	cm := a.clipMgr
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
	a.addLog("收到来自 %s 的跨屏拖放：%s，正在准备投放...", peer.DeviceID, describeDragEvent(ev))

	payload, fallbackOnly, err := a.materializeDragPayload(ctx, ev)
	if err != nil {
		a.addLog("拉取跨屏拖放内容失败: %v", err)
		_ = peer.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
		return
	}

	if fallbackOnly || dndBe == nil {
		if werr := writeDragFallbackClipboard(cm, payload); werr != nil {
			a.addLog("写入剪贴板兜底失败: %v", werr)
		} else {
			a.addLog("大文件已后台拉取完成并写入本机剪贴板，按粘贴即可使用 (%s)", describeDragEvent(ev))
		}
		_ = peer.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
		return
	}

	// 下载完成后实时核验物理左键状态与最新光标位置：
	// 若用户已提前松手则直接转剪贴板兜底，否则在最新光标位置启动原生拖拽。
	a.mu.Lock()
	hook := a.hook
	a.mu.Unlock()
	if hook != nil {
		if !hook.IsLocalLeftButtonDown() {
			if werr := writeDragFallbackClipboard(cm, payload); werr != nil {
				a.addLog("写入剪贴板兜底失败: %v", werr)
			} else {
				a.addLog("拖放内容已就绪（已提前松手），已放入本机剪贴板可直接粘贴 (%s)", describeDragEvent(ev))
			}
			_ = peer.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
			return
		}
		if cx, cy := hook.LocalCursorPos(); cx != 0 || cy != 0 {
			entryX, entryY = cx, cy
		}
	}

	a.addLog("已在本机发起原生拖拽，请继续移动鼠标到目标文件夹/应用并松手投放 (%s)", describeDragEvent(ev))
	err = dndBe.BeginTargetDrag(entryX, entryY, payload, func(completed bool) {
		if completed {
			a.addLog("跨屏拖放投放完成 ✓ (%s)", describeDragEvent(ev))
		} else {
			// 若未投放到有效窗口（如已提前松手），同步放进本机剪贴板兜底防止白传。
			_ = writeDragFallbackClipboard(cm, payload)
			a.addLog("跨屏拖放已结束（如未落入目标窗口，内容已放入剪贴板可直接粘贴）")
		}
		_ = peer.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: completed})
	})
	if err != nil {
		_ = writeDragFallbackClipboard(cm, payload)
		a.addLog("发起本机原生拖拽失败 (%v)，已放入剪贴板可直接粘贴", err)
		_ = peer.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
	}
}

// handleClientDragReturnEdge probes a drag hitting the Client's return edge toward Master.
func (a *miniKVMApp) handleClientDragReturnEdge(
	normY, screenX, screenY float64,
	injector *input.ClientInjector,
	fileSrv *netchan.FileServer,
	tcpClient *netchan.ControlClient,
) {
	enabled, _, _, maxInlineMB := a.dragSettings()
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
	a.mu.Lock()
	dndBe := a.dndBe
	a.mu.Unlock()

	dragReleasedFlag.Store(false)
	a.addLog("收到来自 %s 的跨屏拖放：%s，正在准备投放...", ev.OriginDeviceID, describeDragEvent(ev))

	payload, fallbackOnly, err := a.materializeDragPayload(ctx, ev)
	if err != nil {
		a.addLog("拉取跨屏拖放内容失败: %v", err)
		_ = tcpClient.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
		return
	}

	// 如果文件超过直拖阈值，或在下载期间用户已经提前松开左键，直接写入剪贴板兜底绝不丢文件。
	if fallbackOnly || dragReleasedFlag.Load() || dndBe == nil {
		if werr := writeDragFallbackClipboard(cm, payload); werr != nil {
			a.addLog("写入剪贴板兜底失败: %v", werr)
		} else {
			reason := "已提前松开鼠标"
			if fallbackOnly {
				reason = "超过直拖大小上限"
			}
			a.addLog("拖放内容已就绪（%s），已写入本机剪贴板，按粘贴即可使用 (%s)", reason, describeDragEvent(ev))
		}
		_ = tcpClient.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: true, Reason: "clipboard_fallback"})
		return
	}

	cx, cy := injector.CurrentCursorPos()
	a.addLog("已在本机发起原生拖拽，请继续移动鼠标到目标文件夹/应用并松手投放 (%s)", describeDragEvent(ev))
	err = dndBe.BeginTargetDrag(cx, cy, payload, func(completed bool) {
		injector.SetDragButtonActive(false)
		if completed {
			a.addLog("跨屏拖放投放完成 ✓ (%s)", describeDragEvent(ev))
		} else {
			_ = writeDragFallbackClipboard(cm, payload)
			a.addLog("跨屏拖放已结束（如未落入目标窗口，内容已放入剪贴板可直接粘贴）")
		}
		_ = tcpClient.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: completed})
	})
	if err != nil {
		injector.SetDragButtonActive(false)
		_ = writeDragFallbackClipboard(cm, payload)
		a.addLog("发起原生拖拽失败 (%v)，已放入剪贴板可直接粘贴", err)
		_ = tcpClient.SendJSONAsync(proto.PacketDragEnd, proto.DragEndEvent{DragID: ev.DragID, Completed: false, Reason: err.Error()})
		return
	}
	// 等 Initiator 完成合成左键按下（25ms）后再开启 Client 拖拽移动态，避免提前发出的 Dragged 事件竞态。
	time.AfterFunc(30*time.Millisecond, func() {
		if !dragReleasedFlag.Load() {
			injector.SetDragButtonActive(true)
		}
	})
}

func sanitizeEdgeForLog(edge string) string {
	edge = strings.TrimSpace(edge)
	if edge == "" {
		return "none"
	}
	return edge
}
