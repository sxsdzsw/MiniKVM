package webui

import (
	"encoding/json"
	"net/http"
)

// ClientView describes a connected or saved Mac client for the Web Console.
type ClientView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Slot   int    `json:"slot"`
	Edge   string `json:"edge"` // "left", "right", "none"
	Online bool   `json:"online"`
}

// SettingsView exposes live-editable Master settings.
type SettingsView struct {
	SwitchDelayMs int  `json:"switch_delay_ms"`
	InvertScroll  bool `json:"invert_scroll"`
	CtrlAsCmd     bool `json:"ctrl_as_cmd"`
	KeyProbe      bool `json:"key_probe"`
}

// StatusResponse is returned by GET /api/status.
type StatusResponse struct {
	MasterIP    string       `json:"master_ip"`
	HTTPPort    int          `json:"http_port"`
	ActiveFocus string       `json:"active_focus"` // "windows" or client ID
	Clients     []ClientView `json:"clients"`
	Settings    SettingsView `json:"settings"`
	Logs        []string     `json:"logs"`
}

// Controller is implemented by cmd/master to serve the Web Console APIs.
type Controller interface {
	GetStatus() StatusResponse
	AssignEdge(clientID, edge string) error
	SwapEdges()
	UpdateSettings(s SettingsView)
	FocusDevice(deviceID string)
	LockAll()
}

