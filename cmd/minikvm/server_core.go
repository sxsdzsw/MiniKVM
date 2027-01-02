package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"runtime"
	"strings"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/dnd"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
)

func (a *miniKVMApp) startServerCore() error {
	ctx, cancel := context.WithCancel(a.rootCtx)

	tcpAddr := fmt.Sprintf(":%d", a.cfg.Network.TCPPort)
	httpAddr := fmt.Sprintf(":%d", a.cfg.Network.HTTPPort)
	publicHTTPHost := fmt.Sprintf("%s:%d", a.lanIP, a.cfg.Network.HTTPPort)

	tcpSrv := netchan.NewControlServer(tcpAddr, a.cfg.Device.SharedSecret)
	fileSrv := netchan.NewFileServer(httpAddr, publicHTTPHost, a.cfg.Network.FileRateLimitMBps)
	mouseUDP, err := netchan.NewMouseCoalescer(time.Duration(a.cfg.Network.MouseCoalesceMs) * time.Millisecond)
	if err != nil {
		cancel()
		return fmt.Errorf("初始化 UDP 鼠标通道失败: %w", err)
	}

	a.mu.Lock()
	sv := a.settings
	compName := a.computerName
	a.mu.Unlock()

	clipMgr := clip.NewManager(
		compName,
		sv.ClipboardMaxMB,
		a.cfg.Clipboard.PollIntervalMs,
		a.cfg.Clipboard.DownloadDir,
		fileSrv,
		func(ev proto.ClipSyncEvent) {
			tcpSrv.BroadcastJSON(ev.OriginDeviceID, proto.PacketClipSync, ev)
		},
	)
	clipMgr.SetEnabled(sv.ClipboardEnabled)

	dndBe := dnd.NewBackend()
	if err := dndBe.Start(ctx); err != nil {
		a.addLog("初始化跨屏拖放组件失败（仅影响拖放，不影响键鼠）: %v", err)
		dndBe = nil
	}

	hook := input.NewMasterHook(sv.CtrlAsCmd, input.MasterCallbacks{
		OnEscapeSlot: a.handleSlot,
		OnEdgeHit: func(edge string, normY float64) {
			if ep, ok := a.clientByEdge(edge); ok {
				a.switchToClient(ep, edge, normY, false)
			}
		},
		OnDragEdgeHit: a.handleMasterDragEdgeHit,
		OnLockAll: func() {
			a.lockAllDevices(false, "lock_hotkey")
		},
		OnLocalPaste: func() {
			if paths, err := clipMgr.PullPendingFiles(ctx); err != nil {
				a.addLog("按需拉取文件失败: %v", err)
			} else if len(paths) > 0 {
				a.addLog("已拉取 %d 个远程文件准备粘贴", len(paths))
			}
		},
		OnMouseMove: func(dx, dy int32) {
			mouseUDP.AddDelta(dx, dy)
		},
		OnMouseButton: func(ev proto.MouseButtonEvent) {
			mouseUDP.FlushNow()
			if peer, ok := a.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketMouseButton, ev)
			}
		},
		OnMouseWheel: func(ev proto.MouseWheelEvent) {
			a.mu.Lock()
			inv := a.settings.InvertScroll
			a.mu.Unlock()
			if peer, ok := a.activePeer(); ok {
				// Only invert scroll across different OS families (Win <-> Mac), not Win->Win or Mac->Mac.
				if inv && peer.Platform != "" && peer.Platform != runtime.GOOS {
					ev.DY = -ev.DY
					ev.DX = -ev.DX
				}
				_ = peer.SendJSONAsync(proto.PacketMouseWheel, ev)
			}
		},
		OnKey: func(ev proto.KeyEvent) {
			if peer, ok := a.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketKeyEvent, ev)
			}
		},
		OnMediaKey: func(ev proto.MediaKeyEvent) {
			if peer, ok := a.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketMediaKey, ev)
			}
		},
	})
	hook.SetSwitchDelayMs(sv.SwitchDelayMs)
	if dndBe != nil {
		dndBe.SetPhysicalLeftDownFunc(hook.IsLocalLeftButtonDown)
	}

	tcpSrv.OnConnect = a.registerPeer
	tcpSrv.OnDisconnect = a.handleDisconnect

	a.mu.Lock()
	a.svcCancel = cancel
	a.tcpSrv = tcpSrv
	a.tcpCli = nil
	a.fileSrv = fileSrv
	a.mouseUDP = mouseUDP
	a.hook = hook
	a.clipMgr = clipMgr
	a.dndBe = dndBe
	a.running = true
	a.statusText = fmt.Sprintf("MiniKVM 服务器正在运行 (%s)", a.lanIP)
	a.mu.Unlock()

	go mouseUDP.Run(ctx)
	go func() {
		if err := fileSrv.Serve(ctx); err != nil && ctx.Err() == nil {
			a.addLog("文件通道错误: %v", err)
		}
	}()
	clipApplyCh := make(chan proto.ClipSyncEvent, 16)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-clipApplyCh:
				clipMgr.ApplyRemote(ev)
				tcpSrv.BroadcastJSON(ev.OriginDeviceID, proto.PacketClipSync, ev)
			}
		}
	}()

	go func() {
		err := tcpSrv.Serve(ctx, func(peer *netchan.ControlPeer, ptype proto.PacketType, payload []byte) {
			switch ptype {
			case proto.PacketReturnEdge:
				var ev proto.ReturnEdgeEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					a.mu.Lock()
					var retEdge string
					if a.activeClient != nil && a.activeClient.ID == peer.DeviceID && time.Since(a.lastFocusSwitch) > 200*time.Millisecond {
						retEdge = a.activeClient.Edge
					}
					a.mu.Unlock()
					if retEdge != "" {
						a.switchToWindows(retEdge, ev.NormY)
					}
				}
			case proto.PacketClipSync:
				var ev proto.ClipSyncEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					select {
					case clipApplyCh <- ev:
					default:
					}
				}
			case proto.PacketDragEnter:
				var ev proto.DragEnterEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					go a.handleServerDragEnterFromClient(ctx, peer, ev)
				}
			case proto.PacketDragEnd:
				var ev proto.DragEndEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					if ev.Completed {
						a.addLog("对端拖放完成 ✓ (%s)", ev.Reason)
					} else if ev.Reason != "" {
						a.addLog("对端拖放反馈: %s", ev.Reason)
					}
				}
			case proto.PacketUnlockHint:
				var ev proto.UnlockHintEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					// 客户端解锁时，尝试解锁本机并转发给其他在线客户端。
					tcpSrv.BroadcastJSON(peer.DeviceID, proto.PacketUnlockHint, ev)
					go func(reason string) {
						_ = a.unlockMgr.TriggerAutoUnlock(reason)
					}(ev.Reason)
				}
			}
		})
		if err != nil && ctx.Err() == nil {
			a.addLog("TCP 控制服务错误: %v", err)
		}
	}()
	go clipMgr.Run(ctx)
	go func() {
		if err := hook.Run(ctx); err != nil && ctx.Err() == nil {
			a.addLog("输入钩子停止: %v", err)
		}
	}()

	tray.SetStatus("MK", fmt.Sprintf("MiniKVM v%s 服务器 (%s) — 运行中", appVersion, a.lanIP))
	a.addLog("MiniKVM v%s 服务器已启动 | 本机 IP: %s", appVersion, a.lanIP)
	return nil
}

