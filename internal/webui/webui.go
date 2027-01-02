package webui

import (
	"encoding/json"
	"net/http"

	"minikvm/internal/unlock"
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
	SwitchDelayMs     int    `json:"switch_delay_ms"`
	InvertScroll      bool   `json:"invert_scroll"`
	CtrlAsCmd         bool   `json:"ctrl_as_cmd"`
	ClipboardEnabled  bool   `json:"clipboard_enabled"`
	ClipboardMaxMB    int    `json:"clipboard_max_mb"`
	DragDropEnabled   bool   `json:"drag_drop_enabled"`
	DragDropMaxMB     int    `json:"drag_drop_max_mb"`
	DragDropMode      string `json:"drag_drop_mode"`
	AutoUnlockEnabled bool   `json:"auto_unlock_enabled"`
	SyncUnlockPeers   bool   `json:"sync_unlock_peers"`
}

type StatusResponse struct {
	Version         string        `json:"version"`
	AppOS           string        `json:"app_os"` // "windows" or "darwin"
	ComputerName    string        `json:"computer_name"`
	Mode            string        `json:"mode"` // "server" or "client"
	Running         bool          `json:"running"`
	StatusText      string        `json:"status_text"`
	MasterIP        string        `json:"master_ip"`
	TargetServerIP  string        `json:"target_server_ip"`
	AccessibilityOK bool          `json:"accessibility_ok"`
	HTTPPort        int           `json:"http_port"`
	ActiveFocus     string        `json:"active_focus"` // "windows" or client ID
	Clients         []ClientView  `json:"clients"`
	Settings        SettingsView  `json:"settings"`
	Unlock          unlock.Status `json:"unlock"`
	Logs            []string      `json:"logs"`
}

type Controller interface {
	GetStatus() StatusResponse
	SetComputerName(name string) error
	SetMode(mode string) error
	SetTargetServerIP(ip string) error
	StartService() error
	StopService() error
	AssignEdge(clientID, edge string) error
	SwapEdges()
	ResetLayout()
	UpdateSettings(s SettingsView)
	SaveUnlockCredential(secret string) error
	ClearUnlockCredential() error
	InstallUnlockService() error
	UninstallUnlockService() error
	FocusDevice(deviceID string)
	LockAll()
	ClearLogs()
	RequestQuit()
}