// RegisterRoutes mounts the visual Web Console and JSON APIs on the given ServeMux.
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
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(ctrl.GetStatus())
	})

	mux.HandleFunc("/api/assign", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ClientID string `json:"client_id"`
			Edge     string `json:"edge"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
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
		var s SettingsView
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctrl.UpdateSettings(s)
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
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctrl.FocusDevice(req.DeviceID)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/lockall", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.LockAll()
		w.WriteHeader(http.StatusNoContent)
	})
}

const indexHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>MiniKVM 控制台</title>
<style>
  :root {
    --bg: #0f172a; --card: #1e293b; --border: #334155;
    --text: #f8fafc; --muted: #94a3b8; --accent: #38bdf8;
    --ok: #22c55e; --warn: #f59e0b; --danger: #ef4444;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    background: var(--bg); color: var(--text); padding: 24px;
  }
  .wrap { max-width: 980px; margin: 0 auto; }
  header {
    display: flex; justify-content: space-between; align-items: center;
    margin-bottom: 20px; flex-wrap: wrap; gap: 12px;
  }
  h1 { margin: 0; font-size: 22px; display: flex; align-items: center; gap: 10px; }
  .ip-badge {
    background: #0c4a6e; color: #bae6fd; padding: 6px 12px;
    border-radius: 8px; font-size: 14px; font-family: monospace;
  }
  .card {
    background: var(--card); border: 1px solid var(--border);
    border-radius: 12px; padding: 18px; margin-bottom: 18px;
  }
  .card h2 { margin: 0 0 14px; font-size: 16px; color: #e2e8f0; }
  .grid {
    display: grid; grid-template-columns: 1fr 1.2fr 1fr; gap: 14px; align-items: stretch;
  }
  .screen {
    border: 2px dashed var(--border); border-radius: 12px; padding: 16px;
    min-height: 130px; display: flex; flex-direction: column; justify-content: space-between;
    background: #0b1220; transition: border-color .2s;
  }
  .screen.master { border-style: solid; border-color: var(--accent); background: #0f2038; }
  .screen.active { border-style: solid; border-color: var(--ok); box-shadow: 0 0 0 2px rgba(34,197,94,.25); }
  .screen-label { font-size: 12px; color: var(--muted); text-transform: uppercase; letter-spacing: .5px; }
  .screen-name { font-size: 17px; font-weight: 600; margin: 6px 0; }
  .screen-meta { font-size: 12px; color: var(--muted); font-family: monospace; }
  .dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; }
  .dot.on { background: var(--ok); }
  .dot.off { background: #64748b; }
  .row { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
  button {
    background: #334155; color: var(--text); border: 1px solid #475569;
    padding: 7px 13px; border-radius: 8px; cursor: pointer; font-size: 13px;
  }
  button:hover { background: #475569; }
  button.primary { background: #0284c7; border-color: #0369a1; }
  button.primary:hover { background: #0369a1; }
  button.danger { background: #991b1b; border-color: #b91c1c; }
  button.danger:hover { background: #b91c1c; }
  .client-list { display: flex; flex-direction: column; gap: 10px; }
  .client-item {
    display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px;
    background: #0b1220; border: 1px solid var(--border); border-radius: 10px; padding: 12px 14px;
  }
  .settings-grid {
    display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 14px;
  }
  .setting-box {
    background: #0b1220; border: 1px solid var(--border); border-radius: 10px; padding: 12px;
  }
  .setting-box label { display: flex; justify-content: space-between; align-items: center; font-size: 13px; cursor: pointer; }
  .setting-box small { display: block; color: var(--muted); margin-top: 6px; font-size: 12px; }
  input[type=number] {
    width: 72px; background: #1e293b; color: var(--text); border: 1px solid var(--border);
    border-radius: 6px; padding: 4px 8px; font-size: 13px;
  }
  .logs {
    background: #020617; border: 1px solid var(--border); border-radius: 10px;
    padding: 12px; height: 220px; overflow-y: auto; font-family: ui-monospace, SFMono-Regular, monospace;
    font-size: 12px; line-height: 1.55; color: #cbd5e1; white-space: pre-wrap;
  }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <h1>MiniKVM 控制台</h1>
    <div class="row">
      <span class="ip-badge" id="masterIp">Master IP: 检测中...</span>
      <button onclick="swapEdges()">对调左右屏</button>
      <button class="danger" onclick="lockAll()">一键三机同步锁屏</button>
    </div>
  </header>

  <div class="card">
    <h2>桌面屏幕布局（鼠标碰边缘可双向无缝穿梭）</h2>
    <div class="grid">
      <div class="screen" id="slotLeft">
        <div class="screen-label">左侧屏幕 (Left)</div>
        <div class="screen-name" id="leftName">未分配</div>
        <div class="screen-meta" id="leftMeta">在下方将已连接的 Mac 设为左侧</div>
      </div>
      <div class="screen master" id="slotCenter">
        <div class="screen-label">主控端 (Windows 11)</div>
        <div class="screen-name">Windows Master</div>
        <div class="screen-meta" id="centerMeta">逃生舱: Ctrl+Alt+Shift+1 / 2 / 3</div>
      </div>
      <div class="screen" id="slotRight">
        <div class="screen-label">右侧屏幕 (Right)</div>
        <div class="screen-name" id="rightName">未分配</div>
        <div class="screen-meta" id="rightMeta">在下方将已连接的 Mac 设为右侧</div>
      </div>
    </div>
  </div>

  <div class="card">
    <h2>已连接的 Mac 客户端</h2>
    <div class="client-list" id="clientList">
      <div class="screen-meta">暂无 Mac 连接，请在 Mac 上运行 minikvm-client 并输入上方 Master IP。</div>
    </div>
  </div>

  <div class="card">
    <h2>切换、滚轮与罗技 MX Keys 设置</h2>
    <div class="settings-grid">
      <div class="setting-box">
        <label>
          <span>边缘防误触延迟 (ms)</span>
          <input type="number" id="switchDelay" min="0" max="1000" step="20" onchange="saveSettings()" />
        </label>
        <small>推荐 80~150ms，设为 0 则碰边立即切换</small>
      </div>
      <div class="setting-box">
        <label>
          <span>反转 Mac 滚轮方向</span>
          <input type="checkbox" id="invertScroll" onchange="saveSettings()" />
        </label>
        <small>解决 Windows 滚轮在 macOS 自然滚动下反向的问题</small>
      </div>
      <div class="setting-box">
        <label>
          <span>Ctrl 映射为 Command</span>
          <input type="checkbox" id="ctrlAsCmd" onchange="saveSettings()" />
        </label>
        <small>关闭时按 MX Keys 默认：Left Alt → Cmd，Win → Option</small>
      </div>
      <div class="setting-box">
        <label>
          <span>MX Keys 按键探测日志</span>
          <input type="checkbox" id="keyProbe" onchange="saveSettings()" />
        </label>
        <small>开启后按下键盘顶部功能键，下方日志会打印真实键码</small>
      </div>
    </div>
  </div>

  <div class="card">
    <h2>实时运行日志</h2>
    <div class="logs" id="logs">加载中...</div>
  </div>
</div>

<script>
let settingsLoaded = false;

async function fetchStatus() {
  try {
    const res = await fetch('/api/status');
    const data = await res.json();
    render(data);
  } catch (e) {}
}

function render(d) {
  document.getElementById('masterIp').textContent = 'Master IP: ' + d.master_ip + '  (Mac 填此 IP)';

  const left = d.clients.find(c => c.edge === 'left');
  const right = d.clients.find(c => c.edge === 'right');

  updateSlot('slotLeft', 'leftName', 'leftMeta', left, d.active_focus);
  updateSlot('slotRight', 'rightName', 'rightMeta', right, d.active_focus);
  document.getElementById('slotCenter').classList.toggle('active', d.active_focus === 'windows');

  const list = document.getElementById('clientList');
  if (!d.clients.length) {
    list.innerHTML = '<div class="screen-meta">暂无 Mac 连接，请在 Mac 上运行 minikvm-client 并输入上方 Master IP。</div>';
  } else {
    list.innerHTML = d.clients.map(c => {
      const dot = c.online ? '<span class="dot on"></span>在线' : '<span class="dot off"></span>离线';
      const edgeText = c.edge === 'left' ? '左侧' : (c.edge === 'right' ? '右侧' : '仅热键');
      return '<div class="client-item">' +
        '<div><strong>' + esc(c.name) + '</strong> <span class="screen-meta">(' + esc(c.host) + ' · 热键 Slot ' + c.slot + ' · ' + edgeText + ' · ' + dot + ')</span></div>' +
        '<div class="row">' +
          '<button class="' + (c.edge==='left'?'primary':'') + '" onclick="assignEdge(\'' + esc(c.id) + '\',\'left\')">放左侧</button>' +
          '<button class="' + (c.edge==='right'?'primary':'') + '" onclick="assignEdge(\'' + esc(c.id) + '\',\'right\')">放右侧</button>' +
          '<button onclick="assignEdge(\'' + esc(c.id) + '\',\'none\')">仅热键</button>' +
          '<button onclick="focusDevice(\'' + esc(c.id) + '\')">切过去测试</button>' +
        '</div></div>';
    }).join('');
  }

  if (!settingsLoaded) {
    document.getElementById('switchDelay').value = d.settings.switch_delay_ms;
    document.getElementById('invertScroll').checked = d.settings.invert_scroll;
    document.getElementById('ctrlAsCmd').checked = d.settings.ctrl_as_cmd;
    document.getElementById('keyProbe').checked = d.settings.key_probe;
    settingsLoaded = true;
  }

  const logBox = document.getElementById('logs');
  const atBottom = logBox.scrollHeight - logBox.scrollTop - logBox.clientHeight < 40;
  logBox.textContent = (d.logs || []).join('\n');
  if (atBottom) logBox.scrollTop = logBox.scrollHeight;
}

function updateSlot(boxId, nameId, metaId, c, activeFocus) {
  const box = document.getElementById(boxId);
  if (!c) {
    box.classList.remove('active');
    document.getElementById(nameId).textContent = '未分配';
    document.getElementById(metaId).textContent = '等待连接或在下方指定';
    return;
  }
  box.classList.toggle('active', activeFocus === c.id);
  document.getElementById(nameId).textContent = c.name + (c.online ? '' : ' (离线)');
  document.getElementById(metaId).textContent = c.host + ' · 热键 Ctrl+Alt+Shift+' + c.slot;
}

async function assignEdge(id, edge) {
  await fetch('/api/assign', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({client_id: id, edge}) });
  fetchStatus();
}

async function swapEdges() {
  await fetch('/api/swap', { method: 'POST' });
  fetchStatus();
}

async function focusDevice(id) {
  await fetch('/api/focus', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({device_id: id}) });
  fetchStatus();
}

async function lockAll() {
  await fetch('/api/lockall', { method: 'POST' });
}

async function saveSettings() {
  const payload = {
    switch_delay_ms: parseInt(document.getElementById('switchDelay').value || '0', 10),
    invert_scroll: document.getElementById('invertScroll').checked,
    ctrl_as_cmd: document.getElementById('ctrlAsCmd').checked,
    key_probe: document.getElementById('keyProbe').checked
  };
  await fetch('/api/settings', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(payload) });
}

function esc(s) {
  return String(s).replace(/[&<>"']/g, m => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[m]));
}

fetchStatus();
setInterval(fetchStatus, 1000);
</script>
</body>
</html>
`
