//go:build !windows

package main

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func isLocalAddrBusy(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 120*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func waitLocalAddrFree(addr string, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if !isLocalAddrBusy(addr) {
			return true
		}
		time.Sleep(60 * time.Millisecond)
	}
	return !isLocalAddrBusy(addr)
}

// ensureSingleInstance 在启动前自动接管已运行在 24803 端口的旧版 MiniKVM 实例。
func ensureSingleInstance(uiAddr string) {
	if !isLocalAddrBusy(uiAddr) {
		return
	}
	cli := &http.Client{
		Timeout:   400 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
	}
	if resp, err := cli.Post("http://"+uiAddr+"/api/quit", "text/plain", nil); err == nil && resp != nil {
		_ = resp.Body.Close()
	}
	if waitLocalAddrFree(uiAddr, 900*time.Millisecond) {
		return
	}

	// 兼容旧版未实现 /api/quit 时，仅向监听 24803 端口的旧进程发 SIGTERM。
	_, port, err := net.SplitHostPort(uiAddr)
	if err != nil || port == "" {
		return
	}
	out, err := exec.Command("lsof", "-ti", "tcp:"+port, "-sTCP:LISTEN").Output()
	if err != nil {
		return
	}
	selfPID := os.Getpid()
	for _, field := range strings.Fields(string(out)) {
		if pid, perr := strconv.Atoi(field); perr == nil && pid > 0 && pid != selfPID {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	_ = waitLocalAddrFree(uiAddr, 1500*time.Millisecond)
}