// RegisterRoutes attaches the Deskflow-style unified desktop UI and REST API.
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
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/name", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := ctrl.SetComputerName(req.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := ctrl.SetMode(req.Mode); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/target-ip", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			IP string `json:"ip"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := ctrl.SetTargetServerIP(req.IP); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := ctrl.StartService(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := ctrl.StopService(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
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
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/swap", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.SwapEdges()
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/reset-layout", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctrl.ResetLayout()
		writeJSON(w, ctrl.GetStatus())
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
		writeJSON(w, ctrl.GetStatus())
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
		writeJSON(w, ctrl.GetStatus())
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
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		go ctrl.RequestQuit()
	})

	mux.HandleFunc("/api/unlock/credential", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				Secret string `json:"secret"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if err := ctrl.SaveUnlockCredential(req.Secret); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, ctrl.GetStatus())
		case http.MethodDelete:
			if err := ctrl.ClearUnlockCredential(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, ctrl.GetStatus())
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/unlock/service/install", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := ctrl.InstallUnlockService(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})

	mux.HandleFunc("/api/unlock/service/uninstall", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := ctrl.UninstallUnlockService(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, ctrl.GetStatus())
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

const indexHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>MiniKVM</title>
<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'%3E%3Cdefs%3E%3ClinearGradient id='g' x1='0' y1='1' x2='1' y2='0'%3E%3Cstop offset='0%25' stop-color='%2308245c'/%3E%3Cstop offset='55%25' stop-color='%230077b6'/%3E%3Cstop offset='100%25' stop-color='%230dd9ff'/%3E%3C/linearGradient%3E%3C/defs%3E%3Crect x='2' y='2' width='60' height='60' rx='14' fill='url(%23g)'/%3E%3Crect x='9' y='21' width='20' height='16' rx='2.5' fill='%23fff' fill-opacity='.25' stroke='%23fff' stroke-width='2'/%3E%3Crect x='35' y='21' width='20' height='16' rx='2.5' fill='%23fff' fill-opacity='.25' stroke='%23fff' stroke-width='2'/%3E%3Cpath d='M16 42h6M42 42h6' stroke='%23fff' stroke-width='2.2' stroke-linecap='round'/%3E%3Cpath d='M21 30 Q32 23 42 28' fill='none' stroke='%23b8f7ff' stroke-width='2.4' stroke-linecap='round'/%3E%3Cpolygon points='41,25 41,37 44.5,34 47,38 49,37 46.5,33 50.5,33' fill='%23fff'/%3E%3C/svg%3E" />
<style>
  :root {
    --win-bg: #ececec;
    --card-bg: #e5e5e7;
    --surface: #ffffff;
    --border: #cdcfd4;
    --border-light: #dfe1e6;
    --text: #1d1d1f;
    --muted: #6e6e73;
    --blue: #007aff;
    --blue-hover: #0066d6;
    --green: #28a745;
    --red: #dc3545;
  }
  * { box-sizing: border-box; user-select: none; }
  html, body {
    margin: 0; padding: 0; height: 100%; overflow: hidden;
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", "Microsoft YaHei", sans-serif;
    background: var(--win-bg); color: var(--text); font-size: 13px;
    -webkit-font-smoothing: antialiased;
  }
  .app { display: flex; flex-direction: column; height: 100vh; }

  /* Header strip (Deskflow main window top) */
  .header {
    display: flex; align-items: center; justify-content: space-between;
    padding: 14px 18px 10px;
  }
  .name-box { display: flex; align-items: center; gap: 8px; font-size: 13.5px; }
  .name-val { font-weight: 600; color: var(--text); }
  .icon-btn {
    border: none; background: transparent; cursor: pointer; padding: 3px 5px;
    border-radius: 5px; color: #4b5563; display: inline-flex; align-items: center; justify-content: center;
  }
  .icon-btn:hover { background: rgba(0,0,0,.07); color: var(--text); }
  .ip-hint { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text); cursor: pointer; }
  .ip-hint code {
    font-family: ui-monospace, SFMono-Regular, Consolas, monospace; font-size: 13px;
    padding: 2px 6px; border-radius: 4px; background: rgba(0,0,0,.04);
  }
  .ip-hint:hover code { background: rgba(0,122,255,.12); color: var(--blue); }

  /* Mode panel (exact Deskflow rounded inset card) */
  .mode-card {
    margin: 0 14px 12px; padding: 18px 20px 16px;
    background: var(--card-bg); border-radius: 8px;
  }
  .radio-row {
    display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-bottom: 18px;
  }
  .radio-opt {
    display: flex; align-items: flex-start; gap: 9px; cursor: pointer; line-height: 1.45;
  }
  .radio-opt input[type=radio] {
    margin-top: 3px; width: 15px; height: 15px; accent-color: var(--blue); cursor: pointer;
  }
  .action-bar {
    display: flex; align-items: center; justify-content: space-between; gap: 10px; min-height: 32px;
  }
  .action-left, .action-right { display: flex; align-items: center; gap: 8px; }

  /* Native Desktop Buttons */
  .btn {
    display: inline-flex; align-items: center; justify-content: center; gap: 6px;
    height: 28px; padding: 0 13px; border-radius: 6px; font-size: 13px; font-weight: 500;
    background: var(--surface); color: var(--text);
    border: 1px solid #c6c8ce; box-shadow: 0 1px 1px rgba(0,0,0,.05);
    cursor: pointer; transition: background .12s;
  }
  .btn:hover { background: #f8f9fa; }
  .btn:active { background: #e9ecef; }
  .btn.primary {
    background: var(--blue); border-color: #006ce0; color: #fff;
  }
  .btn.primary:hover { background: var(--blue-hover); }
  .btn.stop {
    background: #fff; border-color: #e5a3a9; color: var(--red);
  }
  .btn.stop:hover { background: #fff5f5; }
  .btn:disabled { opacity: .48; cursor: not-allowed; }

  .text-input {
    height: 28px; padding: 0 9px; border-radius: 5px; font-size: 13px;
    background: var(--surface); color: var(--text); border: 1px solid #c6c8ce;
    outline: none; width: 168px; font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
  }
  .text-input:focus { border-color: var(--blue); box-shadow: 0 0 0 2px rgba(0,122,255,.2); }

  .perm-banner {
    margin: 0 14px 10px; padding: 8px 12px; border-radius: 7px;
    background: #fff3cd; border: 1px solid #f0d37a; color: #7c5600; font-size: 12px;
    display: none;
  }
  .perm-banner.show { display: block; }

  /* Divider + Log section */
  .divider { height: 1px; background: var(--border); }
  .log-wrap { flex: 1; display: flex; flex-direction: column; min-height: 0; padding: 10px 14px 10px; }
  .log-header {
    display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px;
  }
  .log-title { font-size: 13.5px; font-weight: 500; }
  .log-tools { display: flex; align-items: center; gap: 4px; }
  .log-box {
    flex: 1; background: var(--surface); border: 1px solid var(--border);
    padding: 8px 10px; overflow-y: auto; user-select: text;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 11.5px; line-height: 1.5; color: #222;
  }
  .log-line { white-space: pre-wrap; word-break: break-all; }

  /* Bottom Status Bar */
  .statusbar {
    display: flex; align-items: center; justify-content: space-between;
    padding: 6px 14px; border-top: 1px solid var(--border);
    background: var(--win-bg); font-size: 12px; color: var(--text);
  }
  .status-dot { width: 8px; height: 8px; border-radius: 50%; display: inline-block; margin-right: 6px; }
  .status-dot.run { background: var(--green); }
  .status-dot.idle { background: #9ca3af; }

  /* Deskflow Server Configuration Modal */
  .modal-backdrop {
    position: fixed; inset: 0; background: rgba(0,0,0,.28);
    display: none; align-items: center; justify-content: center; z-index: 50;
  }
  .modal-backdrop.open { display: flex; }
  .modal {
    width: 620px; max-width: 94vw; height: 495px; max-height: 92vh;
    background: var(--win-bg); border-radius: 10px; border: 1px solid #bdbec4;
    box-shadow: 0 18px 44px rgba(0,0,0,.25);
    display: flex; flex-direction: column; overflow: hidden;
  }
  .modal-titlebar {
    text-align: center; padding: 10px 14px 8px; font-weight: 600; font-size: 13.5px;
    border-bottom: 1px solid var(--border-light); background: #f2f2f3;
  }
  .seg-wrap { display: flex; justify-content: center; padding: 10px 0 8px; }
  .segmented {
    display: inline-flex; background: #dfe0e4; border-radius: 7px; padding: 2px;
    border: 1px solid #cfd1d6;
  }
  .seg-btn {
    border: none; background: transparent; padding: 4px 18px; border-radius: 5px;
    font-size: 12.5px; font-weight: 500; color: var(--text); cursor: pointer;
  }
  .seg-btn.active { background: var(--blue); color: #fff; box-shadow: 0 1px 2px rgba(0,0,0,.15); }

  .modal-body { flex: 1; overflow-y: auto; padding: 4px 16px 10px; }
  .tab-pane { display: none; height: 100%; flex-direction: column; }
  .tab-pane.active { display: flex; }

  /* 5x3 Deskflow Screen Grid */
  .grid-top {
    display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px;
  }
  .trash-zone, .new-screen-box {
    width: 52px; height: 44px; background: #e8e9ec; border: 1px solid var(--border);
    border-radius: 5px; display: grid; place-items: center; transition: .12s;
  }
  .trash-zone.drag-over { background: #fee2e2; border-color: var(--red); }
  .grid-5x3 {
    display: grid; grid-template-columns: repeat(5, 1fr); grid-template-rows: repeat(3, 86px);
    background: var(--surface); border: 1px solid #b8bcc4;
  }
  .grid-cell {
    border-right: 1px solid #e5e7eb; border-bottom: 1px solid #e5e7eb;
    display: flex; flex-direction: column; align-items: center; justify-content: center;
    position: relative; padding: 4px; transition: background .12s;
  }
  .grid-cell:nth-child(5n) { border-right: none; }
  .grid-cell:nth-child(n+11) { border-bottom: none; }
  .grid-cell.droppable { background: #fafcff; }
  .grid-cell.drag-over { background: #dbeafe; outline: 2px dashed var(--blue); outline-offset: -2px; }
  .mon-tile {
    display: flex; flex-direction: column; align-items: center; cursor: grab;
  }
  .mon-tile.fixed { cursor: pointer; }
  .mon-tile span {
    font-size: 11px; margin-top: 2px; max-width: 98px; overflow: hidden;
    text-overflow: ellipsis; white-space: nowrap; font-weight: 500;
  }
  .unassigned-strip {
    margin-top: 8px; display: flex; flex-wrap: wrap; align-items: center; gap: 8px;
    font-size: 12px; color: var(--muted); min-height: 28px;
  }
  .mac-pill {
    display: inline-flex; align-items: center; gap: 6px; padding: 3px 9px;
    background: var(--surface); border: 1px solid var(--border); border-radius: 6px;
    color: var(--text); cursor: grab; font-size: 12px;
  }

  /* Shortcuts Tab */
  .sc-cols { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; height: 100%; }
  .sc-list {
    background: var(--surface); border: 1px solid var(--border); border-radius: 5px;
    padding: 8px; overflow-y: auto;
  }
  .sc-row {
    display: flex; justify-content: space-between; align-items: center;
    padding: 7px 6px; border-bottom: 1px solid #f0f1f4; font-size: 12.5px;
  }
  .sc-row:last-child { border-bottom: none; }
  kbd {
    background: #f3f4f6; border: 1px solid #d1d5db; border-radius: 4px;
    padding: 1px 6px; font-family: ui-monospace, Consolas, monospace; font-size: 11px;
  }

  /* Advanced Tab */
  .group-label { font-size: 12px; font-weight: 600; color: #374151; margin: 6px 0 4px; }
  .group-box {
    background: #e5e5e7; border-radius: 6px; padding: 10px 14px; margin-bottom: 10px;
    display: flex; flex-direction: column; gap: 9px;
  }
  .chk-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
  .chk-left { display: flex; align-items: center; gap: 8px; cursor: pointer; }
  .chk-left input[type=checkbox] { width: 15px; height: 15px; accent-color: var(--blue); }
  .num-in {
    width: 74px; height: 24px; padding: 0 6px; border-radius: 4px;
    border: 1px solid #c6c8ce; background: #fff; text-align: right; font-size: 12px;
  }
  .badge {
    display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 999px;
    font-size: 11px; font-weight: 500; background: #d4d7de; color: #374151;
  }
  .badge.ok { background: #dcfce7; color: #166534; }
  .badge.warn { background: #fef3c7; color: #92400e; }
  .sub-hint { font-size: 11.5px; color: #52525b; line-height: 1.45; }
  .cred-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }

  .modal-footer {
    display: flex; align-items: center; justify-content: space-between;
    padding: 10px 16px; border-top: 1px solid var(--border-light); background: #f2f2f3;
  }
  .toast {
    position: fixed; right: 16px; bottom: 34px; background: #1d1d1f; color: #fff;
    padding: 6px 12px; border-radius: 6px; font-size: 12px; opacity: 0; pointer-events: none; transition: .18s;
    z-index: 99;
  }
  .toast.show { opacity: .94; }
</style>
</head>
<body>
<div class="app">
  <!-- Header -->
  <div class="header">
    <div class="name-box">
      <span>此计算机名称:</span>
      <span class="name-val" id="computerName">-</span>
      <button class="icon-btn" onclick="editName()" title="修改计算机名称">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>
      </button>
    </div>
    <div class="ip-hint" onclick="copyIP()" title="点击复制本机局域网 IP">
      <span>建议 IP:</span>
      <code id="masterIP">-</code>
    </div>
  </div>

  <!-- Mode Card -->
  <div class="mode-card">
    <div class="radio-row">
      <label class="radio-opt">
        <input type="radio" name="mode" value="server" id="radioServer" onchange="selectMode('server')" />
        <span>使用此计算机的键盘和鼠标<br/><span style="color:#555;">(将此计算机设为服务器)</span></span>
      </label>
      <label class="radio-opt">
        <input type="radio" name="mode" value="client" id="radioClient" onchange="selectMode('client')" />
        <span>使用另一台计算机的鼠标和键盘<br/><span style="color:#555;">(将此计算机设为客户端)</span></span>
      </label>
    </div>

    <!-- Server Action Bar -->
    <div class="action-bar" id="serverBar">
      <div class="action-left">
        <button class="btn" onclick="openConfigModal()">⚙ 配置服务器</button>
        <button class="btn" onclick="lockAll()" title="一键锁定全部已连接电脑">🔒 同步锁屏</button>
      </div>
      <div class="action-right">
        <button class="btn primary" id="btnServerToggle" onclick="toggleRun()">▶ 启动</button>
      </div>
    </div>

    <!-- Client Action Bar -->
    <div class="action-bar" id="clientBar" style="display:none;">
      <div class="action-left">
        <span>连接到:</span>
        <input class="text-input" id="targetServerIP" placeholder="192.168.x.x" />
        <button class="btn" onclick="openConfigModal('dndunlock')">⚙ 拖放与解锁</button>
      </div>
      <div class="action-right">
        <button class="btn primary" id="btnClientToggle" onclick="toggleClientConnect()">连接</button>
      </div>
    </div>
  </div>

  <!-- macOS Accessibility Warning -->
  <div class="perm-banner" id="permBanner">
    ⚠️ 尚未授予 macOS「辅助功能」权限，鼠标与键盘将被系统拦截。请打开「系统设置 → 隐私与安全性 → 辅助功能」勾选 MiniKVM 后重启应用。
  </div>

  <div class="divider"></div>

  <!-- Log Section -->
  <div class="log-wrap">
    <div class="log-header">
      <span class="log-title">日志</span>
      <div class="log-tools">
        <button class="icon-btn" onclick="copyLogs()" title="复制日志">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
        </button>
        <button class="icon-btn" onclick="clearLogs()" title="清空日志">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="m9 9 6 6M15 9l-6 6"/></svg>
        </button>
      </div>
    </div>
    <div class="log-box" id="logBox"></div>
  </div>

  <!-- Bottom Status Bar -->
  <div class="statusbar">
    <div><span class="status-dot idle" id="statusDot"></span><span id="statusText">MiniKVM 未在运行</span></div>
    <div id="statusRight" style="color:#6e6e73;"></div>
  </div>
</div>

<!-- Deskflow-style Server Configuration Modal -->
<div class="modal-backdrop" id="configModal">
  <div class="modal">
    <div class="modal-titlebar">服务器配置</div>
    <div class="seg-wrap">
      <div class="segmented">
        <button class="seg-btn active" id="seg-computers" onclick="switchModalTab('computers')">计算机</button>
        <button class="seg-btn" id="seg-dndunlock" onclick="switchModalTab('dndunlock')">拖放与解锁</button>
        <button class="seg-btn" id="seg-hotkeys" onclick="switchModalTab('hotkeys')">快捷键</button>
        <button class="seg-btn" id="seg-advanced" onclick="switchModalTab('advanced')">高级</button>
      </div>
    </div>

    <div class="modal-body">
      <!-- Tab 1: 计算机 (5x3 Grid) -->
      <div class="tab-pane active" id="mpane-computers">
        <div class="grid-top">
          <div class="trash-zone" title="将显示器拖到此处取消边缘绑定"
               ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,'none')">
            <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#374151" stroke-width="1.8"><path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M6 6l1 14h10l1-14"/><path d="M10 11v6M14 11v6"/></svg>
          </div>
          <div style="font-size:12.5px;color:#333;">通过将计算机显示器拖动到所需位置来配置布局。</div>
          <div class="new-screen-box" title="已连接的客户端会自动出现在下方">
            <svg width="28" height="24" viewBox="0 0 64 52" fill="none"><rect x="4" y="4" width="56" height="36" rx="3" fill="url(#mg)" stroke="#334155" stroke-width="3"/><path d="M24 40 L20 48 H44 L40 40" fill="#94a3b8"/><defs><linearGradient id="mg" x1="0" y1="0" x2="64" y2="40"><stop stop-color="#86efac"/><stop offset=".5" stop-color="#38bdf8"/><stop offset="1" stop-color="#6366f1"/></linearGradient></defs></svg>
          </div>
        </div>

        <div class="grid-5x3" id="grid5x3"></div>

        <div class="unassigned-strip" id="unassignedStrip"></div>
      </div>

      <!-- Tab 2: 拖放与解锁 -->
      <div class="tab-pane" id="mpane-dndunlock">
        <div class="group-label">跨屏拖放复制（文件 / 文件夹 / 图片 / 文本）</div>
        <div class="group-box">
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkDragDropEnabled" /><span>启用跨屏无缝拖放（按住左键拖过边缘自动接力到对端）</span></label>
            <div style="display:flex;align-items:center;gap:6px;">
              <span>直拖上限:</span>
              <input type="number" class="num-in" id="inDragDropMaxMB" min="10" max="2048" value="100" />
              <span>MB</span>
            </div>
          </div>
          <div class="chk-row">
            <span>投放模式:</span>
            <select id="selDragDropMode" class="text-input" style="width:390px;font-family:inherit;">
              <option value="native">原生拖拽接力（方案 B：支持拖入未打开的文件夹图标，默认）</option>
              <option value="ghost_paste">跟手气泡 + 松手自动粘贴（方案 A：最稳，自动激活目标窗口并粘贴）</option>
            </select>
          </div>
          <div class="sub-hint">超过直拖上限的大文件将自动经后台 HTTP 通道下载到对端并写入剪贴板，避免阻塞手势；拖动软件标题栏撞边不会误切屏。</div>
        </div>

        <div class="group-label">自动解锁本机 &amp; 同步解锁</div>
        <div class="group-box">
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkAutoUnlockEnabled" /><span>允许已连接对端触发本机自动解锁（滑屏进入锁屏或对端解锁时）</span></label>
            <span class="badge" id="unlockCredBadge">未保存凭据</span>
          </div>
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkSyncUnlockPeers" /><span>本机解锁时，同步唤醒并解锁所有已连接电脑</span></label>
          </div>
          <div class="cred-row">
            <input type="password" class="text-input" id="inUnlockSecret" style="width:210px;" placeholder="输入本机登录密码 / PIN" autocomplete="off" />
            <button class="btn primary" type="button" onclick="saveUnlockCred()">加密保存</button>
            <button class="btn" type="button" onclick="clearUnlockCred()">清除</button>
          </div>
          <div class="sub-hint" id="unlockHintText">凭据仅通过系统钥匙串 / Windows DPAPI 加密保存在本机，绝不经过网络传输。</div>
          <div id="unlockErrLine" class="sub-hint" style="color:#dc3545;display:none;"></div>
        </div>

        <div id="winServiceSection" style="display:none;">
          <div class="group-label">Windows 锁屏 / UAC 安全桌面服务（推荐在被控 Windows 上安装）</div>
          <div class="group-box">
            <div class="chk-row">
              <span>后台服务状态：<span class="badge" id="winSvcBadge">未安装</span></span>
              <div style="display:flex;gap:8px;">
                <button class="btn primary" type="button" id="btnInstallSvc" onclick="installWinSvc()">安装并启动服务</button>
                <button class="btn" type="button" id="btnUninstallSvc" onclick="uninstallWinSvc()">卸载服务</button>
              </div>
            </div>
            <div class="sub-hint">安装一次性 SYSTEM 后台服务后，Mac 主控端可直接操作 Windows 锁屏界面与 UAC 弹窗，并自动输入上方保存的 PIN / 密码解锁（支持 Windows Hello PIN）。</div>
          </div>
        </div>
      </div>

      <!-- Tab 3: 快捷键 -->
      <div class="tab-pane" id="mpane-hotkeys">
        <div class="sc-cols" id="hotkeysCols"></div>
      </div>

      <!-- Tab 3: 高级 -->
      <div class="tab-pane" id="mpane-advanced">
        <div class="group-label">杂项</div>
        <div class="group-box">
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkClipEnabled" /><span>启用剪贴板共享（文字 / 截图 / 文件按需拉取）</span></label>
            <div style="display:flex;align-items:center;gap:6px;">
              <span>限制为:</span>
              <input type="number" class="num-in" id="inClipMaxMB" min="1" max="100" value="10" />
              <span>MB</span>
            </div>
          </div>
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkInvertScroll" /><span>滚轮方向反转 (Win → Mac 自然滚动)</span></label>
          </div>
          <div class="chk-row">
            <label class="chk-left"><input type="checkbox" id="chkCtrlAsCmd" /><span>Ctrl 映射为 Mac Command (罗技 MX Keys 适配)</span></label>
          </div>
        </div>

        <div class="group-label">切换</div>
        <div class="group-box">
          <div class="chk-row">
            <label class="chk-left">
              <input type="checkbox" id="chkWaitSwitch" onchange="onWaitToggle()" />
              <span>等待后切换（不勾选则为 0ms 像双屏一样直接滑过）</span>
            </label>
            <div style="display:flex;align-items:center;gap:6px;">
              <input type="number" class="num-in" id="inSwitchDelay" min="10" max="1000" step="10" value="120" />
              <span>毫秒</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div class="modal-footer">
      <div style="display:flex;gap:8px;">
        <button class="btn" onclick="resetLayout()">重置</button>
        <button class="btn" onclick="swapEdges()">对调左右</button>
      </div>
      <div style="display:flex;gap:8px;">
        <button class="btn" onclick="closeConfigModal()">取消</button>
        <button class="btn primary" onclick="saveModalAndClose()">保存</button>
      </div>
    </div>
  </div>
</div>

<div class="toast" id="toast"></div>

<script>
let state = null;
let draggingId = null;
let ipDirty = false;
let settingsSynced = false;

function toast(msg) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.classList.add('show');
  setTimeout(() => el.classList.remove('show'), 2000);
}

function monitorSVG(isServer, online) {
  const g1 = isServer ? '#60a5fa' : (online ? '#86efac' : '#cbd5e1');
  const g2 = isServer ? '#2563eb' : (online ? '#38bdf8' : '#94a3b8');
  return '<svg width="46" height="38" viewBox="0 0 64 52" fill="none">' +
    '<rect x="5" y="4" width="54" height="34" rx="3" fill="' + g2 + '" fill-opacity=".22" stroke="' + (online ? '#334155' : '#94a3b8') + '" stroke-width="3"/>' +
    '<polygon points="8,7 56,7 36,35 8,35" fill="' + g1 + '" fill-opacity=".55"/>' +
    '<polygon points="56,7 56,35 28,35" fill="' + g2 + '" fill-opacity=".55"/>' +
    '<path d="M25 38 L22 47 H42 L39 38" fill="#9ca3af"/>' +
    '</svg>';
}

function copyIP() {
  if (!state) return;
  navigator.clipboard.writeText(state.master_ip).then(() => toast('已复制 IP: ' + state.master_ip));
}

function copyLogs() {
  if (!state || !state.logs) return;
  navigator.clipboard.writeText(state.logs.join('\n')).then(() => toast('已复制日志'));
}

async function clearLogs() {
  await fetch('/api/clear-logs', { method: 'POST' });
  refresh();
}

async function editName() {
  if (!state) return;
  const next = prompt('输入此计算机名称：', state.computer_name);
  if (!next || next.trim() === '' || next.trim() === state.computer_name) return;
  await fetch('/api/name', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ name: next.trim() })
  });
  toast('名称已更新');
  refresh();
}

async function selectMode(mode) {
  const res = await fetch('/api/mode', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ mode })
  });
  if (!res.ok) {
    toast(await res.text());
  }
  refresh();
}

async function toggleRun() {
  if (!state) return;
  const ep = state.running ? '/api/stop' : '/api/start';
  const res = await fetch(ep, { method: 'POST' });
  if (!res.ok) toast(await res.text());
  refresh();
}

async function toggleClientConnect() {
  if (!state) return;
  if (state.running) {
    await fetch('/api/stop', { method: 'POST' });
    refresh();
    return;
  }
  const ip = document.getElementById('targetServerIP').value.trim();
  if (!ip) { toast('请先输入服务器 IP'); return; }
  await fetch('/api/target-ip', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ ip })
  });
  ipDirty = false;
  const res = await fetch('/api/start', { method: 'POST' });
  if (!res.ok) toast(await res.text());
  refresh();
}