func (a *miniKVMApp) registerPeer(peer *netchan.ControlPeer) {
	a.mu.Lock()
	for _, ep := range a.clients {
		if ep.ID == peer.DeviceID {
			ep.Host = peer.RemoteIP
			ep.UDPPort = peer.UDPPort
			ep.HTTPPort = peer.HTTPPort
			a.saveStateLocked()
			slot, edge := ep.Slot, ep.Edge
			a.mu.Unlock()
			a.addLog("客户端 %q (%s) 已连接 -> Slot %d (%s)", peer.DeviceID, peer.RemoteIP, slot, edge)
			return
		}
	}

	slot := 2
	edge := "left"
	usedSlot := map[int]bool{}
	usedEdge := map[string]bool{}
	for _, ep := range a.clients {
		usedSlot[ep.Slot] = true
		usedEdge[ep.Edge] = true
	}
	if usedSlot[2] {
		slot = 3
		for usedSlot[slot] {
			slot++
		}
	}
	if usedEdge["left"] {
		if !usedEdge["right"] {
			edge = "right"
		} else {
			edge = "none"
		}
	}

	ep := &config.ClientEndpoint{
		ID:       peer.DeviceID,
		Name:     peer.DeviceID,
		Slot:     slot,
		Host:     peer.RemoteIP,
		TCPPort:  a.cfg.Network.TCPPort,
		UDPPort:  peer.UDPPort,
		HTTPPort: peer.HTTPPort,
		Edge:     edge,
	}
	a.clients = append(a.clients, ep)
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("新客户端 %q (%s) 已自动注册 -> Slot %d (%s)", ep.ID, ep.Host, ep.Slot, ep.Edge)
}

func (a *miniKVMApp) handleDisconnect(peer *netchan.ControlPeer) {
	a.mu.Lock()
	wasFocused := a.activeClient != nil && a.activeClient.ID == peer.DeviceID
	dndBe := a.dndBe
	a.mu.Unlock()
	a.addLog("客户端 %q 已断开连接", peer.DeviceID)
	if dndBe != nil {
		dndBe.HideGhost()
	}
	if wasFocused {
		if dndBe != nil {
			dndBe.CancelTargetDrag()
		}
		a.switchToWindows("", 0.5)
	}
}

func (a *miniKVMApp) handleSlot(slot int) {
	if slot == 1 {
		a.switchToWindows("", 0.5)
		return
	}
	if ep, ok := a.clientBySlot(slot); ok {
		a.switchToClient(ep, ep.Edge, 0.5, true)
	}
}

func (a *miniKVMApp) clientBySlot(slot int) (*config.ClientEndpoint, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ep := range a.clients {
		if ep.Slot == slot {
			return ep, true
		}
	}
	return nil, false
}

