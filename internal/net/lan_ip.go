package netchan

import (
	"net"
	"strings"
)

// DetectOutboundIP returns the local LAN IPv4 address used to reach targetHost.
// If targetHost is empty or unreachable, it falls back to scanning active LAN interfaces.
func DetectOutboundIP(targetHost string) string {
	if targetHost != "" {
		conn, err := net.Dial("udp4", net.JoinHostPort(targetHost, "24800"))
		if err == nil {
			defer conn.Close()
			if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok && ua.IP != nil {
				if ip4 := ua.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
					return ip4.String()
				}
			}
		}
	}
	return DetectLANIP()
}

// DetectLANIP returns the best active non-loopback private IPv4 address on this machine.
func DetectLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		lower := strings.ToLower(iface.Name)
		if strings.Contains(lower, "vethernet") || strings.Contains(lower, "docker") || strings.Contains(lower, "utun") || strings.Contains(lower, "bridge") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if ip4.IsPrivate() {
				return ip4.String()
			}
			if fallback == "" {
				fallback = ip4.String()
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}
