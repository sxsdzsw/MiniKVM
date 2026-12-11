package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"minikvm/internal/clip"
	"minikvm/internal/config"
	"minikvm/internal/input"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
	"minikvm/internal/tray"
	"minikvm/internal/webui"
)

const layoutFileName = "minikvm-layout.json"

type persistedMasterState struct {
	Clients  []config.ClientEndpoint `json:"clients"`
	Settings webui.SettingsView      `json:"settings"`
}

type masterState struct {
	cfg      *config.Config
	lanIP    string
	tcpSrv   *netchan.ControlServer
	mouseUDP *netchan.MouseCoalescer
	hook     *input.MasterHook
	clipMgr  *clip.Manager

	mu              sync.Mutex
	clients         []*config.ClientEndpoint
	activeClient    *config.ClientEndpoint
	lastFocusSwitch time.Time
	settings        webui.SettingsView
	logs            []string
	lastLockAt      time.Time
}

func (s *masterState) addLog(format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	log.Print(line)
	s.mu.Lock()
	s.logs = append(s.logs, line)
	if len(s.logs) > 200 {
		s.logs = s.logs[len(s.logs)-200:]
	}
	s.mu.Unlock()
}

func (s *masterState) loadPersistedState() {
	b, err := os.ReadFile(layoutFileName)
	if err != nil {
		return
	}
	var st persistedMasterState
	if err := json.Unmarshal(b, &st); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.clients) == 0 && len(st.Clients) > 0 {
		for i := range st.Clients {
			ep := st.Clients[i]
			s.clients = append(s.clients, &ep)
		}
	}
	s.settings = st.Settings
}

func (s *masterState) savePersistedStateLocked() {
	st := persistedMasterState{
		Settings: s.settings,
		Clients:  make([]config.ClientEndpoint, 0, len(s.clients)),
	}
	for _, ep := range s.clients {
		st.Clients = append(st.Clients, *ep)
	}
	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.WriteFile(layoutFileName, b, 0o644)
	}
}

func (s *masterState) registerPeer(peer *netchan.ControlPeer) {
	s.mu.Lock()
	for _, ep := range s.clients {
		if ep.ID == peer.DeviceID {
			ep.Host = peer.RemoteIP
			ep.UDPPort = peer.UDPPort
			ep.HTTPPort = peer.HTTPPort
			s.savePersistedStateLocked()
			slot, edge := ep.Slot, ep.Edge
			s.mu.Unlock()
			s.addLog("Mac %q (%s) 已重新连接 -> Slot %d (%s)", peer.DeviceID, peer.RemoteIP, slot, edge)
			return
		}
	}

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
	s.savePersistedStateLocked()
	s.mu.Unlock()

	s.addLog("新 Mac %q (%s) 已自动注册 -> Slot %d (%s 边缘)", ep.ID, ep.Host, ep.Slot, ep.Edge)
}

