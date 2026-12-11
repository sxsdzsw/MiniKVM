package main

import (
	"context"
	"net/http"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"minikvm/internal/desktop"
	"minikvm/internal/input"
	"minikvm/internal/tray"
	"minikvm/internal/webui"
)

func init() {
	runtime.LockOSThread()
}

func main() {
	input.EnableDPIAwareness()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app := newMiniKVMApp(ctx)

	// Dedicated local UI server stays alive even when KVM service is stopped.
	mux := http.NewServeMux()
	webui.RegisterRoutes(mux, app)
	uiSrv := &http.Server{
		Addr:    uiListenAddr,
		Handler: mux,
	}
	go func() {
		_ = uiSrv.ListenAndServe()
	}()
	go func() {
		<-ctx.Done()
		_ = app.StopService()
		_ = uiSrv.Close()
	}()

	// Auto-start server on Windows, or auto-connect client on macOS if server IP was already saved.
	app.mu.Lock()
	autoStart := (app.mode == "server" && runtime.GOOS == "windows") ||
		(app.mode == "client" && app.targetServerIP != "")
	app.mu.Unlock()
	if autoStart {
		_ = app.StartService()
	}

	uiURL := "http://" + uiListenAddr + "/"
	openUI := func() {
		desktop.OpenAppWindow(uiURL)
	}

	go func() {
		time.Sleep(300 * time.Millisecond)
		openUI()
	}()

	tray.Run(ctx, tray.Options{
		Title:         "MK",
		Tooltip:       "MiniKVM — 点击打开主界面",
		ShowSlots:     runtime.GOOS == "windows",
		OnOpenUI:      openUI,
		OnSwitchSlot:  app.handleSlot,
		OnSwapEdges:   app.SwapEdges,
		OnLockAll:     app.LockAll,
		OnSessionLock: func() { app.lockAllDevices(false, "windows_session_lock") },
		OnQuit:        stop,
	})
}
