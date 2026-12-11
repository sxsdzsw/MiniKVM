package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
)

const defaultLANSecret = "minikvm-lan-default"

type masterState struct {
	cfg      *config.Config
	lanIP    string
	tcpSrv   *netchan.ControlServer
	mouseUDP *netchan.MouseCoalescer
	hook     *input.MasterHook
	clipMgr  *clip.Manager

	mu           sync.Mutex
	clients      []*config.ClientEndpoint
	activeClient *config.ClientEndpoint // nil means focus is on local Windows Master
}

func (s *masterState) registerPeer(peer *netchan.ControlPeer) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, ep := range s.clients {
		if ep.ID == peer.DeviceID {
			ep.Host = peer.RemoteIP
			ep.UDPPort = peer.UDPPort
			ep.HTTPPort = peer.HTTPPort
			log.Printf("[auto] updated client %q (%s) -> slot %d (%s edge)", ep.ID, ep.Host, ep.Slot, ep.Edge)
			return
		}
	}

	// Pick first free slot (2 = Mac 1 / left, 3 = Mac 2 / right).
	slot := 2
	edge := "left"
	usedSlot := map[int]bool{}
	usedEdge := map[string]bool{}
	for _, ep := range s.clients {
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
		TCPPort:  s.cfg.Network.TCPPort,
		UDPPort:  peer.UDPPort,
		HTTPPort: peer.HTTPPort,
		Edge:     edge,
	}
	s.clients = append(s.clients, ep)
	log.Printf("[auto] registered client %q (%s) -> slot %d (%s edge)", ep.ID, ep.Host, ep.Slot, ep.Edge)
}

func (s *masterState) handleDisconnect(peer *netchan.ControlPeer) {
	s.mu.Lock()
	wasFocused := s.activeClient != nil && s.activeClient.ID == peer.DeviceID
	s.mu.Unlock()
	if wasFocused {
		log.Printf("[focus] active client %q disconnected, returning focus to Windows", peer.DeviceID)
		s.switchToWindows()
	}
}

func (s *masterState) clientBySlot(slot int) (*config.ClientEndpoint, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ep := range s.clients {
		if ep.Slot == slot {
			return ep, true
		}
	}
	return nil, false
}

func (s *masterState) clientByEdge(edge string) (*config.ClientEndpoint, bool) {
	edge = strings.ToLower(edge)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ep := range s.clients {
		if strings.ToLower(ep.Edge) == edge {
			return ep, true
		}
	}
	return nil, false
}

func (s *masterState) swapEdges() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ep := range s.clients {
		switch strings.ToLower(ep.Edge) {
		case "left":
			ep.Edge = "right"
		case "right":
			ep.Edge = "left"
		}
	}
	log.Printf("[focus] swapped left/right screen edges")
}

func (s *masterState) switchToWindows() {
	s.mu.Lock()
	prev := s.activeClient
	s.activeClient = nil
	s.mu.Unlock()

	s.mouseUDP.SetTarget(nil)
	s.hook.SetRemoteActive(false)
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM Master (%s) — Focus: Windows", s.lanIP))

	if prev != nil {
		if peer, ok := s.tcpSrv.Peer(prev.ID); ok {
			_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
		}
		log.Printf("[focus] switched back to Windows Master (from %s)", prev.Name)
	}
}

func (s *masterState) switchToClient(ep *config.ClientEndpoint, edge string) {
	if ep == nil {
		return
	}
	if _, ok := s.tcpSrv.Peer(ep.ID); !ok {
		log.Printf("[focus] target %s (%s) is not connected yet", ep.Name, ep.ID)
		return
	}

	udpAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", ep.Host, ep.UDPPort))
	if err != nil {
		log.Printf("[focus] resolve udp addr for %s failed: %v", ep.ID, err)
		return
	}

	s.mu.Lock()
	prev := s.activeClient
	s.activeClient = ep
	s.mu.Unlock()

	if prev != nil && prev.ID != ep.ID {
		if oldPeer, ok := s.tcpSrv.Peer(prev.ID); ok {
			_ = oldPeer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
		}
	}

	s.mouseUDP.SetTarget(udpAddr)
	s.hook.SetRemoteActive(true)
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM Master (%s) — Focus: %s", s.lanIP, ep.Name))

	if peer, ok := s.tcpSrv.Peer(ep.ID); ok {
		_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: true, Edge: edge})
	}
	log.Printf("[focus] switched to %s (%s:%d)", ep.Name, ep.Host, ep.UDPPort)
}