async function lockAll() {
  await fetch('/api/lock-all', { method: 'POST' });
}

function openConfigModal(initialTab) {
  syncModalSettings();
  document.getElementById('configModal').classList.add('open');
  if (initialTab) {
    switchModalTab(initialTab);
  } else if (state && state.mode === 'client') {
    switchModalTab('dndunlock');
  } else {
    switchModalTab('computers');
  }
}
function closeConfigModal() {
  document.getElementById('configModal').classList.remove('open');
}
function switchModalTab(name) {
  document.querySelectorAll('.seg-btn').forEach(b => b.classList.remove('active'));
  document.querySelectorAll('.tab-pane').forEach(p => p.classList.remove('active'));
  document.getElementById('seg-' + name).classList.add('active');
  document.getElementById('mpane-' + name).classList.add('active');
}

function onWaitToggle() {
  const checked = document.getElementById('chkWaitSwitch').checked;
  document.getElementById('inSwitchDelay').disabled = !checked;
}

function syncModalSettings() {
  if (!state || !state.settings) return;
  const s = state.settings;
  document.getElementById('chkClipEnabled').checked = s.clipboard_enabled;
  document.getElementById('inClipMaxMB').value = s.clipboard_max_mb || 10;
  document.getElementById('chkInvertScroll').checked = s.invert_scroll;
  document.getElementById('chkCtrlAsCmd').checked = s.ctrl_as_cmd;
  document.getElementById('chkDragDropEnabled').checked = s.drag_drop_enabled !== false;
  document.getElementById('inDragDropMaxMB').value = s.drag_drop_max_mb || 100;
  document.getElementById('selDragDropMode').value = (s.drag_drop_mode === 'ghost_paste') ? 'ghost_paste' : 'native';
  document.getElementById('chkAutoUnlockEnabled').checked = !!s.auto_unlock_enabled;
  document.getElementById('chkSyncUnlockPeers').checked = s.sync_unlock_peers !== false;
  const waitOn = s.switch_delay_ms > 0;
  document.getElementById('chkWaitSwitch').checked = waitOn;
  document.getElementById('inSwitchDelay').value = waitOn ? s.switch_delay_ms : 120;
  document.getElementById('inSwitchDelay').disabled = !waitOn;
  renderUnlockStatus(state);
}

