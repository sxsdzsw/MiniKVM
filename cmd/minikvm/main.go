package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"minikvm/internal/desktop"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/tray"
	"minikvm/internal/unlock"
	"minikvm/internal/webui"
)

func init() {
	runtime.LockOSThread()
}

func main() {
	runWinSvc := flag.Bool("service", false, "run Windows SYSTEM lock-screen & unlock helper service")
	runWinAgent := flag.Bool("secure-agent", false, "run Windows active-session secure desktop agent")
	installWinSvc := flag.Bool("install-service", false, "install and start Windows helper service")
	uninstallWinSvc := flag.Bool("uninstall-service", false, "stop and uninstall Windows helper service")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *runWinSvc {
		if err := unlock.RunWindowsService(ctx); err != nil {
			os.Exit(1)
		}
		return
	}
	if *runWinAgent {
		if err := unlock.RunWindowsSecureAgent(ctx); err != nil {
			os.Exit(1)
		}
		return
	}
	if *installWinSvc {
		if err := unlock.InstallService(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *uninstallWinSvc {
		if err := unlock.UninstallService(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	input.EnableDPIAwareness()
	// 启动前自动替换旧托盘进程，确保双击新版后不会静默连到旧版实例。
	ensureSingleInstance(uiListenAddr)

	app := newMiniKVMApp(ctx)
	app.SetQuitFunc(stop)
	go func() {
		netchan.CleanupOldDragDirs(app.cfg.Clipboard.DownloadDir, 24*time.Hour)
		netchan.CleanupOldDragDirs(defaultTempFilesDir(), 24*time.Hour)
	}()

	// Dedicated local UI server stays alive even when KVM service is stopped.
	mux := http.NewServeMux()
	webui.RegisterRoutes(mux, app)
	uiSrv := &http.Server{
		Addr:    uiListenAddr,
		Handler: mux,
	}
	if uiLn, err := net.Listen("tcp", uiListenAddr); err == nil {
		go func() {
			_ = uiSrv.Serve(uiLn)
		}()
	} else {
		go func() {
			_ = uiSrv.ListenAndServe()
		}()
	}
	go func() {
		<-ctx.Done()
		_ = app.StopService()
		_ = uiSrv.Close()
	}()

	// Auto-start server mode, or auto-connect client mode if server IP was already saved.
	app.mu.Lock()
	autoStart := app.mode == "server" || (app.mode == "client" && app.targetServerIP != "")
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
		Title:           "MK",
		Tooltip:         "MiniKVM — 点击打开主界面",
		ShowSlots:       runtime.GOOS == "windows",
		OnOpenUI:        openUI,
		OnSwitchSlot:    app.handleSlot,
		OnSwapEdges:     app.SwapEdges,
		OnLockAll:       app.LockAll,
		OnSessionLock:   app.handleLocalSessionLock,
		OnSessionUnlock: app.handleLocalSessionUnlock,
		OnQuit:          stop,
	})
}
