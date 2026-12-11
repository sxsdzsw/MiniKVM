package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os/signal"
	"runtime"
	"syscall"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
)

func init() {
	// macOS AppKit (NSStatusBar) must run on the initial OS main thread.
	runtime.LockOSThread()
}

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to MiniKVM config.yaml")
	publicIP := flag.String("advertise-ip", "", "LAN IP advertised in lazy file download URLs (optional)")
	headless := flag.Bool("headless", false, "run without macOS menu bar icon")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("[client] load config: %v", err)
	}
	if cfg.Device.Role != "client" {
		log.Fatalf("[client] config device.role must be 'client', got %q", cfg.Device.Role)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	injector := input.NewClientInjector()

	udpListen := fmt.Sprintf(":%d", cfg.Network.UDPPort)
	httpListen := fmt.Sprintf(":%d", cfg.Network.HTTPPort)
	advertiseHost := *publicIP
	if advertiseHost == "" {
		advertiseHost = "127.0.0.1"
	}
	publicHTTPHost := fmt.Sprintf("%s:%d", advertiseHost, cfg.Network.HTTPPort)

	masterTCP := fmt.Sprintf("%s:%d", cfg.Master.Host, cfg.Master.TCPPort)
	tcpClient := netchan.NewControlClient(
		masterTCP,
		cfg.Device.ID,
		cfg.Device.SharedSecret,
		cfg.Network.HTTPPort,
		cfg.Network.HeartbeatSec,
	)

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

	// Channel 1: UDP mouse movement receiver (zero head-of-line blocking).
	mouseRecv := netchan.NewMouseReceiver(udpListen)
	go func() {
		log.Printf("[client] UDP mouse receiver listening on %s", udpListen)
		if err := mouseRecv.Serve(ctx, func(dx, dy int16) {
			injector.MoveRelative(dx, dy)
		}); err != nil {
			log.Printf("[client] UDP mouse receiver error: %v", err)
		}
	}()

	// Channel 3: Isolated rate-limited HTTP file server for lazy transfer.
	go func() {
		log.Printf("[client] HTTP file server listening on %s (rate limit %d MB/s)", httpListen, cfg.Network.FileRateLimitMBps)
		if err := fileSrv.Serve(ctx); err != nil {
			log.Printf("[client] HTTP file server error: %v", err)
		}
	}()

	if cfg.Clipboard.Enabled {
		go clipMgr.Run(ctx)
	}

	// Channel 2: TCP_NODELAY control & keyboard/clipboard channel.
	log.Printf("[client] MiniKVM Client %q connecting to master %s ...", cfg.Device.ID, masterTCP)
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
					// Lazy file transfer: when Cmd+V is pressed, pull pending files before injecting paste.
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
					log.Printf("[client] focus active=%v edge=%q", ev.Active, ev.Edge)
					if ev.Active {
						tray.SetStatus("MK*", fmt.Sprintf("MiniKVM (%s) — Active", cfg.Device.ID))
					} else {
						tray.SetStatus("MK", fmt.Sprintf("MiniKVM (%s) — Standby", cfg.Device.ID))
					}
				}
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
		Tooltip: fmt.Sprintf("MiniKVM (%s) — Standby", cfg.Device.ID),
		OnQuit:  stop,
	})
}