function renderUnlockStatus(s) {
  if (!s) return;
  const u = s.unlock || {};
  const isWin = s.app_os === 'windows';
  const credBadge = document.getElementById('unlockCredBadge');
  credBadge.textContent = u.has_credential ? (isWin ? '已加密保存 (DPAPI)' : '已加密保存 (钥匙串)') : '未保存凭据';
  credBadge.className = 'badge ' + (u.has_credential ? 'ok' : '');

  const secretIn = document.getElementById('inUnlockSecret');
  secretIn.placeholder = isWin ? '输入 Windows 登录 PIN 或密码' : '输入 macOS 登录密码';

  const errEl = document.getElementById('unlockErrLine');
  if (u.last_error) {
    errEl.textContent = '上次解锁提示：' + u.last_error;
    errEl.style.display = 'block';
  } else {
    errEl.style.display = 'none';
  }

  const svcSec = document.getElementById('winServiceSection');
  svcSec.style.display = isWin ? 'block' : 'none';
  if (isWin) {
    const sb = document.getElementById('winSvcBadge');
    if (u.service_running) {
      sb.textContent = u.secure_desktop_ok ? '运行中 ✓' : '已启动';
      sb.className = 'badge ok';
    } else if (u.service_installed) {
      sb.textContent = '已安装（未运行）';
      sb.className = 'badge warn';
    } else {
      sb.textContent = '未安装';
      sb.className = 'badge';
    }
  }
}

