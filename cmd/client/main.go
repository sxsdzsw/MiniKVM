package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
)

const defaultLANSecret = "minikvm-lan-default"

type savedClientState struct {
	MasterHost string `json:"master_host"`
}

func init() {
	runtime.LockOSThread()
}

func stateFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".minikvm-client.json"
	}
	return filepath.Join(home, ".minikvm-client.json")
}

func loadSavedMasterIP() string {
	b, err := os.ReadFile(stateFilePath())
	if err != nil {
		return ""
	}
	var st savedClientState
	if err := json.Unmarshal(b, &st); err != nil {
		return ""
	}
	return strings.TrimSpace(st.MasterHost)
}

func saveMasterIP(ip string) {
	b, _ := json.MarshalIndent(savedClientState{MasterHost: ip}, "", "  ")
	_ = os.WriteFile(stateFilePath(), b, 0o600)
}

func promptMasterIP(headless bool, defaultIP string) string {
	if !headless && runtime.GOOS == "darwin" {
		script := fmt.Sprintf(
			`text returned of (display dialog "请输入 Windows 主控端的局域网 IP 地址：" default answer %q with title "MiniKVM Client" buttons {"取消", "连接"} default button "连接")`,
			defaultIP,
		)
		out, err := exec.Command("osascript", "-e", script).Output()
		if err == nil {
			ip := strings.TrimSpace(string(out))
			if ip != "" {
				return ip
			}
		}
	}

	fmt.Printf("请输入 Windows 主控端的局域网 IP（例如 192.168.1.100）: ")
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func resolveClientConfig(cfgPath, masterFlag, secretFlag string, headless bool) *config.Config {
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			if cfg, err := config.Load(cfgPath); err == nil && cfg.Device.Role == "client" {
				if masterFlag != "" {
					cfg.Master.Host = masterFlag
				}
				return cfg
			}
		}
	}

	cfg := config.DefaultConfig()
	hostName, err := os.Hostname()
	if err != nil || hostName == "" {
		hostName = "mac-client"
	}
	hostName = strings.TrimSuffix(hostName, ".local")
	cfg.Device.ID = hostName
	cfg.Device.Role = "client"
	cfg.Device.SharedSecret = defaultLANSecret
	if secretFlag != "" {
		cfg.Device.SharedSecret = secretFlag
	}

	masterIP := strings.TrimSpace(masterFlag)
	if masterIP == "" {
		masterIP = loadSavedMasterIP()
	}
	if masterIP == "" {
		masterIP = promptMasterIP(headless, "")
	}
	if masterIP == "" {
		log.Fatalf("[client] 未提供 Windows 主控端 IP，已退出")
	}
	saveMasterIP(masterIP)
	cfg.Master.Host = masterIP
	return cfg
}

