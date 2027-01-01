package unlock

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const unlockCooldown = 2500 * time.Millisecond

// Status describes the local auto-unlock capability and runtime state.
// Credentials are never exposed in Status or serialized to JSON.
type Status struct {
	Supported        bool   `json:"supported"`
	Enabled          bool   `json:"enabled"`
	HasCredential    bool   `json:"has_credential"`
	ServiceInstalled bool   `json:"service_installed"`
	ServiceRunning   bool   `json:"service_running"`
	SecureDesktopOK  bool   `json:"secure_desktop_ok"`
	Locked           bool   `json:"locked"`
	LastError        string `json:"last_error,omitempty"`
}

// SecureInputMsg represents an input injection request routed to Windows secure desktop helper.
type SecureInputMsg struct {
	Op     string `json:"op"` // "mouse_move" | "mouse_btn" | "mouse_wheel" | "key"
	X      int32  `json:"x,omitempty"`
	Y      int32  `json:"y,omitempty"`
	DX     int32  `json:"dx,omitempty"`
	DY     int32  `json:"dy,omitempty"`
	Button uint8  `json:"button,omitempty"`
	VK     uint16 `json:"vk,omitempty"`
	Down   bool   `json:"down,omitempty"`
}

// Manager coordinates local credential storage, cooldown protection and auto-unlock execution.
type Manager struct {
	enabled atomic.Bool

	mu          sync.Mutex
	unlocking   bool
	lastAttempt time.Time
	lastErr     string
	logFn       func(format string, args ...any)
}

func NewManager(logFn func(format string, args ...any)) *Manager {
	return &Manager{logFn: logFn}
}

func (m *Manager) SetEnabled(v bool) {
	m.enabled.Store(v)
}

func (m *Manager) IsEnabled() bool {
	return m.enabled.Load()
}

func (m *Manager) logf(format string, args ...any) {
	if m != nil && m.logFn != nil {
		m.logFn(format, args...)
	}
}

func (m *Manager) Status() Status {
	st := platformStatus()
	st.Enabled = m.enabled.Load()
	m.mu.Lock()
	if m.lastErr != "" && st.LastError == "" {
		st.LastError = m.lastErr
	}
	m.mu.Unlock()
	return st
}

func (m *Manager) SaveCredential(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("密码或 PIN 不能为空")
	}
	err := platformSaveCredential(secret)
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
	} else {
		m.lastErr = ""
	}
	m.mu.Unlock()
	if err == nil {
		m.logf("本机自动解锁凭据已安全加密保存")
	}
	return err
}

func (m *Manager) ClearCredential() error {
	err := platformClearCredential()
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
	} else {
		m.lastErr = ""
	}
	m.mu.Unlock()
	if err == nil {
		m.logf("已清除本机自动解锁凭据")
	}
	return err
}

// TriggerAutoUnlock performs local unlock if enabled, credential exists and screen is currently locked.
func (m *Manager) TriggerAutoUnlock(reason string) error {
	if !m.enabled.Load() {
		if reason == "peer_unlock" {
			m.logf("收到对端同步解锁信号，但本机尚未开启「自动解锁」，已跳过")
		}
		return nil
	}
	if !platformHasCredential() {
		if reason == "peer_unlock" {
			m.logf("收到对端同步解锁信号，但本机尚未保存登录凭据，已跳过")
		}
		return nil
	}
	if !platformIsScreenLocked() {
		return nil
	}

	now := time.Now()
	m.mu.Lock()
	if m.unlocking || now.Sub(m.lastAttempt) < unlockCooldown {
		m.mu.Unlock()
		return nil
	}
	m.unlocking = true
	m.lastAttempt = now
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.unlocking = false
		m.mu.Unlock()
	}()

	m.logf("收到解锁信号 (%s)，正在唤醒并自动解锁本机...", reason)
	err := platformUnlock(reason)
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
	} else {
		m.lastErr = ""
	}
	m.mu.Unlock()
	if err != nil {
		m.logf("自动解锁失败: %v", err)
	} else {
		m.logf("本机自动解锁完成 ✓")
	}
	return err
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