async function saveUnlockCred() {
  const el = document.getElementById('inUnlockSecret');
  const secret = el.value;
  if (!secret || secret.trim() === '') {
    toast('请先输入本机登录密码或 PIN');
    return;
  }
  const res = await fetch('/api/unlock/credential', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ secret })
  });
  el.value = '';
  if (!res.ok) {
    toast('保存失败: ' + await res.text());
    return;
  }
  const next = await res.json();
  render(next);
  syncModalSettings();
  toast('已加密保存并启用本机自动解锁');
}

async function clearUnlockCred() {
  const res = await fetch('/api/unlock/credential', { method: 'DELETE' });
  if (!res.ok) {
    toast('清除失败: ' + await res.text());
    return;
  }
  const next = await res.json();
  render(next);
  syncModalSettings();
  toast('已清除本机解锁凭据');
}

async function installWinSvc() {
  toast('正在安装并启动 Windows 锁屏服务（如弹 UAC 请点允许）...');
  const res = await fetch('/api/unlock/service/install', { method: 'POST' });
  if (!res.ok) {
    toast('安装失败: ' + await res.text());
    return;
  }
  const next = await res.json();
  render(next);
  syncModalSettings();
  toast('Windows 锁屏/解锁服务已启动 ✓');
}

async function uninstallWinSvc() {
  const res = await fetch('/api/unlock/service/uninstall', { method: 'POST' });
  if (!res.ok) {
    toast('卸载失败: ' + await res.text());
    return;
  }
  const next = await res.json();
  render(next);
  syncModalSettings();
  toast('已卸载 Windows 后台服务');
}