func main() {
	cfgPath := flag.String("config", "config.yaml", "optional path to config.yaml")
	masterIP := flag.String("master", "", "Windows Master LAN IP")
	secret := flag.String("secret", "", "optional shared LAN secret override")
	headless := flag.Bool("headless", false, "run without macOS menu bar icon")
	flag.Parse()

	ipArg := *masterIP
	if ipArg == "" && flag.NArg() > 0 {
		ipArg = flag.Arg(0)
	}

	// Verify macOS Accessibility permission up front and trigger system prompt if missing.
	if runtime.GOOS == "darwin" {
		if !input.CheckAccessibility(true) {
			log.Println("=======================================================")
			log.Println("  [重要] macOS 尚未授予「辅助功能」权限，鼠标键盘将被系统拦截！")
			log.Println("  请前往：系统设置 -> 隐私与安全性 -> 辅助功能")
			log.Println("  勾选你的终端（Terminal）或 minikvm-client，然后重启本程序。")
			log.Println("=======================================================")
		} else {
			log.Println("[client] macOS 辅助功能权限检查通过 ✓")
		}
	}

	cfg := resolveClientConfig(*cfgPath, ipArg, *secret, *headless)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	injector := input.NewClientInjector()

	udpListen := fmt.Sprintf(":%d", cfg.Network.UDPPort)
	httpListen := fmt.Sprintf(":%d", cfg.Network.HTTPPort)
	localIP := netchan.DetectOutboundIP(cfg.Master.Host)
	publicHTTPHost := fmt.Sprintf("%s:%d", localIP, cfg.Network.HTTPPort)

	masterTCP := fmt.Sprintf("%s:%d", cfg.Master.Host, cfg.Network.TCPPort)
	tcpClient := netchan.NewControlClient(
		masterTCP,
		cfg.Device.ID,
		cfg.Device.SharedSecret,
		cfg.Network.UDPPort,
		cfg.Network.HTTPPort,
		cfg.Network.HeartbeatSec,
	)

	// Seamless edge return: when Mac cursor crosses back toward Windows, notify Master.
	injector.SetOnReturnEdge(func(normY float64) {
		_ = tcpClient.SendJSON(proto.PacketReturnEdge, proto.ReturnEdgeEvent{NormY: normY})
	})

	fileSrv := netchan.NewFileServer(httpListen, publicHTTPHost, cfg.Network.FileRateLimitMBps)
	clipMgr := clip.NewManager(
		cfg.Device.ID,
		cfg.Clipboard.MaxInlineMB,
		cfg.Clipboard.PollIntervalMs,
		cfg.Clipboard.DownloadDir,
		fileSrv,
		func(ev proto.ClipSyncEvent) {
			if err := tcpClient.SendJSON(proto.PacketClipSync, ev); err != nil {
				log.Printf("[client] send clipboard sync failed: %v", err)
			}
		},
	)

	mouseRecv := netchan.NewMouseReceiver(udpListen)
	go func() {
		if err := mouseRecv.Serve(ctx, func(dx, dy int16) {
			injector.MoveRelative(dx, dy)
		}); err != nil {
			log.Printf("[client] UDP mouse receiver error: %v", err)
		}
	}()

	go func() {
		if err := fileSrv.Serve(ctx); err != nil {
			log.Printf("[client] HTTP file server error: %v", err)
		}
	}()

	if cfg.Clipboard.Enabled {
		go clipMgr.Run(ctx)
	}

	log.Printf("[client] MiniKVM Client %q (本机IP: %s) 正在连接 Master %s ...", cfg.Device.ID, localIP, masterTCP)

	runTCP := func() {
		tcpClient.Run(ctx, func(_ *netchan.ControlPeer, ptype proto.PacketType, payload []byte) {
			switch ptype {
			case proto.PacketMouseButton:
				var ev proto.MouseButtonEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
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
					if ev.Down && ev.MacKeyCode == input.MacKeyV && (ev.Modifiers&proto.ModCommand) != 0 {
						if paths, err := clipMgr.PullPendingFiles(ctx); err != nil {
							log.Printf("[client] lazy file pull failed: %v", err)
						} else if len(paths) > 0 {
							log.Printf("[client] pulled %d lazy file(s) for paste", len(paths))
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
					log.Printf("[client] focus active=%v edge=%q normY=%.2f viaHotkey=%v", ev.Active, ev.MasterEdge, ev.EntryNormY, ev.ViaHotkey)
					if ev.Active {
						injector.OnFocusEnter(ev.MasterEdge, ev.EntryNormY, ev.ViaHotkey)
						tray.SetStatus("MK*", fmt.Sprintf("MiniKVM (%s -> %s) — Active", cfg.Device.ID, cfg.Master.Host))
					} else {
						injector.OnFocusLeave()
						tray.SetStatus("MK", fmt.Sprintf("MiniKVM (%s -> %s) — Standby", cfg.Device.ID, cfg.Master.Host))
					}
				}
			case proto.PacketLockScreen:
				log.Println("[client] 收到主控端同步锁屏指令，立即锁屏")
				injector.OnFocusLeave()
				injector.LockScreen()
			case proto.PacketClipSync:
				var ev proto.ClipSyncEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					clipMgr.ApplyRemote(ev)
				}
			}
		})
	}

	if *headless {
		runTCP()
		return
	}

	go runTCP()
	tray.Run(ctx, tray.Options{
		Title:   "MK",
		Tooltip: fmt.Sprintf("MiniKVM (%s -> %s) — Standby", cfg.Device.ID, cfg.Master.Host),
		OnQuit:  stop,
	})
}
