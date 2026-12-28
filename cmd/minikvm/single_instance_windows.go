//go:build windows

package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32Single             = syscall.NewLazyDLL("kernel32.dll")
	procProcessIdToSessionIdSI = kernel32Single.NewProc("ProcessIdToSessionId")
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

func requestRemoteQuit(addr string) {
	cli := &http.Client{
		Timeout: 400 * time.Millisecond,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
	resp, err := cli.Post("http://"+addr+"/api/quit", "text/plain", nil)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func processSessionID(pid uint32) (uint32, bool) {
	if procProcessIdToSessionIdSI.Find() != nil {
		return 0, false
	}
	var sid uint32
	ret, _, _ := procProcessIdToSessionIdSI.Call(uintptr(pid), uintptr(unsafe.Pointer(&sid)))
	return sid, ret != 0
}

// ensureSingleInstance 在启动前自动接管托盘中残留的旧版 MiniKVM.exe，避免双击新版却依然连着旧进程。
func ensureSingleInstance(uiAddr string) {
	if !isLocalAddrBusy(uiAddr) {
		return
	}
	// 1. 先尝试通过 /api/quit 优雅通知旧实例退出。
	requestRemoteQuit(uiAddr)
	if waitLocalAddrFree(uiAddr, 900*time.Millisecond) {
		return
	}

	// 2. 兼容不支持 /api/quit 的旧版本：仅结束同一交互会话中残留的其他同名 MiniKVM.exe（绝不碰 Session 0 的 SYSTEM 服务）。
	exePath, err := os.Executable()
	if err != nil {
		return
	}
	exeName := strings.ToLower(filepath.Base(exePath))
	selfPID := uint32(os.Getpid())
	selfSID, hasSelfSID := processSessionID(selfPID)

	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(snap)

	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := syscall.Process32First(snap, &pe); err != nil {
		return
	}
	for {
		pid := pe.ProcessID
		if pid != selfPID {
			name := strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:]))
			if name == exeName {
				if hasSelfSID {
					if sid, ok := processSessionID(pid); ok && sid != selfSID {
						goto nextProc
					}
				}
				if h, oerr := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, pid); oerr == nil {
					_ = syscall.TerminateProcess(h, 0)
					_ = syscall.CloseHandle(h)
				}
			}
		}
	nextProc:
		if err := syscall.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	_ = waitLocalAddrFree(uiAddr, 1500*time.Millisecond)
}