async function saveModalAndClose() {
  const waitOn = document.getElementById('chkWaitSwitch').checked;
  const delayMs = waitOn ? Math.max(10, parseInt(document.getElementById('inSwitchDelay').value || '120', 10)) : 0;
  const payload = {
    switch_delay_ms: delayMs,
    invert_scroll: document.getElementById('chkInvertScroll').checked,
    ctrl_as_cmd: document.getElementById('chkCtrlAsCmd').checked,
    clipboard_enabled: document.getElementById('chkClipEnabled').checked,
    clipboard_max_mb: Math.max(1, parseInt(document.getElementById('inClipMaxMB').value || '10', 10)),
    drag_drop_enabled: document.getElementById('chkDragDropEnabled').checked,
    drag_drop_max_mb: Math.max(10, parseInt(document.getElementById('inDragDropMaxMB').value || '100', 10)),
    drag_drop_mode: document.getElementById('selDragDropMode').value === 'ghost_paste' ? 'ghost_paste' : 'native',
    auto_unlock_enabled: document.getElementById('chkAutoUnlockEnabled').checked,
    sync_unlock_peers: document.getElementById('chkSyncUnlockPeers').checked
  };
  await fetch('/api/settings', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(payload)
  });
  closeConfigModal();
  toast('配置已保存');
  refresh();
}

