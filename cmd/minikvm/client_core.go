package main

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/dnd"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
)

func (a *miniKVMApp) startClientCore(masterIP string) error {
	if runtime.GOOS == "darwin" {
		if !input.CheckAccessibility(true) {
			a.addLog("[提示] macOS 尚未授予「辅助功能」权限，请在系统设置中勾选 MiniKVM 后重启")
		}
	}

	ctx, cancel := context.WithCancel(a.rootCtx)
	injector := input.NewClientInjector()

	a.mu.Lock()
	compName := a.computerName
	sv := a.settings
	a.mu.Unlock()

	udpListen := fmt.Sprintf(":%d", a.cfg.Network.UDPPort)
	httpListen := fmt.Sprintf(":%d", a.cfg.Network.HTTPPort)
	localIP := netchan.DetectOutboundIP(masterIP)
	publicHTTPHost := fmt.Sprintf("%s:%d", localIP, a.cfg.Network.HTTPPort)
	masterTCP := fmt.Sprintf("%s:%d", masterIP, a.cfg.Network.TCPPort)

	tcpClient := netchan.NewControlClient(
		masterTCP,
		compName,
		a.cfg.Device.SharedSecret,
		a.cfg.Network.UDPPort,
		a.cfg.Network.HTTPPort,
		a.cfg.Network.HeartbeatSec,
	)
	tcpClient.OnConnected = func(addr string) {
		a.mu.Lock()
		a.statusText = fmt.Sprintf("MiniKVM 已连接到服务器 %s", addr)
		a.mu.Unlock()
		a.addLog("已成功连接到服务器 %s ✓", addr)
	}
	tcpClient.OnError = func(err error) {
		injector.OnFocusLeave()
		a.mu.Lock()
		dndBe := a.dndBe
		if a.running {
			a.statusText = fmt.Sprintf("连接 %s 失败，正在自动重试...", masterTCP)
		}
		a.mu.Unlock()
		if dndBe != nil {
			dndBe.CancelTargetDrag()
			dndBe.HideGhost()
		}
		a.addLog("连接服务器 %s 失败: %v（2秒后重试）", masterTCP, err)
	}

	var dragReleasedFlag atomic.Bool
	fileSrv := netchan.NewFileServer(httpListen, publicHTTPHost, a.cfg.Network.FileRateLimitMBps)
	dndBe := dnd.NewBackend()
	if err := dndBe.Start(ctx); err != nil {
		a.addLog("初始化跨屏拖放组件失败（仅影响拖放，不影响键鼠）: %v", err)
		dndBe = nil
	} else {
		dndBe.SetPhysicalLeftDownFunc(func() bool {
			return !dragReleasedFlag.Load()
		})
	}

	injector.SetOnReturnEdge(func(normY float64) {
		_ = tcpClient.SendJSONAsync(proto.PacketReturnEdge, proto.ReturnEdgeEvent{NormY: normY})
	})
	injector.SetOnDragReturnEdge(func(normY, screenX, screenY float64) {
		a.handleClientDragReturnEdge(normY, screenX, screenY, injector, fileSrv, tcpClient)
	})

	clipMgr := clip.NewManager(
		compName,
		sv.ClipboardMaxMB,
		a.cfg.Clipboard.PollIntervalMs,
		a.cfg.Clipboard.DownloadDir,
		fileSrv,
		func(ev proto.ClipSyncEvent) {
			if err := tcpClient.SendJSON(proto.PacketClipSync, ev); err != nil {
				a.addLog("发送剪贴板同步失败: %v", err)
			}
		},
	)
	clipMgr.SetEnabled(sv.ClipboardEnabled)

	a.mu.Lock()
	a.svcCancel = cancel
	a.tcpSrv = nil
	a.tcpCli = tcpClient
	a.fileSrv = fileSrv
	a.clipMgr = clipMgr
	a.dndBe = dndBe
	a.running = true
	a.statusText = fmt.Sprintf("MiniKVM 客户端正在运行 (连接到 %s)", masterIP)
	a.mu.Unlock()

	mouseRecv := netchan.NewMouseReceiver(udpListen)
	go func() {
		if err := mouseRecv.Serve(ctx, func(dx, dy int16) {
			injector.MoveRelative(dx, dy)
		}); err != nil && ctx.Err() == nil {
			a.addLog("UDP 鼠标接收错误: %v", err)
		}
	}()
	go func() {
		if err := fileSrv.Serve(ctx); err != nil && ctx.Err() == nil {
			a.addLog("HTTP 文件服务错误: %v", err)
		}
	}()
	go clipMgr.Run(ctx)

	clipApplyCh := make(chan proto.ClipSyncEvent, 16)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-clipApplyCh:
				clipMgr.ApplyRemote(ev)
			}
		}
	}()

	go func() {
		tcpClient.Run(ctx, func(_ *netchan.ControlPeer, ptype proto.PacketType, payload []byte) {
			switch ptype {
			case proto.PacketMouseButton:
				var ev proto.MouseButtonEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					if ev.Button == proto.MouseLeft && !ev.Down {
						dragReleasedFlag.Store(true)
						// 保险兜底：物理松手后若底层原生拖拽异常未回调结束，800ms 后自动解除回边锁定，绝不把鼠标困在副机。
						time.AfterFunc(800*time.Millisecond, func() {
							if dragReleasedFlag.Load() {
								injector.SetDragButtonActive(false)
								injector.SetSuppressReturnEdge(false)
							}
						})
					}
					injector.MouseButton(ev)
				}
			case proto.PacketMouseWheel:
				var ev proto.MouseWheelEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					injector.MouseWheel(ev)
				}
			case proto.PacketKeyEvent:
				var ev proto.KeyEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					isPaste := false
					if ev.Down {
						if runtime.GOOS == "darwin" && ev.MacKeyCode == input.MacKeyV && (ev.Modifiers&proto.ModCommand) != 0 {
							isPaste = true
						} else if runtime.GOOS == "windows" && (ev.WinVK == input.VKV || ev.MacKeyCode == input.MacKeyV) {
							isPaste = true
						}
					}
					if isPaste {
						if paths, err := clipMgr.PullPendingFiles(ctx); err != nil {
							a.addLog("按需拉取文件失败: %v", err)
						} else if len(paths) > 0 {
							a.addLog("已拉取 %d 个远程文件准备粘贴", len(paths))
						}
					}
					injector.KeyEvent(ev)
				}
			case proto.PacketMediaKey:
				var ev proto.MediaKeyEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					injector.MediaKey(ev)
				}
			case proto.PacketFocusSwitch:
				var ev proto.FocusSwitchEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					if ev.Active {
						if runtime.GOOS == "darwin" && !input.CheckAccessibility(false) {
							a.addLog("⚠️ macOS 辅助功能权限未生效：更新应用后请在「系统设置 -> 隐私与安全性 -> 辅助功能」中重新勾选 MiniKVM，否则鼠标无法在 Mac 端移动")
						}
						injector.OnFocusEnter(ev.MasterEdge, ev.EntryNormY, ev.ViaHotkey)
						tray.SetStatus("MK*", fmt.Sprintf("MiniKVM (%s -> %s) — 控制中", compName, masterIP))
						// 鼠标切入本机时若本机正处于锁屏且已开启自动解锁，异步触发唤醒解锁。
						go func() {
							_ = a.unlockMgr.TriggerAutoUnlock("focus_enter")
						}()
					} else {
						if dndBe != nil {
							dndBe.HideGhost()
						}
						injector.OnFocusLeave()
						tray.SetStatus("MK", fmt.Sprintf("MiniKVM (%s -> %s) — 待命", compName, masterIP))
					}
				}
			case proto.PacketLockScreen:
				a.addLog("收到主控端同步锁屏指令，立即锁屏")
				injector.OnFocusLeave()
				injector.LockScreen()
			case proto.PacketUnlockHint:
				var ev proto.UnlockHintEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					go func(reason string) {
						_ = a.unlockMgr.TriggerAutoUnlock(reason)
					}(ev.Reason)
				}
			case proto.PacketDragEnter:
				var ev proto.DragEnterEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					go a.handleClientDragEnter(ctx, ev, injector, tcpClient, clipMgr, &dragReleasedFlag)
				}
			case proto.PacketDragEnd:
				var ev proto.DragEndEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					if ev.Completed {
						a.addLog("主控端拖放完成 ✓ (%s)", ev.Reason)
					} else if ev.Reason != "" {
						a.addLog("主控端拖放反馈: %s", ev.Reason)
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
			}
		})
	}()

	tray.SetStatus("MK", fmt.Sprintf("MiniKVM v%s 客户端 -> %s", appVersion, masterIP))
	a.addLog("MiniKVM v%s 正在连接服务器 %s (本机 IP: %s)...", appVersion, masterTCP, localIP)
	return nil
}
