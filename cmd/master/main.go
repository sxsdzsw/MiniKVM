package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/desktop"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
	"minikvm/internal/webui"
)

const defaultLANSecret = "minikvm-lan-default"

func loadMasterConfig(cfgPath, secretFlag string, ctrlAsCmdFlag bool) *config.Config {
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			cfg, err := config.Load(cfgPath)
			if err == nil && cfg.Device.Role == "master" {
				return cfg
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[master] stat %s failed: %v", cfgPath, err)
		}
	}

	cfg := config.DefaultConfig()
	cfg.Device.ID = "master"
	cfg.Device.Role = "master"
	cfg.Device.SharedSecret = defaultLANSecret
	if secretFlag != "" {
		cfg.Device.SharedSecret = secretFlag
	}
	cfg.Keyboard.CtrlAsCmd = ctrlAsCmdFlag
	return cfg
}

func main() {
	input.EnableDPIAwareness()

	cfgPath := flag.String("config", "config.yaml", "optional path to config.yaml")
	secret := flag.String("secret", "", "optional shared LAN secret override")
	ctrlAsCmd := flag.Bool("ctrl-as-cmd", false, "map Ctrl to Command on Mac")
	headless := flag.Bool("headless", false, "run without system tray icon")
	flag.Parse()

	cfg := loadMasterConfig(*cfgPath, *secret, *ctrlAsCmd)

	lanIP := cfg.Master.Host
	if lanIP == "" {
		lanIP = netchan.DetectLANIP()
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tcpAddr := fmt.Sprintf(":%d", cfg.Network.TCPPort)
	httpAddr := fmt.Sprintf(":%d", cfg.Network.HTTPPort)
	publicHTTPHost := fmt.Sprintf("%s:%d", lanIP, cfg.Network.HTTPPort)
	uiAddr := fmt.Sprintf("localhost:%d", cfg.Network.HTTPPort)

	tcpSrv := netchan.NewControlServer(tcpAddr, cfg.Device.SharedSecret)
	fileSrv := netchan.NewFileServer(httpAddr, publicHTTPHost, cfg.Network.FileRateLimitMBps)
	mouseUDP, err := netchan.NewMouseCoalescer(time.Duration(cfg.Network.MouseCoalesceMs) * time.Millisecond)
	if err != nil {
		log.Fatalf("[master] init udp mouse coalescer: %v", err)
	}

	state := &masterState{
		cfg:      cfg,
		lanIP:    lanIP,
		tcpSrv:   tcpSrv,
		mouseUDP: mouseUDP,
		settings: webui.SettingsView{
			SwitchDelayMs: 0,
			InvertScroll:  true,
			CtrlAsCmd:     cfg.Keyboard.CtrlAsCmd,
		},
	}
	for i := range cfg.Clients {
		ep := cfg.Clients[i]
		state.clients = append(state.clients, &ep)
	}
	state.loadPersistedState()

	fileSrv.SetExtraRoutes(func(mux *http.ServeMux) {
		webui.RegisterRoutes(mux, state)
	})

	tcpSrv.OnConnect = state.registerPeer
	tcpSrv.OnDisconnect = state.handleDisconnect

	state.clipMgr = clip.NewManager(
		cfg.Device.ID,
		cfg.Clipboard.MaxInlineMB,
		cfg.Clipboard.PollIntervalMs,
		cfg.Clipboard.DownloadDir,
		fileSrv,
		func(ev proto.ClipSyncEvent) {
			tcpSrv.BroadcastJSON(ev.OriginDeviceID, proto.PacketClipSync, ev)
		},
	)

	handleSlot := func(slot int) {
		if slot == 1 {
			state.switchToWindows("", 0.5)
			return
		}
		if ep, ok := state.clientBySlot(slot); ok {
			state.switchToClient(ep, ep.Edge, 0.5, true)
		}
	}

	state.hook = input.NewMasterHook(state.settings.CtrlAsCmd, input.MasterCallbacks{
		OnEscapeSlot: handleSlot,
		OnEdgeHit: func(edge string, normY float64) {
			if ep, ok := state.clientByEdge(edge); ok {
				state.switchToClient(ep, edge, normY, false)
			}
		},
		OnLockAll: func() {
			state.lockAllDevices(false, "lock_hotkey")
		},
		OnLocalPaste: func() {
			if paths, err := state.clipMgr.PullPendingFiles(ctx); err != nil {
				state.addLog("按需拉取文件失败: %v", err)
			} else if len(paths) > 0 {
				state.addLog("已拉取 %d 个远程文件准备粘贴", len(paths))
			}
		},
		OnMouseMove: func(dx, dy int32) {
			mouseUDP.AddDelta(dx, dy)
		},
		OnMouseButton: func(ev proto.MouseButtonEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketMouseButton, ev)
			}
		},
		OnMouseWheel: func(ev proto.MouseWheelEvent) {
			state.mu.Lock()
			inv := state.settings.InvertScroll
			state.mu.Unlock()
			if inv {
				ev.DY = -ev.DY
				ev.DX = -ev.DX
			}
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketMouseWheel, ev)
			}
		},
		OnKey: func(ev proto.KeyEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketKeyEvent, ev)
			}
		},
		OnMediaKey: func(ev proto.MediaKeyEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSONAsync(proto.PacketMediaKey, ev)
			}
		},
	})
	state.hook.SetSwitchDelayMs(state.settings.SwitchDelayMs)

	go mouseUDP.Run(ctx)
	go func() {
		if err := fileSrv.Serve(ctx); err != nil {
			state.addLog("HTTP 服务错误: %v", err)
		}
	}()
	go func() {
		err := tcpSrv.Serve(ctx, func(peer *netchan.ControlPeer, ptype proto.PacketType, payload []byte) {
			switch ptype {
			case proto.PacketReturnEdge:
				var ev proto.ReturnEdgeEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					state.mu.Lock()
					var retEdge string
					if state.activeClient != nil && state.activeClient.ID == peer.DeviceID {
						retEdge = state.activeClient.Edge
					}
					state.mu.Unlock()
					if retEdge != "" {
						state.switchToWindows(retEdge, ev.NormY)
					}
				}
			case proto.PacketClipSync:
				var ev proto.ClipSyncEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					state.clipMgr.ApplyRemote(ev)
					tcpSrv.BroadcastJSON(ev.OriginDeviceID, proto.PacketClipSync, ev)
				}
			}
		})
		if err != nil {
			state.addLog("TCP 控制服务错误: %v", err)
		}
	}()
	if cfg.Clipboard.Enabled {
		go state.clipMgr.Run(ctx)
	}
	openDesktopUI := func() {
		desktop.OpenAppWindow(fmt.Sprintf("http://%s/", uiAddr))
	}
	if !*headless {
		go tray.Run(ctx, tray.Options{
			Title:         "MK",
			Tooltip:       fmt.Sprintf("MiniKVM Master (%s) — 双击打开主界面", lanIP),
			ShowSlots:     true,
			OnOpenUI:      openDesktopUI,
			OnSwitchSlot:  handleSlot,
			OnSwapEdges:   state.SwapEdges,
			OnLockAll:     state.LockAll,
			OnSessionLock: func() { state.lockAllDevices(false, "windows_session_lock") },
			OnQuit:        stop,
		})
		go func() {
			time.Sleep(350 * time.Millisecond)
			openDesktopUI()
		}()
	}

	fmt.Println("=======================================================")
	fmt.Printf("  MiniKVM Master 已启动\n")
	fmt.Printf("  本机局域网 IP : %s （Mac 端填此 IP）\n", lanIP)
	fmt.Printf("  可视化控制台  : http://%s/\n", uiAddr)
	fmt.Printf("  逃生舱热键    : Ctrl+Alt+Shift+1(Win) / 2(Mac1) / 3(Mac2)\n")
	fmt.Println("=======================================================")
	state.addLog("MiniKVM Master 已启动 | IP: %s | 控制台: http://%s/", lanIP, uiAddr)

	if err := state.hook.Run(ctx); err != nil {
		log.Fatalf("[master] input hook stopped: %v", err)
	}
}