async function assignEdge(id, edge) {
  await fetch('/api/layout', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ client_id: id, edge })
  });
  refresh();
}
async function swapEdges() {
  await fetch('/api/swap', { method: 'POST' });
  refresh();
}
async function resetLayout() {
  await fetch('/api/reset-layout', { method: 'POST' });
  refresh();
}
async function focusDev(id) {
  await fetch('/api/focus', {
    method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({ device_id: id })
  });
  refresh();
}

function onDragStart(ev, id) {
  draggingId = id;
  ev.dataTransfer.setData('text/plain', id);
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
  const id = ev.dataTransfer.getData('text/plain') || draggingId;
  draggingId = null;
  if (id) assignEdge(id, edge);
}

function renderGrid5x3(s) {
  const grid = document.getElementById('grid5x3');
  const leftC = (s.clients || []).find(c => c.edge === 'left');
  const rightC = (s.clients || []).find(c => c.edge === 'right');

  let html = '';
  for (let row = 0; row < 3; row++) {
    for (let col = 0; col < 5; col++) {
      if (row === 1 && col === 2) {
        html += '<div class="grid-cell" onclick="focusDev(\'windows\')" title="本机主屏">' +
          '<div class="mon-tile fixed">' + monitorSVG(true, true) + '<span>' + s.computer_name + '</span></div></div>';
      } else if (row === 1 && col === 1) {
        html += '<div class="grid-cell droppable" ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,\'left\')">' +
          (leftC ? '<div class="mon-tile" draggable="true" ondragstart="onDragStart(event,\'' + leftC.id + '\')" onclick="focusDev(\'' + leftC.id + '\')">' +
            monitorSVG(false, leftC.online) + '<span>' + leftC.name + '</span></div>'
          : '<span style="font-size:11px;color:#b0b5be;">左侧</span>') + '</div>';
      } else if (row === 1 && col === 3) {
        html += '<div class="grid-cell droppable" ondragover="onDragOver(event)" ondragleave="onDragLeave(event)" ondrop="onDrop(event,\'right\')">' +
          (rightC ? '<div class="mon-tile" draggable="true" ondragstart="onDragStart(event,\'' + rightC.id + '\')" onclick="focusDev(\'' + rightC.id + '\')">' +
            monitorSVG(false, rightC.online) + '<span>' + rightC.name + '</span></div>'
          : '<span style="font-size:11px;color:#b0b5be;">右侧</span>') + '</div>';
      } else {
        html += '<div class="grid-cell"></div>';
      }
    }
  }
  grid.innerHTML = html;

  const strip = document.getElementById('unassignedStrip');
  const clients = s.clients || [];
  if (clients.length === 0) {
    strip.innerHTML = '<span>等待客户端连接（在另一台电脑客户端填写 ' + s.master_ip + ' 即可自动出现）</span>';
  } else {
    strip.innerHTML = '<span>已连接设备：</span>' + clients.map(c =>
      '<div class="mac-pill" draggable="true" ondragstart="onDragStart(event,\'' + c.id + '\')">' +
        '<span class="status-dot ' + (c.online ? 'run' : 'idle') + '" style="margin:0;"></span>' +
        '<span>' + c.name + '</span>' +
      '</div>'
    ).join('');
  }
}

