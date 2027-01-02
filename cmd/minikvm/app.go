package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/dnd"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
	"minikvm/internal/unlock"
	"minikvm/internal/webui"
)

const (
	appVersion           = "1.1.11"
	defaultLANSecret     = "minikvm-lan-default"
	uiListenAddr         = "127.0.0.1:24803"
	currentConfigVersion = 2
)

type persistedAppConfig struct {
	ConfigVersion  int                     `json:"config_version,omitempty"`
	ComputerName   string                  `json:"computer_name"`
	Mode           string                  `json:"mode"` // "server" or "client"
	TargetServerIP string                  `json:"target_server_ip"`
	Clients        []config.ClientEndpoint `json:"clients"`
	Settings       webui.SettingsView      `json:"settings"`
}

type miniKVMApp struct {
	rootCtx   context.Context
	cfg       *config.Config
	lanIP     string
	unlockMgr *unlock.Manager

	mu                sync.Mutex
	computerName      string
	mode              string
	targetServerIP    string
	running           bool
	statusText        string
	clients           []*config.ClientEndpoint
	activeClient      *config.ClientEndpoint
	lastFocusSwitch   time.Time
	lastLockAt        time.Time
	lastUnlockBcastAt time.Time
	dragProbing       bool
	settings          webui.SettingsView
	logs              []string

	// Active service cancel + handles
	onQuit    func()
	svcCancel context.CancelFunc
	tcpSrv    *netchan.ControlServer
	tcpCli    *netchan.ControlClient
	fileSrv   *netchan.FileServer
	mouseUDP  *netchan.MouseCoalescer
	hook      *input.MasterHook
	clipMgr   *clip.Manager
	dndBe     dnd.Backend
}

func newMiniKVMApp(ctx context.Context) *miniKVMApp {
	cfg := config.DefaultConfig()
	cfg.Device.SharedSecret = defaultLANSecret

	host, err := os.Hostname()
	if err != nil || host == "" {
		host = runtime.GOOS
	}
	host = strings.TrimSuffix(host, ".local")

	defaultMode := "client"
	if runtime.GOOS == "windows" {
		defaultMode = "server"
	}

	app := &miniKVMApp{
		rootCtx:      ctx,
		cfg:          cfg,
		lanIP:        netchan.DetectLANIP(),
		computerName: host,
		mode:         defaultMode,
		statusText:   "MiniKVM 未在运行",
		settings: webui.SettingsView{
			SwitchDelayMs:     0,
			InvertScroll:      true,
			CtrlAsCmd:         false,
			ClipboardEnabled:  true,
			ClipboardMaxMB:    10,
			DragDropEnabled:   true,
			DragDropMaxMB:     100,
			DragDropMode:      "native",
			AutoUnlockEnabled: false,
			SyncUnlockPeers:   true,
		},
	}
	app.unlockMgr = unlock.NewManager(app.addLog)
	app.loadState()
	app.unlockMgr.SetEnabled(app.settings.AutoUnlockEnabled)
	return app
}

func stateFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "minikvm-app.json"
	}
	return filepath.Join(home, ".minikvm-app.json")
}

func (a *miniKVMApp) loadState() {
	b, err := os.ReadFile(stateFilePath())
	if err != nil {
		// Migrate legacy saved client IP if present.
		if home, herr := os.UserHomeDir(); herr == nil {
			if lb, lerr := os.ReadFile(filepath.Join(home, ".minikvm-client.json")); lerr == nil {
				var old struct {
					MasterHost string `json:"master_host"`
				}
				if json.Unmarshal(lb, &old) == nil && old.MasterHost != "" {
					a.targetServerIP = strings.TrimSpace(old.MasterHost)
				}
			}
		}
		return
	}
	var st persistedAppConfig
	if err := json.Unmarshal(b, &st); err != nil {
		return
	}
	if strings.TrimSpace(st.ComputerName) != "" {
		a.computerName = strings.TrimSpace(st.ComputerName)
	}
	if st.Mode == "server" || st.Mode == "client" {
		a.mode = st.Mode
	}
	if strings.TrimSpace(st.TargetServerIP) != "" {
		a.targetServerIP = strings.TrimSpace(st.TargetServerIP)
	}
	for i := range st.Clients {
		ep := st.Clients[i]
		a.clients = append(a.clients, &ep)
	}
	if st.Settings.ClipboardMaxMB <= 0 {
		st.Settings.ClipboardMaxMB = 10
	}
	if st.Settings.DragDropMaxMB <= 0 {
		st.Settings.DragDropMaxMB = 100
	}
	st.Settings.DragDropMode = normalizeDragDropMode(st.Settings.DragDropMode)
	// 兼容旧版配置迁移：首次升级到 v2 自动开启跨屏拖放与同步解锁广播。
	if st.ConfigVersion < currentConfigVersion {
		st.Settings.DragDropEnabled = true
		st.Settings.SyncUnlockPeers = true
	}
	a.settings = st.Settings
}

