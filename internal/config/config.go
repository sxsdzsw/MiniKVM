package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config represents the complete MiniKVM configuration loaded from config.yaml.
type Config struct {
	Device    DeviceConfig
	Network   NetworkConfig
	Keyboard  KeyboardConfig
	Clipboard ClipboardConfig
	Clients   []ClientEndpoint
	Master    MasterEndpoint
}

type DeviceConfig struct {
	ID           string
	Role         string // "master" or "client"
	SharedSecret string
}

type NetworkConfig struct {
	TCPPort           int
	UDPPort           int
	HTTPPort          int
	MouseCoalesceMs   int
	FileRateLimitMBps int
	HeartbeatSec      int
}

type KeyboardConfig struct {
	CtrlAsCmd bool
}

type ClipboardConfig struct {
	Enabled        bool
	MaxInlineMB    int
	PollIntervalMs int
	DownloadDir    string
}

type ClientEndpoint struct {
	ID       string
	Name     string
	Slot     int    // 2 for Mac 1, 3 for Mac 2
	Host     string // LAN IP or hostname
	TCPPort  int
	UDPPort  int
	HTTPPort int
	Edge     string // "left", "right", "none"
}

type MasterEndpoint struct {
	Host     string
	TCPPort  int
	UDPPort  int
	HTTPPort int
}

// DefaultConfig returns sensible defaults matching the MiniKVM spec.
func DefaultConfig() *Config {
	return &Config{
		Network: NetworkConfig{
			TCPPort:           24800,
			UDPPort:           24801,
			HTTPPort:          24802,
			MouseCoalesceMs:   5,
			FileRateLimitMBps: 30,
			HeartbeatSec:      3,
		},
		Clipboard: ClipboardConfig{
			Enabled:        true,
			MaxInlineMB:    10,
			PollIntervalMs: 250,
		},
		Master: MasterEndpoint{
			TCPPort:  24800,
			UDPPort:  24801,
			HTTPPort: 24802,
		},
	}
}