function escHtml(str) {
  return String(str || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function renderHotkeys(s) {
  const el = document.getElementById('hotkeysCols');
  if (!el || !s) return;
  const isMac = s.app_os === 'darwin';
  const clients = s.clients || [];
  const slot2 = clients.find(c => c.slot === 2);
  const slot3 = clients.find(c => c.slot === 3);
  const selfName = escHtml(s.computer_name || (isMac ? 'Mac 本机' : 'Windows 本机'));
  const slot2Name = escHtml(slot2 ? slot2.name : (isMac ? '副机 1' : 'Mac 1'));
  const slot3Name = escHtml(slot3 ? slot3.name : (isMac ? '副机 2' : 'Mac 2'));

  if (isMac) {
    el.innerHTML =
      '<div style="display:flex;flex-direction:column;">' +
        '<div class="group-label">切屏与同步控制（macOS 键盘）</div>' +
        '<div class="sc-list">' +
          '<div class="sc-row"><span>强制切回本机 (' + selfName + ')</span><kbd>⌃⌥1</kbd></div>' +
          '<div class="sc-row"><span>切换至 ' + slot2Name + '</span><kbd>⌃⌥2</kbd></div>' +
          '<div class="sc-row"><span>切换至 ' + slot3Name + '</span><kbd>⌃⌥3</kbd></div>' +
          '<div class="sc-row"><span>同步锁定全部设备</span><kbd>⌃⌘Q</kbd></div>' +
        '</div>' +
      '</div>' +
      '<div style="display:flex;flex-direction:column;">' +
        '<div class="group-label">macOS 主控键位说明（Mac → Win）</div>' +
        '<div class="sc-list">' +
          '<div class="sc-row"><span>兼容四键 / 外接 Win 键盘</span><kbd>⌃⌥⇧1~3 / ⌃⌘⇧1~3</kbd></div>' +
          '<div class="sc-row"><span>数字键范围</span><kbd>主键盘 / 小键盘 1~3</kbd></div>' +
          '<div class="sc-row"><span>⌘ Command 键</span><kbd>自动映射为 Win Ctrl</kbd></div>' +
          '<div class="sc-row"><span>边缘滑屏切换</span><kbd>左右屏边缘等高切入</kbd></div>' +
        '</div>' +
      '</div>';
  } else {
    el.innerHTML =
      '<div style="display:flex;flex-direction:column;">' +
        '<div class="group-label">切屏与同步控制（Windows 键盘）</div>' +
        '<div class="sc-list">' +
          '<div class="sc-row"><span>强制切回本机 (' + selfName + ')</span><kbd>Ctrl+Alt+Shift+1</kbd></div>' +
          '<div class="sc-row"><span>切换至 ' + slot2Name + '</span><kbd>Ctrl+Alt+Shift+2</kbd></div>' +
          '<div class="sc-row"><span>切换至 ' + slot3Name + '</span><kbd>Ctrl+Alt+Shift+3</kbd></div>' +
          '<div class="sc-row"><span>多机同步锁屏</span><kbd>Win+L / 锁屏键</kbd></div>' +
        '</div>' +
      '</div>' +
      '<div style="display:flex;flex-direction:column;">' +
        '<div class="group-label">MX Keys 跨系统映射 (Win → Mac)</div>' +
        '<div class="sc-list">' +
          '<div class="sc-row"><span>区域截图</span><kbd>Win+Shift+S</kbd></div>' +
          '<div class="sc-row"><span>调度中心</span><kbd>Win+Tab</kbd></div>' +
          '<div class="sc-row"><span>表情符号面板</span><kbd>Win + .</kbd></div>' +
          '<div class="sc-row"><span>顶部音量/媒体键</span><kbd>自动直通</kbd></div>' +
        '</div>' +
      '</div>';
  }
}

document.getElementById('targetServerIP').addEventListener('input', () => { ipDirty = true; });

function render(s) {
  state = s;
  document.getElementById('computerName').textContent = s.computer_name;
  document.getElementById('masterIP').textContent = s.master_ip || '-';

  document.getElementById('radioServer').checked = s.mode === 'server';
  document.getElementById('radioClient').checked = s.mode === 'client';
  document.getElementById('serverBar').style.display = s.mode === 'server' ? 'flex' : 'none';
  document.getElementById('clientBar').style.display = s.mode === 'client' ? 'flex' : 'none';

  const btnSrv = document.getElementById('btnServerToggle');
  btnSrv.textContent = s.running ? '■ 停止' : '▶ 启动';
  btnSrv.className = s.running ? 'btn stop' : 'btn primary';

  const btnCli = document.getElementById('btnClientToggle');
  btnCli.textContent = s.running ? '断开' : '连接';
  btnCli.className = s.running ? 'btn stop' : 'btn primary';

  const ipEl = document.getElementById('targetServerIP');
  if (!ipDirty && document.activeElement !== ipEl) {
    ipEl.value = s.target_server_ip || '';
  }
  ipEl.disabled = s.running;

  const permBanner = document.getElementById('permBanner');
  permBanner.classList.toggle('show', s.app_os === 'darwin' && !s.accessibility_ok);

  document.getElementById('statusDot').className = 'status-dot ' + (s.running ? 'run' : 'idle');
  document.getElementById('statusText').textContent = s.status_text || (s.running ? 'MiniKVM 正在运行' : 'MiniKVM 未在运行');
  const verTag = s.version ? ('v' + s.version) : '';
  if (verTag) {
    document.title = 'MiniKVM ' + verTag;
  }
  if (s.mode === 'server' && s.running) {
    document.getElementById('statusRight').textContent = (verTag ? verTag + ' · ' : '') + '当前焦点: ' + (s.active_focus === 'windows' ? s.computer_name : s.active_focus);
  } else {
    document.getElementById('statusRight').textContent = verTag;
  }

  renderGrid5x3(s);
  renderHotkeys(s);
  renderUnlockStatus(s);
  if (!settingsSynced) {
    syncModalSettings();
    settingsSynced = true;
  }

  const lb = document.getElementById('logBox');
  const atBottom = lb.scrollHeight - lb.scrollTop - lb.clientHeight < 30;
  const logs = s.logs || [];
  lb.innerHTML = logs.map(line => '<div class="log-line">' + line.replace(/</g, '&lt;') + '</div>').join('');
  if (atBottom) lb.scrollTop = lb.scrollHeight;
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