func (s *masterState) handleDisconnect(peer *netchan.ControlPeer) {
	s.mu.Lock()
	wasFocused := s.activeClient != nil && s.activeClient.ID == peer.DeviceID
	s.mu.Unlock()
	s.addLog("Mac %q 已断开连接", peer.DeviceID)
	if wasFocused {
		s.addLog("焦点所在 Mac 断线，自动切回 Windows")
		s.switchToWindows("", 0.5)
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

func (s *masterState) switchToWindows(returnFromEdge string, normY float64) {
	s.mu.Lock()
	prev := s.activeClient
	s.activeClient = nil
	s.lastFocusSwitch = time.Now()
	s.mu.Unlock()

	s.mouseUDP.SetTarget(nil)
	// Warp Windows cursor to the entry edge BEFORE releasing remoteActive so it never flashes at screen center.
	if returnFromEdge == "left" || returnFromEdge == "right" {
		s.hook.WarpToEdge(returnFromEdge, normY)
	}
	s.hook.SetRemoteActive(false)
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM Master (%s) — Focus: Windows", s.lanIP))

	if prev != nil {
		if peer, ok := s.tcpSrv.Peer(prev.ID); ok {
			_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
		}
		s.addLog("焦点切回 Windows Master (来自 %s)", prev.Name)
	}
}

func (s *masterState) switchToClient(ep *config.ClientEndpoint, masterEdge string, normY float64, viaHotkey bool) {
	if ep == nil {
		return
	}
	peer, ok := s.tcpSrv.Peer(ep.ID)
	if !ok {
		s.addLog("无法切换：目标 %s 当前离线", ep.Name)
		return
	}

	udpAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", ep.Host, ep.UDPPort))
	if err != nil {
		s.addLog("解析 UDP 地址失败 (%s): %v", ep.ID, err)
		return
	}

	s.mu.Lock()
	prev := s.activeClient
	s.activeClient = ep
	s.lastFocusSwitch = time.Now()
	s.mu.Unlock()

	if prev != nil && prev.ID != ep.ID {
		if oldPeer, ok := s.tcpSrv.Peer(prev.ID); ok {
			_ = oldPeer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{Active: false})
		}
	}

	// Send FocusSwitch before enabling UDP mouse stream so Mac warps and sets focus first.
	_ = peer.SendJSON(proto.PacketFocusSwitch, proto.FocusSwitchEvent{
		Active:     true,
		MasterEdge: masterEdge,
		EntryNormY: normY,
		ViaHotkey:  viaHotkey,
	})
	s.mouseUDP.SetTarget(udpAddr)
	s.hook.SetRemoteActive(true)
	tray.SetStatus("MK", fmt.Sprintf("MiniKVM Master (%s) — Focus: %s", s.lanIP, ep.Name))
	s.addLog("焦点切换至 %s (%s:%d, 边缘=%s, 快捷键=%v)", ep.Name, ep.Host, ep.UDPPort, masterEdge, viaHotkey)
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

func (s *masterState) lockAllDevices(lockWindowsToo bool, reason string) {
	s.mu.Lock()
	if time.Since(s.lastLockAt) < 2*time.Second {
		s.mu.Unlock()
		return
	}
	s.lastLockAt = time.Now()
	s.mu.Unlock()

	s.switchToWindows("", 0.5)
	s.tcpSrv.BroadcastJSON("", proto.PacketLockScreen, proto.LockScreenEvent{Reason: reason})
	s.addLog("已向所有在线 Mac 广播同步锁屏 (%s)", reason)

	if lockWindowsToo {
		input.LockWorkStation()
	}
}

func (s *masterState) GetStatus() webui.StatusResponse {
	s.mu.Lock()
	defer s.mu.Unlock()

	active := "windows"
	if s.activeClient != nil {
		active = s.activeClient.ID
	}
	clients := make([]webui.ClientView, 0, len(s.clients))
	for _, ep := range s.clients {
		_, online := s.tcpSrv.Peer(ep.ID)
		clients = append(clients, webui.ClientView{
			ID:     ep.ID,
			Name:   ep.Name,
			Host:   ep.Host,
			Slot:   ep.Slot,
			Edge:   ep.Edge,
			Online: online,
		})
	}
	logsCopy := append([]string(nil), s.logs...)
	return webui.StatusResponse{
		MasterIP:    s.lanIP,
		HTTPPort:    s.cfg.Network.HTTPPort,
		ActiveFocus: active,
		Clients:     clients,
		Settings:    s.settings,
		Logs:        logsCopy,
	}
}

func (s *masterState) AssignEdge(clientID, edge string) error {
	edge = strings.ToLower(strings.TrimSpace(edge))
	if edge != "left" && edge != "right" && edge != "none" {
		return fmt.Errorf("invalid edge %q", edge)
	}
	s.mu.Lock()
	var found bool
	for _, ep := range s.clients {
		if ep.ID == clientID {
			ep.Edge = edge
			found = true
		} else if edge != "none" && ep.Edge == edge {
			ep.Edge = "none"
		}
	}
	if !found {
		s.mu.Unlock()
		return fmt.Errorf("client %q not found", clientID)
	}
	s.savePersistedStateLocked()
	s.mu.Unlock()
	s.addLog("布局已更新：将 %s 设为 %s", clientID, edge)
	return nil
}

func (s *masterState) SwapEdges() {
	s.mu.Lock()
	for _, ep := range s.clients {
		switch strings.ToLower(ep.Edge) {
		case "left":
			ep.Edge = "right"
		case "right":
			ep.Edge = "left"
		}
	}
	s.savePersistedStateLocked()
	s.mu.Unlock()
	s.addLog("已对调左右屏幕位置")
}

func (s *masterState) UpdateSettings(sv webui.SettingsView) {
	if sv.SwitchDelayMs < 0 {
		sv.SwitchDelayMs = 0
	}
	s.mu.Lock()
	s.settings = sv
	s.savePersistedStateLocked()
	s.mu.Unlock()

	s.hook.SetSwitchDelayMs(sv.SwitchDelayMs)
	s.hook.SetCtrlAsCmd(sv.CtrlAsCmd)
	s.hook.SetKeyProbe(sv.KeyProbe)
	s.addLog("设置已更新：防误触=%dms, 滚轮反转=%v, Ctrl->Cmd=%v, 键码探测=%v",
		sv.SwitchDelayMs, sv.InvertScroll, sv.CtrlAsCmd, sv.KeyProbe)
}

func (s *masterState) FocusDevice(deviceID string) {
	if deviceID == "" || deviceID == "windows" {
		s.switchToWindows("", 0.5)
		return
	}
	s.mu.Lock()
	var target *config.ClientEndpoint
	for _, ep := range s.clients {
		if ep.ID == deviceID {
			target = ep
			break
		}
	}
	s.mu.Unlock()
	if target != nil {
		s.switchToClient(target, target.Edge, 0.5, true)
	}
}

func (s *masterState) LockAll() {
	s.lockAllDevices(true, "webui_or_tray")
}

func (s *masterState) ClearLogs() {
	s.mu.Lock()
	s.logs = nil
	s.mu.Unlock()
}