func (a *miniKVMApp) saveStateLocked() {
	st := persistedAppConfig{
		ConfigVersion:  currentConfigVersion,
		ComputerName:   a.computerName,
		Mode:           a.mode,
		TargetServerIP: a.targetServerIP,
		Settings:       a.settings,
		Clients:        make([]config.ClientEndpoint, 0, len(a.clients)),
	}
	for _, ep := range a.clients {
		st.Clients = append(st.Clients, *ep)
	}
	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.WriteFile(stateFilePath(), b, 0o600)
	}
}

func (a *miniKVMApp) addLog(format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	log.Print(line)
	a.mu.Lock()
	a.logs = append(a.logs, line)
	if len(a.logs) > 250 {
		a.logs = a.logs[len(a.logs)-250:]
	}
	a.mu.Unlock()
}

func (a *miniKVMApp) GetStatus() webui.StatusResponse {
	a.mu.Lock()
	defer a.mu.Unlock()

	active := "windows"
	if a.activeClient != nil {
		active = a.activeClient.ID
	}
	clients := make([]webui.ClientView, 0, len(a.clients))
	for _, ep := range a.clients {
		online := false
		if a.tcpSrv != nil {
			_, online = a.tcpSrv.Peer(ep.ID)
		}
		clients = append(clients, webui.ClientView{
			ID:     ep.ID,
			Name:   ep.Name,
			Host:   ep.Host,
			Slot:   ep.Slot,
			Edge:   ep.Edge,
			Online: online,
		})
	}
	accOK := true
	if runtime.GOOS == "darwin" {
		accOK = input.CheckAccessibility(false)
	}
	logsCopy := append([]string(nil), a.logs...)
	unlockSt := a.unlockMgr.Status()
	return webui.StatusResponse{
		Version:         appVersion,
		AppOS:           runtime.GOOS,
		ComputerName:    a.computerName,
		Mode:            a.mode,
		Running:         a.running,
		StatusText:      a.statusText,
		MasterIP:        a.lanIP,
		TargetServerIP:  a.targetServerIP,
		AccessibilityOK: accOK,
		HTTPPort:        a.cfg.Network.HTTPPort,
		ActiveFocus:     active,
		Clients:         clients,
		Settings:        a.settings,
		Unlock:          unlockSt,
		Logs:            logsCopy,
	}
}

func (a *miniKVMApp) SetComputerName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("名称不能为空")
	}
	a.mu.Lock()
	a.computerName = name
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("本机名称已修改为 %q", name)
	return nil
}

func (a *miniKVMApp) SetMode(mode string) error {
	if mode != "server" && mode != "client" {
		return fmt.Errorf("无效模式: %s", mode)
	}
	_ = a.StopService()
	a.mu.Lock()
	a.mode = mode
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("工作模式已切换为: %s", mode)
	return nil
}

func (a *miniKVMApp) SetTargetServerIP(ip string) error {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return fmt.Errorf("服务器 IP 不能为空")
	}
	a.mu.Lock()
	a.targetServerIP = ip
	a.saveStateLocked()
	a.mu.Unlock()
	return nil
}

func (a *miniKVMApp) StartService() error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil
	}
	mode := a.mode
	targetIP := a.targetServerIP
	a.mu.Unlock()

	if mode == "server" {
		return a.startServerCore()
	}
	if targetIP == "" {
		return fmt.Errorf("请先输入 Windows 服务器的局域网 IP")
	}
	return a.startClientCore(targetIP)
}

func (a *miniKVMApp) StopService() error {
	a.mu.Lock()
	cancel := a.svcCancel
	dndBe := a.dndBe
	a.svcCancel = nil
	a.running = false
	a.activeClient = nil
	a.tcpSrv = nil
	a.tcpCli = nil
	a.fileSrv = nil
	a.mouseUDP = nil
	a.hook = nil
	a.clipMgr = nil
	a.dndBe = nil
	a.statusText = "MiniKVM 未在运行"
	a.mu.Unlock()

	if dndBe != nil {
		dndBe.HideGhost()
		dndBe.Stop()
	}
	if cancel != nil {
		cancel()
		a.addLog("MiniKVM 服务已停止")
	}
	tray.SetStatus("MK", "MiniKVM — 未在运行")
	return nil
}