// Load reads and parses a config.yaml file without external dependencies.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config %q: %w", path, err)
	}
	defer f.Close()

	cfg := DefaultConfig()
	scanner := bufio.NewScanner(f)

	var section string
	var currentClient *ClientEndpoint

	lineNum := 0
	for scanner.Scan() {
		lineNum++
		raw := stripComment(scanner.Text())
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		indent := countLeadingSpaces(raw)

		// Top-level section header (indent == 0)
		if indent == 0 && strings.HasSuffix(trimmed, ":") {
			section = strings.TrimSuffix(trimmed, ":")
			currentClient = nil
			continue
		}

		// List item under clients:
		if section == "clients" && strings.HasPrefix(trimmed, "-") {
			cfg.Clients = append(cfg.Clients, ClientEndpoint{
				TCPPort:  cfg.Network.TCPPort,
				UDPPort:  cfg.Network.UDPPort,
				HTTPPort: cfg.Network.HTTPPort,
				Edge:     "none",
			})
			currentClient = &cfg.Clients[len(cfg.Clients)-1]
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			if rest != "" {
				k, v, ok := splitKV(rest)
				if !ok {
					return nil, fmt.Errorf("line %d: invalid list entry %q", lineNum, trimmed)
				}
				if err := setClientField(currentClient, k, v); err != nil {
					return nil, fmt.Errorf("line %d: %w", lineNum, err)
				}
			}
			continue
		}

		k, v, ok := splitKV(trimmed)
		if !ok {
			return nil, fmt.Errorf("line %d: invalid key-value %q", lineNum, trimmed)
		}

		switch section {
		case "device":
			switch k {
			case "id":
				cfg.Device.ID = v
			case "role":
				cfg.Device.Role = strings.ToLower(v)
			case "shared_secret":
				cfg.Device.SharedSecret = v
			}
		case "network":
			switch k {
			case "tcp_port":
				cfg.Network.TCPPort, err = strconv.Atoi(v)
			case "udp_port":
				cfg.Network.UDPPort, err = strconv.Atoi(v)
			case "http_port":
				cfg.Network.HTTPPort, err = strconv.Atoi(v)
			case "mouse_coalesce_ms":
				cfg.Network.MouseCoalesceMs, err = strconv.Atoi(v)
			case "file_rate_limit_mbps":
				cfg.Network.FileRateLimitMBps, err = strconv.Atoi(v)
			case "heartbeat_sec":
				cfg.Network.HeartbeatSec, err = strconv.Atoi(v)
			}
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid integer for %s: %w", lineNum, k, err)
			}
		case "keyboard":
			if k == "ctrl_as_cmd" {
				cfg.Keyboard.CtrlAsCmd, err = strconv.ParseBool(v)
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid bool for ctrl_as_cmd: %w", lineNum, err)
				}
			}
		case "clipboard":
			switch k {
			case "enabled":
				cfg.Clipboard.Enabled, err = strconv.ParseBool(v)
			case "max_inline_mb":
				cfg.Clipboard.MaxInlineMB, err = strconv.Atoi(v)
			case "poll_interval_ms":
				cfg.Clipboard.PollIntervalMs, err = strconv.Atoi(v)
			case "download_dir":
				cfg.Clipboard.DownloadDir = v
			}
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid value for clipboard.%s: %w", lineNum, k, err)
			}
		case "clients":
			if currentClient == nil {
				return nil, fmt.Errorf("line %d: client property outside list item", lineNum)
			}
			if err := setClientField(currentClient, k, v); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
		case "master":
			switch k {
			case "host":
				cfg.Master.Host = v
			case "tcp_port":
				cfg.Master.TCPPort, err = strconv.Atoi(v)
			case "udp_port":
				cfg.Master.UDPPort, err = strconv.Atoi(v)
			case "http_port":
				cfg.Master.HTTPPort, err = strconv.Atoi(v)
			}
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid value for master.%s: %w", lineNum, k, err)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks mandatory configuration fields.
func (c *Config) Validate() error {
	if c.Device.ID == "" {
		return fmt.Errorf("device.id is required")
	}
	if c.Device.Role != "master" && c.Device.Role != "client" {
		return fmt.Errorf("device.role must be 'master' or 'client', got %q", c.Device.Role)
	}
	if c.Device.SharedSecret == "" {
		return fmt.Errorf("device.shared_secret is required")
	}
	if c.Network.MouseCoalesceMs <= 0 {
		c.Network.MouseCoalesceMs = 5
	}
	if c.Network.FileRateLimitMBps <= 0 {
		c.Network.FileRateLimitMBps = 30
	}
	if c.Device.Role == "master" && len(c.Clients) == 0 {
		return fmt.Errorf("master requires at least one entry in clients")
	}
	if c.Device.Role == "client" && c.Master.Host == "" {
		return fmt.Errorf("client requires master.host")
	}
	return nil
}

// ClientByEdge finds the configured client bound to a screen edge ("left" or "right").
func (c *Config) ClientByEdge(edge string) (*ClientEndpoint, bool) {
	edge = strings.ToLower(edge)
	for i := range c.Clients {
		if strings.ToLower(c.Clients[i].Edge) == edge {
			return &c.Clients[i], true
		}
	}
	return nil, false
}

// ClientBySlot finds the configured client assigned to an escape-hatch slot (2 or 3).
func (c *Config) ClientBySlot(slot int) (*ClientEndpoint, bool) {
	for i := range c.Clients {
		if c.Clients[i].Slot == slot {
			return &c.Clients[i], true
		}
	}
	return nil, false
}

func setClientField(ep *ClientEndpoint, k, v string) error {
	var err error
	switch k {
	case "id":
		ep.ID = v
	case "name":
		ep.Name = v
	case "slot":
		ep.Slot, err = strconv.Atoi(v)
	case "host":
		ep.Host = v
	case "tcp_port":
		ep.TCPPort, err = strconv.Atoi(v)
	case "udp_port":
		ep.UDPPort, err = strconv.Atoi(v)
	case "http_port":
		ep.HTTPPort, err = strconv.Atoi(v)
	case "edge":
		ep.Edge = strings.ToLower(v)
	}
	return err
}

func stripComment(line string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for _, ch := range s {
		if ch == ' ' {
			n++
		} else if ch == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func splitKV(s string) (string, string, bool) {
	idx := strings.IndexByte(s, ':')
	if idx < 0 {
		return "", "", false
	}
	k := strings.TrimSpace(s[:idx])
	v := strings.TrimSpace(s[idx+1:])
	v = unquote(v)
	return k, v, k != ""
}

func unquote(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}
