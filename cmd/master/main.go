package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os/signal"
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

type masterState struct {
	cfg      *config.Config
	tcpSrv   *netchan.ControlServer
	mouseUDP *netchan.MouseCoalescer
	hook     *input.MasterHook
	clipMgr  *clip.Manager

	mu           sync.Mutex
	activeClient *config.ClientEndpoint // nil means focus is on local Windows Master
}

func (s *masterState) switchToWindows() {
	s.mu.Lock()
	prev := s.activeClient
	s.activeClient = nil
	s.mu.Unlock()

	s.mouseUDP.SetTarget(nil)
	s.hook.SetRemoteActive(false)
	tray.SetStatus("MK", "MiniKVM Master — Focus: Windows")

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
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM Master — Focus: %s", ep.Name))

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

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to MiniKVM config.yaml")
	headless := flag.Bool("headless", false, "run without system tray icon")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("[master] load config: %v", err)
	}
	if cfg.Device.Role != "master" {
		log.Fatalf("[master] config device.role must be 'master', got %q", cfg.Device.Role)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tcpAddr := fmt.Sprintf(":%d", cfg.Network.TCPPort)
	httpAddr := fmt.Sprintf(":%d", cfg.Network.HTTPPort)
	publicHTTPHost := fmt.Sprintf("%s:%d", cfg.Master.Host, cfg.Network.HTTPPort)
	if cfg.Master.Host == "" {
		publicHTTPHost = fmt.Sprintf("127.0.0.1:%d", cfg.Network.HTTPPort)
	}

	tcpSrv := netchan.NewControlServer(tcpAddr, cfg.Device.SharedSecret)
	fileSrv := netchan.NewFileServer(httpAddr, publicHTTPHost, cfg.Network.FileRateLimitMBps)
	mouseUDP, err := netchan.NewMouseCoalescer(time.Duration(cfg.Network.MouseCoalesceMs) * time.Millisecond)
	if err != nil {
		log.Fatalf("[master] init udp mouse coalescer: %v", err)
	}

	state := &masterState{
		cfg:      cfg,
		tcpSrv:   tcpSrv,
		mouseUDP: mouseUDP,
	}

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
		if ep, ok := cfg.ClientBySlot(slot); ok {
			state.switchToClient(ep, "hotkey")
		}
	}

	state.hook = input.NewMasterHook(cfg.Keyboard.CtrlAsCmd, input.MasterCallbacks{
		OnEscapeSlot: handleSlot,
		OnEdgeHit: func(edge string) {
			if ep, ok := cfg.ClientByEdge(edge); ok {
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
		log.Printf("[master] HTTP file server listening on %s (rate limit %d MB/s)", httpAddr, cfg.Network.FileRateLimitMBps)
		if err := fileSrv.Serve(ctx); err != nil {
			log.Printf("[master] HTTP file server error: %v", err)
		}
	}()
	go func() {
		log.Printf("[master] TCP control server listening on %s", tcpAddr)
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
			Tooltip:      "MiniKVM Master — Focus: Windows",
			ShowSlots:    true,
			OnSwitchSlot: handleSlot,
			OnQuit:       stop,
		})
	}

	log.Printf("[master] MiniKVM Master started (escape hatch: Ctrl+Alt+Shift+1/2/3)")
	if err := state.hook.Run(ctx); err != nil {
		log.Fatalf("[master] input hook stopped: %v", err)
	}
}