func (s *masterState) activePeer() (*netchan.ControlPeer, bool) {
	s.mu.Lock()
	ep := s.activeClient
	s.mu.Unlock()
	if ep == nil {
		return nil, false
	}
	return s.tcpSrv.Peer(ep.ID)
}

func loadMasterConfig(cfgPath, secretFlag string, ctrlAsCmdFlag bool) *config.Config {
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			cfg, err := config.Load(cfgPath)
			if err == nil && cfg.Device.Role == "master" {
				return cfg
			}
			if err != nil {
				log.Printf("[master] warning: ignoring invalid %s (%v), falling back to zero-config defaults", cfgPath, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[master] warning: stat %s failed: %v", cfgPath, err)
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
	cfgPath := flag.String("config", "config.yaml", "optional path to config.yaml (auto-config if missing)")
	secret := flag.String("secret", "", "optional shared LAN secret override")
	ctrlAsCmd := flag.Bool("ctrl-as-cmd", false, "map Ctrl to Command on Mac (MX Keys option)")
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
	}
	for i := range cfg.Clients {
		ep := cfg.Clients[i]
		state.clients = append(state.clients, &ep)
	}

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
			state.switchToWindows()
			return
		}
		if ep, ok := state.clientBySlot(slot); ok {
			state.switchToClient(ep, "hotkey")
		}
	}

	state.hook = input.NewMasterHook(cfg.Keyboard.CtrlAsCmd, input.MasterCallbacks{
		OnEscapeSlot: handleSlot,
		OnEdgeHit: func(edge string) {
			if ep, ok := state.clientByEdge(edge); ok {
				state.switchToClient(ep, edge)
			}
		},
		OnLocalPaste: func() {
			if paths, err := state.clipMgr.PullPendingFiles(ctx); err != nil {
				log.Printf("[master] lazy file pull failed: %v", err)
			} else if len(paths) > 0 {
				log.Printf("[master] pulled %d lazy file(s) for local paste", len(paths))
			}
		},
		OnMouseMove: func(dx, dy int32) {
			mouseUDP.AddDelta(dx, dy)
		},
		OnMouseButton: func(ev proto.MouseButtonEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSON(proto.PacketMouseButton, ev)
			}
		},
		OnMouseWheel: func(ev proto.MouseWheelEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSON(proto.PacketMouseWheel, ev)
			}
		},
		OnKey: func(ev proto.KeyEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSON(proto.PacketKeyEvent, ev)
			}
		},
		OnMediaKey: func(ev proto.MediaKeyEvent) {
			if peer, ok := state.activePeer(); ok {
				_ = peer.SendJSON(proto.PacketMediaKey, ev)
			}
		},
	})

	go mouseUDP.Run(ctx)
	go func() {
		if err := fileSrv.Serve(ctx); err != nil {
			log.Printf("[master] HTTP file server error: %v", err)
		}
	}()
	go func() {
		err := tcpSrv.Serve(ctx, func(peer *netchan.ControlPeer, ptype proto.PacketType, payload []byte) {
			if ptype == proto.PacketClipSync {
				var ev proto.ClipSyncEvent
				if err := json.Unmarshal(payload, &ev); err == nil {
					state.clipMgr.ApplyRemote(ev)
					tcpSrv.BroadcastJSON(ev.OriginDeviceID, proto.PacketClipSync, ev)
				}
			}
		})
		if err != nil {
			log.Printf("[master] TCP control server error: %v", err)
		}
	}()
	if cfg.Clipboard.Enabled {
		go state.clipMgr.Run(ctx)
	}
	if !*headless {
		go tray.Run(ctx, tray.Options{
			Title:        "MK",
			Tooltip:      fmt.Sprintf("MiniKVM Master (%s) — Focus: Windows", lanIP),
			ShowSlots:    true,
			OnSwitchSlot: handleSlot,
			OnSwapEdges:  state.swapEdges,
			OnQuit:       stop,
		})
	}

	fmt.Println("=======================================================")
	fmt.Printf("  MiniKVM Master 已启动（零配置自动注册模式）\n")
	fmt.Printf("  本机局域网 IP : %s\n", lanIP)
	fmt.Printf("  Mac 客户端只需填入此 IP 即可自动连接！\n")
	fmt.Printf("  逃生舱热键    : Ctrl+Alt+Shift+1(Win) / 2(Mac1) / 3(Mac2)\n")
	fmt.Println("=======================================================")

	if err := state.hook.Run(ctx); err != nil {
		log.Fatalf("[master] input hook stopped: %v", err)
	}
}