func (a *miniKVMApp) AssignEdge(clientID, edge string) error {
	edge = strings.ToLower(strings.TrimSpace(edge))
	if edge != "left" && edge != "right" && edge != "none" {
		return fmt.Errorf("invalid edge %q", edge)
	}
	a.mu.Lock()
	var found bool
	for _, ep := range a.clients {
		if ep.ID == clientID {
			ep.Edge = edge
			found = true
		} else if edge != "none" && ep.Edge == edge {
			ep.Edge = "none"
		}
	}
	if !found {
		a.mu.Unlock()
		return fmt.Errorf("client %q not found", clientID)
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("屏幕布局已更新：%s -> %s", clientID, edge)
	return nil
}

func (a *miniKVMApp) SwapEdges() {
	a.mu.Lock()
	for _, ep := range a.clients {
		switch strings.ToLower(ep.Edge) {
		case "left":
			ep.Edge = "right"
		case "right":
			ep.Edge = "left"
		}
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("已对调左右屏幕位置")
}

func (a *miniKVMApp) ResetLayout() {
	a.mu.Lock()
	for i, ep := range a.clients {
		switch i {
		case 0:
			ep.Edge = "left"
		case 1:
			ep.Edge = "right"
		default:
			ep.Edge = "none"
		}
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.addLog("屏幕布局已重置")
}

func normalizeDragDropMode(mode string) string {
	if mode == "ghost_paste" {
		return "ghost_paste"
	}
	return "native"
}

func (a *miniKVMApp) UpdateSettings(sv webui.SettingsView) {
	if sv.SwitchDelayMs < 0 {
		sv.SwitchDelayMs = 0
	}
	if sv.ClipboardMaxMB <= 0 {
		sv.ClipboardMaxMB = 10
	}
	if sv.DragDropMaxMB <= 0 {
		sv.DragDropMaxMB = 100
	}
	sv.DragDropMode = normalizeDragDropMode(sv.DragDropMode)
	a.mu.Lock()
	a.settings = sv
	a.saveStateLocked()
	hook := a.hook
	cm := a.clipMgr
	a.mu.Unlock()

	if hook != nil {
		hook.SetSwitchDelayMs(sv.SwitchDelayMs)
		hook.SetCtrlAsCmd(sv.CtrlAsCmd)
	}
	if cm != nil {
		cm.SetEnabled(sv.ClipboardEnabled)
		cm.SetMaxInlineMB(sv.ClipboardMaxMB)
	}
	a.unlockMgr.SetEnabled(sv.AutoUnlockEnabled)
	a.addLog("设置已更新：切屏延迟=%dms, 剪贴板=%v(%dMB), 跨屏拖放=%v(%dMB, 模式=%s), 自动解锁=%v, 同步解锁=%v",
		sv.SwitchDelayMs, sv.ClipboardEnabled, sv.ClipboardMaxMB, sv.DragDropEnabled, sv.DragDropMaxMB, sv.DragDropMode, sv.AutoUnlockEnabled, sv.SyncUnlockPeers)
}

func (a *miniKVMApp) SaveUnlockCredential(secret string) error {
	if err := a.unlockMgr.SaveCredential(secret); err != nil {
		return err
	}
	// 保存凭据后自动启用本机自动解锁，减少二次点击。
	a.mu.Lock()
	a.settings.AutoUnlockEnabled = true
	a.saveStateLocked()
	a.mu.Unlock()
	a.unlockMgr.SetEnabled(true)
	return nil
}

func (a *miniKVMApp) ClearUnlockCredential() error {
	if err := a.unlockMgr.ClearCredential(); err != nil {
		return err
	}
	a.mu.Lock()
	a.settings.AutoUnlockEnabled = false
	a.saveStateLocked()
	a.mu.Unlock()
	a.unlockMgr.SetEnabled(false)
	return nil
}

func (a *miniKVMApp) InstallUnlockService() error {
	err := unlock.InstallService()
	if err != nil {
		a.addLog("安装 Windows 锁屏服务失败: %v", err)
		return err
	}
	a.addLog("Windows 锁屏/UAC 后台服务已安装并启动 ✓")
	return nil
}

func (a *miniKVMApp) UninstallUnlockService() error {
	err := unlock.UninstallService()
	if err != nil {
		a.addLog("卸载 Windows 锁屏服务失败: %v", err)
		return err
	}
	a.addLog("Windows 锁屏/UAC 后台服务已卸载")
	return nil
}

func (a *miniKVMApp) handleLocalSessionLock() {
	a.mu.Lock()
	isServer := a.mode == "server" && a.running
	a.mu.Unlock()
	if isServer {
		a.lockAllDevices(false, "session_lock")
	}
}

func (a *miniKVMApp) handleLocalSessionUnlock() {
	a.mu.Lock()
	if !a.running || !a.settings.SyncUnlockPeers || time.Since(a.lastUnlockBcastAt) < 2*time.Second {
		a.mu.Unlock()
		return
	}
	a.lastUnlockBcastAt = time.Now()
	srv := a.tcpSrv
	cli := a.tcpCli
	compName := a.computerName
	a.mu.Unlock()

	ev := proto.UnlockHintEvent{
		OriginDeviceID: compName,
		Reason:         "peer_unlock",
	}
	if srv != nil {
		srv.BroadcastJSON("", proto.PacketUnlockHint, ev)
		a.addLog("本机已解锁，已向所有在线客户端广播同步解锁信号")
	} else if cli != nil {
		if err := cli.SendJSONAsync(proto.PacketUnlockHint, ev); err == nil {
			a.addLog("本机已解锁，已通知主控端及其他设备同步解锁")
		}
	}
}

func (a *miniKVMApp) ClearLogs() {
	a.mu.Lock()
	a.logs = nil
	a.mu.Unlock()
}

func (a *miniKVMApp) SetQuitFunc(fn func()) {
	a.mu.Lock()
	a.onQuit = fn
	a.mu.Unlock()
}

func (a *miniKVMApp) RequestQuit() {
	a.mu.Lock()
	fn := a.onQuit
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}
