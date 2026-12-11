package webui

import (
	"encoding/json"
	"net/http"
)

type ClientView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Slot   int    `json:"slot"`
	Edge   string `json:"edge"` // "left", "right", "none"
	Online bool   `json:"online"`
}

type SettingsView struct {
	SwitchDelayMs int  `json:"switch_delay_ms"`
	InvertScroll  bool `json:"invert_scroll"`
	CtrlAsCmd     bool `json:"ctrl_as_cmd"`
	KeyProbe      bool `json:"key_probe"`
}

type StatusResponse struct {
	MasterIP    string       `json:"master_ip"`
	HTTPPort    int          `json:"http_port"`
	ActiveFocus string       `json:"active_focus"` // "windows" or client ID
	Clients     []ClientView `json:"clients"`
	Settings    SettingsView `json:"settings"`
	Logs        []string     `json:"logs"`
}

type Controller interface {
	GetStatus() StatusResponse
	AssignEdge(clientID, edge string) error
	SwapEdges()
	UpdateSettings(s SettingsView)
	FocusDevice(deviceID string)
	LockAll()
	ClearLogs()
}

// RegisterRoutes attaches the Deskflow-style desktop UI and REST API to an existing HTTP mux.
func RegisterRoutes(mux *http.ServeMux, ctrl Controller) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexHTML))
	})

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/layout", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ClientID string `json:"client_id"`
			Edge     string `json:"edge"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := ctrl.AssignEdge(req.ClientID, req.Edge); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/swap", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.SwapEdges()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req SettingsView
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		ctrl.UpdateSettings(req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/focus", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			DeviceID string `json:"device_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		ctrl.FocusDevice(req.DeviceID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/lock-all", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.LockAll()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/clear-logs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.ClearLogs()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})
}

const indexHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>MiniKVM</title>
<style>
  :root {
    --bg: #1c1e24;
    --panel: #252830;
    --panel-alt: #2d313b;
    --border: #3a3f4b;
    --text: #e6e9ef;
    --muted: #9aa3b2;
    --accent: #3b82f6;
    --accent-soft: rgba(59,130,246,.16);
    --green: #22c55e;
    --red: #ef4444;
    --amber: #f59e0b;
  }
  * { box-sizing: border-box; user-select: none; }
  html, body {
    margin: 0; padding: 0; height: 100%; overflow: hidden;
    font-family: "Segoe UI", -apple-system, BlinkMacSystemFont, "Microsoft YaHei", sans-serif;
    background: var(--bg); color: var(--text); font-size: 13px;
  }
  .app { display: flex; flex-direction: column; height: 100vh; }

  /* Top Deskflow-style Toolbar */
  .topbar {
    display: flex; align-items: center; justify-content: space-between;
    padding: 10px 16px; background: var(--panel); border-bottom: 1px solid var(--border);
  }
  .brand { display: flex; align-items: center; gap: 10px; }
  .brand-logo {
    width: 28px; height: 28px; border-radius: 7px; background: linear-gradient(135deg,#2563eb,#0ea5e9);
    display: grid; place-items: center; font-weight: 800; font-size: 13px; color: #fff;
  }
  .brand-title { font-weight: 700; font-size: 15px; letter-spacing: .2px; }
  .role-badge {
    font-size: 11px; padding: 2px 8px; border-radius: 999px;
    background: rgba(34,197,94,.15); color: #86efac; border: 1px solid rgba(34,197,94,.35);
  }
  .ip-chip {
    display: inline-flex; align-items: center; gap: 6px; padding: 4px 10px;
    background: var(--bg); border: 1px solid var(--border); border-radius: 6px;
    font-family: ui-monospace, Consolas, monospace; font-size: 12px; cursor: pointer;
  }
  .ip-chip:hover { border-color: var(--accent); }
  .top-actions { display: flex; align-items: center; gap: 8px; }

  /* Tabs */
  .tabs {
    display: flex; gap: 2px; padding: 0 16px; background: var(--panel);
    border-bottom: 1px solid var(--border);
  }
  .tab {
    padding: 8px 16px; cursor: pointer; color: var(--muted); font-weight: 500;
    border-bottom: 2px solid transparent; transition: .15s;
  }
  .tab:hover { color: var(--text); }
  .tab.active { color: #93c5fd; border-bottom-color: var(--accent); }

  /* Main workspace */
  .workspace { flex: 1; overflow-y: auto; padding: 14px 16px; display: flex; flex-direction: column; gap: 12px; }
  .pane { display: none; flex-direction: column; gap: 12px; }
  .pane.active { display: flex; }

  .card {
    background: var(--panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px;
  }
  .card-head {
    display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px;
  }
  .card-title { font-weight: 600; font-size: 13px; color: var(--text); }
  .hint { color: var(--muted); font-size: 12px; }

  /* Deskflow Screen Grid */
  .grid-stage {
    background: radial-gradient(circle, rgba(255,255,255,.06) 1px, transparent 1px);
    background-size: 18px 18px;
    background-color: #16181d;
    border: 1px solid var(--border); border-radius: 10px;
    padding: 18px 16px;
    display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 14px; align-items: stretch;
  }
  .drop-slot {
    min-height: 152px; border-radius: 10px; border: 2px dashed #3a4050;
    display: flex; flex-direction: column; align-items: center; justify-content: center;
    padding: 12px; text-align: center; transition: .15s; position: relative;
  }
  .drop-slot.drag-over { border-color: var(--accent); background: var(--accent-soft); }
  .drop-slot.occupied { border-style: solid; border-color: var(--border); background: var(--panel); }
  .drop-slot.center-slot {
    border-style: solid; border-color: #2563eb; background: linear-gradient(180deg,#1e293b,#1b2333);
  }
  .drop-slot.focused {
    border-color: var(--green) !important;
    box-shadow: 0 0 0 2px rgba(34,197,94,.28);
  }
  .slot-tag {
    position: absolute; top: 8px; left: 10px; font-size: 11px; color: var(--muted);
  }
  .monitor-svg { width: 52px; height: 42px; margin-bottom: 6px; }
  .dev-name { font-weight: 700; font-size: 14px; margin-bottom: 2px; }
  .dev-ip { font-family: ui-monospace, Consolas, monospace; font-size: 11px; color: var(--muted); }
  .status-line { display: flex; align-items: center; gap: 5px; font-size: 11px; margin-top: 6px; }
  .dot { width: 8px; height: 8px; border-radius: 50%; display: inline-block; }
  .dot.on { background: var(--green); }
  .dot.off { background: #64748b; }
  .tile-draggable { cursor: grab; width: 100%; display: flex; flex-direction: column; align-items: center; }
  .tile-draggable:active { cursor: grabbing; }

  /* Unassigned / Connected Devices Bar */
  .tray-bar {
    display: flex; flex-wrap: wrap; align-items: center; gap: 8px;
    padding: 10px 12px; background: #181a20; border: 1px dashed var(--border); border-radius: 8px;
    min-height: 48px;
  }
  .tray-bar.drag-over { border-color: var(--accent); background: var(--accent-soft); }
  .client-chip {
    display: inline-flex; align-items: center; gap: 8px; padding: 6px 10px;
    background: var(--panel-alt); border: 1px solid var(--border); border-radius: 8px;
    cursor: grab;
  }
  .client-chip:hover { border-color: var(--accent); }

  /* Buttons */
  .btn {
    border: 1px solid var(--border); background: var(--panel-alt); color: var(--text);
    padding: 5px 11px; border-radius: 6px; font-size: 12px; cursor: pointer; font-weight: 500;
  }
  .btn:hover { background: #363b47; border-color: #525969; }
  .btn.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
  .btn.primary:hover { background: #2563eb; }
  .btn.danger { background: rgba(239,68,68,.15); border-color: rgba(239,68,68,.45); color: #fca5a5; }
  .btn.danger:hover { background: rgba(239,68,68,.28); }
  .btn.sm { padding: 3px 8px; font-size: 11px; }

  /* Settings Grid */
  .setting-row {
    display: flex; align-items: center; justify-content: space-between;
    padding: 10px 0; border-bottom: 1px solid rgba(255,255,255,.06);
  }
  .setting-row:last-child { border-bottom: none; }
  .setting-desc { font-size: 11px; color: var(--muted); margin-top: 2px; }
  input[type=number] {
    width: 78px; background: var(--bg); color: var(--text);
    border: 1px solid var(--border); border-radius: 6px; padding: 5px 8px; text-align: right;
  }
  input[type=checkbox] { width: 16px; height: 16px; accent-color: var(--accent); cursor: pointer; }

  .shortcut-grid {
    display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-top: 6px;
  }
  .sc-item {
    display: flex; justify-content: space-between; align-items: center;
    padding: 7px 10px; background: var(--bg); border: 1px solid var(--border); border-radius: 6px;
    font-size: 12px;
  }
  kbd {
    background: var(--panel-alt); border: 1px solid #4b5263; border-radius: 4px;
    padding: 1px 6px; font-family: ui-monospace, Consolas, monospace; font-size: 11px;
  }

  /* Deskflow-style Collapsible Log Drawer */
  .log-drawer {
    background: #14161b; border-top: 1px solid var(--border);
    display: flex; flex-direction: column;
  }
  .log-bar {
    display: flex; align-items: center; justify-content: space-between;
    padding: 7px 14px; background: var(--panel); cursor: pointer;
    border-bottom: 1px solid var(--border);
  }
  .log-body {
    height: 145px; overflow-y: auto; padding: 8px 14px;
    font-family: ui-monospace, Consolas, monospace; font-size: 11.5px; line-height: 1.55;
    color: #cbd5e1; user-select: text;
  }
  .log-drawer.collapsed .log-body { display: none; }
  .log-line { white-space: pre-wrap; word-break: break-all; }
  .log-line.ok { color: #86efac; }
  .log-line.focus { color: #93c5fd; }
  .log-line.warn { color: #fcd34d; }

  /* Status Footer */
  .statusbar {
    display: flex; align-items: center; justify-content: space-between;
    padding: 5px 14px; background: #15171c; border-top: 1px solid var(--border);
    font-size: 11px; color: var(--muted);
  }
  .toast {
    position: fixed; right: 16px; bottom: 38px; background: #1e293b; color: #e2e8f0;
    border: 1px solid var(--accent); padding: 7px 14px; border-radius: 8px;
    font-size: 12px; opacity: 0; pointer-events: none; transition: .2s;
  }
  .toast.show { opacity: 1; }
</style>
</head>
<body>
<div class="app">
  <!-- Top Bar -->
  <div class="topbar">
    <div class="brand">
      <div class="brand-logo">MK</div>
      <div>
        <div style="display:flex;align-items:center;gap:8px;">
          <span class="brand-title">MiniKVM</span>
          <span class="role-badge">服务端 (Windows Master)</span>
        </div>
      </div>
      <div class="ip-chip" onclick="copyIP()" title="点击复制本机 IP 给 Mac 客户端使用">
        <span>本机 IP:</span>
        <strong id="masterIP">-</strong>
        <span style="color:#60a5fa;">复制</span>
      </div>
    </div>
    <div class="top-actions">
      <button class="btn" onclick="swapEdges()">⇄ 对调左右屏</button>
      <button class="btn danger" onclick="lockAll()">🔒 三机同步锁屏</button>
    </div>
  </div>

  <!-- Tabs -->
  <div class="tabs">
    <div class="tab active" id="tab-layout" onclick="switchTab('layout')">屏幕布局与连接</div>
    <div class="tab" id="tab-settings" onclick="switchTab('settings')">偏好设置与快捷键</div>
  </div>

  <!-- Main Workspace -->
  <div class="workspace">
    <!-- Pane 1: Deskflow-style Screen Arrangement -->
    <div class="pane active" id="pane-layout">
      <div class="card">
        <div class="card-head">
          <div>
            <div class="card-title">屏幕相对位置（支持鼠标拖拽摆放，点击屏幕可立即切焦点）</div>
            <div class="hint">将已连接的 Mac 拖放到 Windows 左侧或右侧，光标滑过边缘即可无缝穿梭</div>
          </div>
          <span class="hint" id="focusBadge">当前焦点：Windows</span>
        </div>

        <div class="grid-stage">
          <div class="drop-slot" id="slot-left" ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,'left')">
            <span class="slot-tag">左侧屏幕</span>
            <div class="hint">将 Mac 拖放到此处</div>
          </div>

          <div class="drop-slot center-slot" id="slot-center" onclick="focusDev('windows')" style="cursor:pointer;">
            <span class="slot-tag">中间主屏</span>
            <svg class="monitor-svg" viewBox="0 0 64 52" fill="none">
              <rect x="4" y="4" width="56" height="36" rx="4" fill="#1e3a8a" stroke="#60a5fa" stroke-width="2.5"/>
              <path d="M24 40 L20 48 H44 L40 40" fill="#3b82f6"/>
            </svg>
            <div class="dev-name">Windows (本机)</div>
            <div class="dev-ip" id="centerIP">-</div>
            <div class="status-line"><span class="dot on"></span><span>主控运行中</span></div>
          </div>

          <div class="drop-slot" id="slot-right" ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,'right')">
            <span class="slot-tag">右侧屏幕</span>
            <div class="hint">将 Mac 拖放到此处</div>
          </div>
        </div>

        <div style="margin-top:12px;">
          <div class="hint" style="margin-bottom:6px;">已发现的 Mac 设备（拖到上方左/右框，或拖回此处取消边缘绑定）：</div>
          <div class="tray-bar" id="clientTray" ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,'none')">
            <span class="hint">等待 Mac 客户端连接（在 Mac 端填入本机 IP 即可自动上线）...</span>
          </div>
        </div>
      </div>
    </div>

    <!-- Pane 2: Settings -->
    <div class="pane" id="pane-settings">
      <div class="card">
        <div class="card-head">
          <div class="card-title">边缘切换与外设映射</div>
          <button class="btn primary" onclick="saveSettings()">保存设置</button>
        </div>

        <div class="setting-row">
          <div>
            <div>边缘防误触延迟 (ms)</div>
            <div class="setting-desc">0ms = 像双屏一样瞬间滑过；若容易误触可设为 80~150ms（上下 24px 角落已自动保护）</div>
          </div>
          <div style="display:flex;align-items:center;gap:6px;">
            <button class="btn sm" onclick="setDelayPreset(0)">0ms</button>
            <button class="btn sm" onclick="setDelayPreset(80)">80ms</button>
            <button class="btn sm" onclick="setDelayPreset(150)">150ms</button>
            <input id="switchDelay" type="number" min="0" max="1000" step="10" value="0" />
          </div>
        </div>

        <div class="setting-row">
          <div>
            <div>滚轮方向反转 (Win → Mac 自然滚动)</div>
            <div class="setting-desc">保持 Windows 与 macOS 滚轮方向体感一致</div>
          </div>
          <input id="invertScroll" type="checkbox" checked />
        </div>

        <div class="setting-row">
          <div>
            <div>Ctrl 映射为 Mac Command (MX Keys 适配)</div>
            <div class="setting-desc">开启后在 Mac 上按 Ctrl+C / Ctrl+V 等同于 Cmd+C / Cmd+V</div>
          </div>
          <input id="ctrlAsCmd" type="checkbox" />
        </div>

        <div class="setting-row">
          <div>
            <div>启用按键探测日志</div>
            <div class="setting-desc">调试罗技 MX Keys 顶部特殊功能键码时可临时开启</div>
          </div>
          <input id="keyProbe" type="checkbox" />
        </div>
      </div>

      <div class="card">
        <div class="card-title" style="margin-bottom:6px;">快捷键与逃生舱</div>
        <div class="shortcut-grid">
          <div class="sc-item"><span>强制切回 Windows</span><kbd>Ctrl + Alt + Shift + 1</kbd></div>
          <div class="sc-item"><span>切换至 Mac 1</span><kbd>Ctrl + Alt + Shift + 2</kbd></div>
          <div class="sc-item"><span>切换至 Mac 2</span><kbd>Ctrl + Alt + Shift + 3</kbd></div>
          <div class="sc-item"><span>三机同步锁屏</span><kbd>Win + L / 锁屏键</kbd></div>
          <div class="sc-item"><span>Mac 区域截图</span><kbd>Win + Shift + S</kbd></div>
          <div class="sc-item"><span>Mac 调度中心</span><kbd>Win + Tab</kbd></div>
        </div>
      </div>
    </div>
  </div>

  <!-- Deskflow-style Collapsible Log Drawer -->
  <div class="log-drawer" id="logDrawer">
    <div class="log-bar" onclick="toggleLog()">
      <div style="display:flex;align-items:center;gap:8px;">
        <span id="logArrow">▼</span>
        <strong>运行日志</strong>
        <span class="hint" id="logCount">(0)</span>
      </div>
      <div style="display:flex;gap:6px;" onclick="event.stopPropagation()">
        <button class="btn sm" onclick="copyLogs()">复制日志</button>
        <button class="btn sm" onclick="clearLogs()">清空</button>
      </div>
    </div>
    <div class="log-body" id="logBox"></div>
  </div>

  <!-- Bottom Status Bar -->
  <div class="statusbar">
    <span id="statusSummary">MiniKVM 就绪 · 端口 TCP 24800 / UDP 24801 / HTTP 24802</span>
    <span>关闭窗口后程序仍在右下角托盘运行</span>
  </div>
</div>

<div class="toast" id="toast"></div>

<script>
let settingsLoaded = false;
let lastStatus = null;
let draggingClientId = null;

function showToast(msg) {
  const t = document.getElementById('toast');
  t.textContent = msg;
  t.classList.add('show');
  setTimeout(() => t.classList.remove('show'), 2000);
}

function switchTab(name) {
  document.querySelectorAll('.tab').forEach(el => el.classList.remove('active'));
  document.querySelectorAll('.pane').forEach(el => el.classList.remove('active'));
  document.getElementById('tab-' + name).classList.add('active');
  document.getElementById('pane-' + name).classList.add('active');
}

function toggleLog() {
  const d = document.getElementById('logDrawer');
  d.classList.toggle('collapsed');
  document.getElementById('logArrow').textContent = d.classList.contains('collapsed') ? '▶' : '▼';
}

function setDelayPreset(v) {
  document.getElementById('switchDelay').value = v;
}

function copyIP() {
  if (!lastStatus) return;
  navigator.clipboard.writeText(lastStatus.master_ip).then(() => showToast('已复制 IP: ' + lastStatus.master_ip));
}

function copyLogs() {
  if (!lastStatus || !lastStatus.logs) return;
  navigator.clipboard.writeText(lastStatus.logs.join('\n')).then(() => showToast('已复制运行日志'));
}

async function clearLogs() {
  await fetch('/api/clear-logs', { method: 'POST' });
  refresh();
}

async function assignEdge(id, edge) {
  await fetch('/api/layout', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ client_id: id, edge })
  });
  showToast('屏幕布局已更新');
  refresh();
}

async function swapEdges() {
  await fetch('/api/swap', { method: 'POST' });
  showToast('已对调左右屏幕');
  refresh();
}

async function focusDev(id) {
  await fetch('/api/focus', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ device_id: id })
  });
  refresh();
}

async function lockAll() {
  await fetch('/api/lock-all', { method: 'POST' });
}

async function saveSettings() {
  const payload = {
    switch_delay_ms: parseInt(document.getElementById('switchDelay').value || '0', 10),
    invert_scroll: document.getElementById('invertScroll').checked,
    ctrl_as_cmd: document.getElementById('ctrlAsCmd').checked,
    key_probe: document.getElementById('keyProbe').checked
  };
  await fetch('/api/settings', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  showToast('设置已保存并立即生效');
  refresh();
}

function onDragStart(ev, clientId) {
  draggingClientId = clientId;
  ev.dataTransfer.setData('text/plain', clientId);
}
function onDragOver(ev) {
  ev.preventDefault();
  ev.currentTarget.classList.add('drag-over');
}
function onDragLeave(ev) {
  ev.currentTarget.classList.remove('drag-over');
}
function onDrop(ev, edge) {
  ev.preventDefault();
  ev.currentTarget.classList.remove('drag-over');
  const id = ev.dataTransfer.getData('text/plain') || draggingClientId;
  draggingClientId = null;
  if (id) assignEdge(id, edge);
}

function monitorSVG(online) {
  const fill = online ? '#1e293b' : '#181a20';
  const stroke = online ? '#38bdf8' : '#475569';
  return '<svg class="monitor-svg" viewBox="0 0 64 52" fill="none">' +
    '<rect x="4" y="4" width="56" height="36" rx="4" fill="' + fill + '" stroke="' + stroke + '" stroke-width="2.5"/>' +
    '<path d="M24 40 L20 48 H44 L40 40" fill="' + stroke + '"/>' +
    '</svg>';
}

function renderSlot(slotEl, label, client, activeFocus) {
  slotEl.className = 'drop-slot' + (client ? ' occupied' : '') + (client && activeFocus === client.id ? ' focused' : '');
  if (!client) {
    slotEl.innerHTML = '<span class="slot-tag">' + label + '</span><div class="hint">将 Mac 拖放到此处</div>';
    return;
  }
  const st = client.online ? '<span class="dot on"></span><span>在线</span>' : '<span class="dot off"></span><span>离线</span>';
  slotEl.innerHTML =
    '<span class="slot-tag">' + label + '</span>' +
    '<div class="tile-draggable" draggable="true" ondragstart="onDragStart(event,\'' + client.id + '\')" onclick="focusDev(\'' + client.id + '\')">' +
      monitorSVG(client.online) +
      '<div class="dev-name">' + client.name + '</div>' +
      '<div class="dev-ip">' + client.host + '</div>' +
      '<div class="status-line">' + st + ' · Slot ' + client.slot + '</div>' +
    '</div>';
}

function render(s) {
  lastStatus = s;
  document.getElementById('masterIP').textContent = s.master_ip;
  document.getElementById('centerIP').textContent = s.master_ip;
  document.getElementById('focusBadge').textContent = '当前焦点：' + (s.active_focus === 'windows' ? 'Windows (本机)' : s.active_focus);

  const center = document.getElementById('slot-center');
  center.classList.toggle('focused', s.active_focus === 'windows');

  const leftC = (s.clients || []).find(c => c.edge === 'left');
  const rightC = (s.clients || []).find(c => c.edge === 'right');
  renderSlot(document.getElementById('slot-left'), '左侧屏幕', leftC, s.active_focus);
  renderSlot(document.getElementById('slot-right'), '右侧屏幕', rightC, s.active_focus);

  const tray = document.getElementById('clientTray');
  const list = s.clients || [];
  if (list.length === 0) {
    tray.innerHTML = '<span class="hint">等待 Mac 客户端连接（在 Mac 端填入 ' + s.master_ip + ' 即可自动上线）...</span>';
  } else {
    tray.innerHTML = list.map(c => {
      const edgeText = c.edge === 'left' ? '在左侧' : (c.edge === 'right' ? '在右侧' : '未分配');
      return '<div class="client-chip" draggable="true" ondragstart="onDragStart(event,\'' + c.id + '\')">' +
        '<span class="dot ' + (c.online ? 'on' : 'off') + '"></span>' +
        '<strong>' + c.name + '</strong>' +
        '<span class="hint">(' + edgeText + ')</span>' +
        '<button class="btn sm" onclick="assignEdge(\'' + c.id + '\',\'left\')">放左侧</button>' +
        '<button class="btn sm" onclick="assignEdge(\'' + c.id + '\',\'right\')">放右侧</button>' +
      '</div>';
    }).join('');
  }

  if (!settingsLoaded && s.settings) {
    document.getElementById('switchDelay').value = s.settings.switch_delay_ms;
    document.getElementById('invertScroll').checked = !!s.settings.invert_scroll;
    document.getElementById('ctrlAsCmd').checked = !!s.settings.ctrl_as_cmd;
    document.getElementById('keyProbe').checked = !!s.settings.key_probe;
    settingsLoaded = true;
  }

  const logs = s.logs || [];
  document.getElementById('logCount').textContent = '(' + logs.length + ' 条)';
  const lb = document.getElementById('logBox');
  const atBottom = lb.scrollHeight - lb.scrollTop - lb.clientHeight < 30;
  lb.innerHTML = logs.map(line => {
    let cls = 'log-line';
    if (line.includes('已重新连接') || line.includes('已自动注册') || line.includes('已启动')) cls += ' ok';
    else if (line.includes('焦点切换') || line.includes('焦点切回')) cls += ' focus';
    else if (line.includes('断开') || line.includes('失败') || line.includes('错误')) cls += ' warn';
    return '<div class="' + cls + '">' + line.replace(/</g, '&lt;') + '</div>';
  }).join('');
  if (atBottom) lb.scrollTop = lb.scrollHeight;

  const onlineCnt = list.filter(c => c.online).length;
  document.getElementById('statusSummary').textContent =
    '在线 Mac: ' + onlineCnt + '/' + list.length + ' · 边缘延迟: ' + (s.settings ? s.settings.switch_delay_ms : 0) + 'ms · TCP 24800 / UDP 24801';
}

async function refresh() {
  try {
    const r = await fetch('/api/status');
    if (r.ok) render(await r.json());
  } catch (_) {}
}
refresh();
setInterval(refresh, 1000);
</script>
</body>
</html>
`