func (a *miniKVMApp) clientByEdge(edge string) (*config.ClientEndpoint, bool) {
	edge = strings.ToLower(edge)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ep := range a.clients {
		if strings.ToLower(ep.Edge) == edge {
			return ep, true
		}
	}
	return nil, false
}

func (a *miniKVMApp) activePeer() (*netchan.ControlPeer, bool) {
	a.mu.Lock()
	ep := a.activeClient
	srv := a.tcpSrv
	a.mu.Unlock()
	if ep == nil || srv == nil {
		return nil, false
	}
	return srv.Peer(ep.ID)
}

func (a *miniKVMApp) switchToWindows(returnFromEdge string, normY float64) {
	_, _ = a.switchToLocalForDrag(returnFromEdge, normY)
}

func (a *miniKVMApp) switchToLocalForDrag(returnFromEdge string, normY float64) (float64, float64) {
	a.mu.Lock()
	hadClient := a.activeClient != nil
	hook := a.hook
	a.mu.Unlock()

	// 离开远端屏幕前，先在 activeClient 尚未清空时补发全部残留按键与修饰键释放事件。
	if hadClient && hook != nil {
		hook.ReleaseRemoteKeys()
	}

	a.mu.Lock()
	prev := a.activeClient
	a.activeClient = nil
	a.lastFocusSwitch = time.Now()
	mouseUDP := a.mouseUDP
	hook = a.hook
	srv := a.tcpSrv
	a.mu.Unlock()

	if mouseUDP != nil {
		mouseUDP.SetTarget(nil)
	}
	var entryX, entryY float64
	if hook != nil {
		if returnFromEdge == "left" || returnFromEdge == "right" {
			entryX, entryY = hook.WarpToEdgePos(returnFromEdge, normY)
		}
		hook.SetRemoteActive(false)
	}
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM (%s) — 焦点: 本机", a.lanIP))

	if prev != nil {
		if srv != nil {
			if peer, ok := srv.Peer(prev.ID); ok {
				_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
			}
		}
		a.addLog("焦点切回本机 (来自 %s)", prev.Name)
	}
	return entryX, entryY
}

func (a *miniKVMApp) switchToClient(ep *config.ClientEndpoint, masterEdge string, normY float64, viaHotkey bool) {
	if ep == nil {
		return
	}
	a.mu.Lock()
	srv := a.tcpSrv
	mouseUDP := a.mouseUDP
	hook := a.hook
	a.mu.Unlock()
	if srv == nil || mouseUDP == nil || hook == nil {
		return
	}

	peer, ok := srv.Peer(ep.ID)
	if !ok {
		a.addLog("无法切换：目标 %s 当前离线", ep.Name)
		return
	}
	udpAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", ep.Host, ep.UDPPort))
	if err != nil {
		return
	}

	a.mu.Lock()
	needReleaseOld := a.activeClient != nil && a.activeClient.ID != ep.ID
	a.mu.Unlock()
	if needReleaseOld {
		hook.ReleaseRemoteKeys()
	}

	a.mu.Lock()
	prev := a.activeClient
	a.activeClient = ep
	a.lastFocusSwitch = time.Now()
	a.mu.Unlock()

	if prev != nil && prev.ID != ep.ID {
		if oldPeer, ok := srv.Peer(prev.ID); ok {
			_ = oldPeer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
		}
	}

	_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{
		Active:     true,
		MasterEdge: masterEdge,
		EntryNormY: normY,
		ViaHotkey:  viaHotkey,
	})
	// 先锁定并锚定本机光标，再开启 UDP 转发，避免切屏瞬间的锚点 warp 泄漏到副机。
	hook.SetRemoteActive(true)
	mouseUDP.SetTarget(udpAddr)
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM (%s) — 焦点: %s", a.lanIP, ep.Name))
	a.addLog("焦点切换至 %s (%s, 边缘=%s, Y=%.0f%%)", ep.Name, ep.Host, masterEdge, normY*100)
}

func (a *miniKVMApp) FocusDevice(deviceID string) {
	if deviceID == "" || deviceID == "windows" {
		a.switchToWindows("", 0.5)
		return
	}
	a.mu.Lock()
	var target *config.ClientEndpoint
	for _, ep := range a.clients {
		if ep.ID == deviceID {
			target = ep
			break
		}
	}
	a.mu.Unlock()
	if target != nil {
		a.switchToClient(target, target.Edge, 0.5, true)
	}
}

func (a *miniKVMApp) lockAllDevices(lockWindowsToo bool, reason string) {
	a.mu.Lock()
	if time.Since(a.lastLockAt) < 2*time.Second {
		a.mu.Unlock()
		return
	}
	a.lastLockAt = time.Now()
	srv := a.tcpSrv
	a.mu.Unlock()

	a.switchToWindows("", 0.5)
	if srv != nil {
		srv.BroadcastJSON("", proto.PacketLockScreen, proto.LockScreenEvent{Reason: reason})
		a.addLog("已向所有在线客户端广播同步锁屏")
	}
	if lockWindowsToo {
		input.LockWorkStation()
	}
}

func (a *miniKVMApp) LockAll() {
	a.lockAllDevices(true, "ui_or_tray")
}
