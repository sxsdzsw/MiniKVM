//go:build windows

package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	pipeAccessDuplex       = 0x00000003
	pipeTypeByte           = 0x00000000
	pipeReadModeByte       = 0x00000000
	pipeWait               = 0x00000000
	pipeUnlimitedInstances = 255
	errorPipeConnected     = 535

	tokenAllAccess       = 0xF01FF
	tokenSessionId       = 12
	securityIdent        = 2
	tokenPrimary         = 1
	createNoWindow       = 0x08000000
	normalPriorityClass  = 0x00000020
	uoiName              = 2
	maximumAllowed       = 0x02000000
	esSystemRequired     = 0x00000001
	esDisplayRequired    = 0x00000002

	serviceStartPending   = 0x00000002
	serviceStopPending    = 0x00000003
	serviceAcceptStop     = 0x00000001
	serviceAcceptShutdown = 0x00000004
	serviceCtrlShutdown   = 0x00000005

	smXVirtualScreenU  = 76
	smYVirtualScreenU  = 77
	smCXVirtualScreenU = 78
	smCYVirtualScreenU = 79

	inputMouseU     uint32 = 0
	inputKeyboardU  uint32 = 1
	mouseMoveU      uint32 = 0x0001
	mouseLeftDownU  uint32 = 0x0002
	mouseLeftUpU    uint32 = 0x0004
	mouseRightDownU uint32 = 0x0008
	mouseRightUpU   uint32 = 0x0010
	mouseMidDownU   uint32 = 0x0020
	mouseMidUpU     uint32 = 0x0040
	mouseWheelU     uint32 = 0x0800
	mouseHWheelU    uint32 = 0x1000
	mouseVDeskU     uint32 = 0x4000
	mouseAbsU       uint32 = 0x8000

	keyExtU     uint32 = 0x0001
	keyUpU      uint32 = 0x0002
	keyUnicodeU uint32 = 0x0004
)

var (
	procCreateNamedPipeW            = kernel32Unlock.NewProc("CreateNamedPipeW")
	procConnectNamedPipe            = kernel32Unlock.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipe         = kernel32Unlock.NewProc("DisconnectNamedPipe")
	procFlushFileBuffers            = kernel32Unlock.NewProc("FlushFileBuffers")
	procWTSGetActiveConsoleSessID   = kernel32Unlock.NewProc("WTSGetActiveConsoleSessionId")
	procGetCurrentProcessUnlock     = kernel32Unlock.NewProc("GetCurrentProcess")
	procProcessIdToSessionId        = kernel32Unlock.NewProc("ProcessIdToSessionId")
	procGetCurrentProcessId         = kernel32Unlock.NewProc("GetCurrentProcessId")
	procSetThreadExecutionState     = kernel32Unlock.NewProc("SetThreadExecutionState")
	procConvertStringSDToSDW        = advapi32Unlock.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procStartServiceCtrlDispatcherW = advapi32Unlock.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerW = advapi32Unlock.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus            = advapi32Unlock.NewProc("SetServiceStatus")
	procOpenProcessToken            = advapi32Unlock.NewProc("OpenProcessToken")
	procDuplicateTokenEx            = advapi32Unlock.NewProc("DuplicateTokenEx")
	procSetTokenInformation         = advapi32Unlock.NewProc("SetTokenInformation")
	procCreateProcessAsUserW        = advapi32Unlock.NewProc("CreateProcessAsUserW")
	procSetThreadDesktop            = user32Unlock.NewProc("SetThreadDesktop")
	procGetThreadDesktop            = user32Unlock.NewProc("GetThreadDesktop")
	procGetCurrentThreadId          = kernel32Unlock.NewProc("GetCurrentThreadId")
	procGetUserObjectInfoW          = user32Unlock.NewProc("GetUserObjectInformationW")
	procSendInputUnlock             = user32Unlock.NewProc("SendInput")
	procGetSystemMetricsUnlock      = user32Unlock.NewProc("GetSystemMetrics")
	procVkKeyScanW                  = user32Unlock.NewProc("VkKeyScanW")
	procMapVirtualKeyWUnlock        = user32Unlock.NewProc("MapVirtualKeyW")
	procSetProcessDpiAwareCtxUnlock = user32Unlock.NewProc("SetProcessDpiAwarenessContext")
)

type securityAttributes struct {
	nLength              uint32
	lpSecurityDescriptor uintptr
	bInheritHandle       int32
}

type serviceTableEntryW struct {
	lpServiceName *uint16
	lpServiceProc uintptr
}

type startupInfoW struct {
	cb              uint32
	lpReserved      *uint16
	lpDesktop       *uint16
	lpTitle         *uint16
	dwX             uint32
	dwY             uint32
	dwXSize         uint32
	dwYSize         uint32
	dwXCountChars   uint32
	dwYCountChars   uint32
	dwFillAttribute uint32
	dwFlags         uint32
	wShowWindow     uint16
	cbReserved2     uint16
	lpReserved2     *byte
	hStdInput       uintptr
	hStdOutput      uintptr
	hStdError       uintptr
}

type processInfo struct {
	hProcess    uintptr
	hThread     uintptr
	dwProcessId uint32
	dwThreadId  uint32
}

type winMouseInputU struct {
	Type uint32
	_    uint32
	Mi   struct {
		Dx          int32
		Dy          int32
		MouseData   uint32
		DwFlags     uint32
		Time        uint32
		DwExtraInfo uintptr
	}
}

type winKeybdInputU struct {
	Type uint32
	_    uint32
	Ki   struct {
		WVk         uint16
		WScan       uint16
		DwFlags     uint32
		Time        uint32
		DwExtraInfo uintptr
	}
	_ [8]byte
}

var (
	_ [40]byte = [unsafe.Sizeof(winMouseInputU{})]byte{}
	_ [40]byte = [unsafe.Sizeof(winKeybdInputU{})]byte{}
)

var (
	svcMu         sync.Mutex
	svcStopCancel context.CancelFunc
	svcStatusH    uintptr
	svcRootCtx    context.Context
)

func agentPipeName(sessionID uint32) string {
	return fmt.Sprintf(`\\.\pipe\MiniKVM_Agent_%d`, sessionID)
}

// RunWindowsService runs MiniKVMHelper as a Windows SCM LocalSystem service.
func RunWindowsService(ctx context.Context) error {
	svcMu.Lock()
	svcRootCtx = ctx
	svcMu.Unlock()

	namePtr, _ := syscall.UTF16PtrFromString(winServiceName)
	table := [2]serviceTableEntryW{
		{
			lpServiceName: namePtr,
			lpServiceProc: syscall.NewCallback(winServiceMain),
		},
		{},
	}
	r, _, err := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	if r == 0 {
		return fmt.Errorf("StartServiceCtrlDispatcherW failed: %w", err)
	}
	return nil
}

func setSCMStatus(h uintptr, state, accept uint32) {
	if h == 0 {
		return
	}
	st := serviceStatus{
		dwServiceType:      serviceWin32OwnProcess,
		dwCurrentState:     state,
		dwControlsAccepted: accept,
	}
	procSetServiceStatus.Call(h, uintptr(unsafe.Pointer(&st)))
}

func winServiceCtrlHandler(ctrl uint32, _ uint32, _ uintptr, _ uintptr) uintptr {
	switch ctrl {
	case serviceControlStop, serviceCtrlShutdown:
		svcMu.Lock()
		h := svcStatusH
		cancel := svcStopCancel
		svcMu.Unlock()
		setSCMStatus(h, serviceStopPending, 0)
		if cancel != nil {
			cancel()
		}
		return 0
	}
	return 0
}

func winServiceMain(_ uint32, _ uintptr) uintptr {
	namePtr, _ := syscall.UTF16PtrFromString(winServiceName)
	h, _, _ := procRegisterServiceCtrlHandlerW.Call(
		uintptr(unsafe.Pointer(namePtr)),
		syscall.NewCallback(winServiceCtrlHandler),
		0,
	)
	if h == 0 {
		return 0
	}

	svcMu.Lock()
	parentCtx := svcRootCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	svcStatusH = h
	svcStopCancel = cancel
	svcMu.Unlock()

	setSCMStatus(h, serviceStartPending, 0)
	setSCMStatus(h, serviceRunning, serviceAcceptStop|serviceAcceptShutdown)

	// 允许 SYSTEM、管理员以及本机交互式用户连接，拒绝网络匿名访问。
	const helperSDDL = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)"
	servePipeLoop(ctx, helperPipeName, helperSDDL, handleServiceRequest)

	setSCMStatus(h, serviceStopped, 0)
	return 0
}

func handleServiceRequest(req helperRequest) helperResponse {
	switch req.Op {
	case "ping":
		return helperResponse{
			OK:      true,
			HasCred: hasCredentialDirect(),
			Locked:  isConsoleSessionLocked(),
		}
	case "save_cred":
		if err := saveCredentialDirect(req.Secret); err != nil {
			return helperResponse{OK: false, Error: err.Error()}
		}
		return helperResponse{OK: true, HasCred: true}
	case "clear_cred":
		if err := clearCredentialDirect(); err != nil {
			return helperResponse{OK: false, Error: err.Error()}
		}
		return helperResponse{OK: true, HasCred: false}
	case "unlock", "input":
		return forwardToActiveSessionAgent(req)
	default:
		return helperResponse{OK: false, Error: "unknown op"}
	}
}

func activeConsoleSessionID() (uint32, bool) {
	sid, _, _ := procWTSGetActiveConsoleSessID.Call()
	id := uint32(sid)
	if id == 0xFFFFFFFF {
		return 0, false
	}
	return id, true
}

func isConsoleSessionLocked() bool {
	sid, ok := activeConsoleSessionID()
	if !ok || procWTSQuerySessionInfoW.Find() != nil {
		return false
	}
	var buf uintptr
	var bytes uint32
	r, _, _ := procWTSQuerySessionInfoW.Call(
		wtsCurrentServerHandle,
		uintptr(sid),
		wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&bytes)),
	)
	if r == 0 || buf == 0 {
		return false
	}
	defer procWTSFreeMemory.Call(buf)
	if bytes >= uint32(unsafe.Sizeof(wtsInfoExHeader{})) {
		hdr := (*wtsInfoExHeader)(unsafe.Pointer(buf))
		if hdr.Level == 1 && hdr.SessionFlags == wtsSessionStateLock {
			return true
		}
	}
	return false
}

var agentLaunchMu sync.Mutex

func forwardToActiveSessionAgent(req helperRequest) helperResponse {
	sid, ok := activeConsoleSessionID()
	if !ok {
		return helperResponse{OK: false, Error: "未检测到活动的物理控制台会话"}
	}
	pipe := agentPipeName(sid)
	timeout := 300 * time.Millisecond
	if req.Op == "unlock" {
		timeout = 7 * time.Second
	}
	if resp, err := callPipe(pipe, req, timeout); err == nil {
		return resp
	}

	// 若目标物理会话内代理尚未运行，由 SYSTEM 服务通过 CreateProcessAsUserW 注入拉起。
	agentLaunchMu.Lock()
	if resp, err := callPipe(pipe, req, 200*time.Millisecond); err == nil {
		agentLaunchMu.Unlock()
		return resp
	}
	err := spawnSecureAgentInSession(sid)
	agentLaunchMu.Unlock()
	if err != nil {
		return helperResponse{OK: false, Error: fmt.Sprintf("启动安全桌面代理失败: %v", err)}
	}

	// 等待代理管道路由就绪后重试转发。
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if resp, err := callPipe(pipe, req, timeout); err == nil {
			return resp
		}
		time.Sleep(80 * time.Millisecond)
	}
	return helperResponse{OK: false, Error: "连接安全桌面代理超时"}
}

func spawnSecureAgentInSession(sessionID uint32) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	curProc, _, _ := procGetCurrentProcessUnlock.Call()
	var hTok uintptr
	r, _, oerr := procOpenProcessToken.Call(curProc, tokenAllAccess, uintptr(unsafe.Pointer(&hTok)))
	if r == 0 || hTok == 0 {
		return fmt.Errorf("OpenProcessToken: %w", oerr)
	}
	defer procCloseHandleUnlock.Call(hTok)

	var hDup uintptr
	r, _, derr := procDuplicateTokenEx.Call(
		hTok,
		maximumAllowed,
		0,
		securityIdent,
		tokenPrimary,
		uintptr(unsafe.Pointer(&hDup)),
	)
	if r == 0 || hDup == 0 {
		return fmt.Errorf("DuplicateTokenEx: %w", derr)
	}
	defer procCloseHandleUnlock.Call(hDup)

	sid := sessionID
	r, _, serr := procSetTokenInformation.Call(
		hDup,
		tokenSessionId,
		uintptr(unsafe.Pointer(&sid)),
		unsafe.Sizeof(sid),
	)
	if r == 0 {
		return fmt.Errorf("SetTokenInformation(TokenSessionId=%d): %w", sid, serr)
	}

	appPtr, _ := syscall.UTF16PtrFromString(exePath)
	cmdLine := fmt.Sprintf(`"%s" -secure-agent`, exePath)
	cmdBuf := utf16.Encode([]rune(cmdLine))
	cmdBuf = append(cmdBuf, 0)
	deskPtr, _ := syscall.UTF16PtrFromString(`winsta0\default`)

	var si startupInfoW
	si.cb = uint32(unsafe.Sizeof(si))
	si.lpDesktop = deskPtr
	var pi processInfo

	r, _, cerr := procCreateProcessAsUserW.Call(
		hDup,
		uintptr(unsafe.Pointer(appPtr)),
		uintptr(unsafe.Pointer(&cmdBuf[0])),
		0, 0,
		0,
		createNoWindow|normalPriorityClass,
		0, 0,
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if r == 0 {
		return fmt.Errorf("CreateProcessAsUserW: %w", cerr)
	}
	if pi.hThread != 0 {
		procCloseHandleUnlock.Call(pi.hThread)
	}
	if pi.hProcess != 0 {
		procCloseHandleUnlock.Call(pi.hProcess)
	}
	return nil
}

// RunWindowsSecureAgent runs inside the active physical console session under LocalSystem
// so OpenInputDesktop + SetThreadDesktop + SendInput work seamlessly on Winlogon and UAC.
func RunWindowsSecureAgent(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const dpiPerMonitorV2 = ^uintptr(3)
	if procSetProcessDpiAwareCtxUnlock.Find() == nil {
		procSetProcessDpiAwareCtxUnlock.Call(dpiPerMonitorV2)
	}

	pid, _, _ := procGetCurrentProcessId.Call()
	var mySession uint32
	procProcessIdToSessionId.Call(pid, uintptr(unsafe.Pointer(&mySession)))

	agentCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var lastActiveMu sync.Mutex
	lastActive := time.Now()
	touch := func() {
		lastActiveMu.Lock()
		lastActive = time.Now()
		lastActiveMu.Unlock()
	}

	// 无人使用超过 10 分钟或控制台切离本会话时自动回收退出。
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-agentCtx.Done():
				return
			case <-ticker.C:
				if sid, ok := activeConsoleSessionID(); ok && sid != mySession {
					cancel()
					return
				}
				lastActiveMu.Lock()
				idle := time.Since(lastActive)
				lastActiveMu.Unlock()
				if idle > 10*time.Minute {
					cancel()
					return
				}
			}
		}
	}()

	// 仅允许 SYSTEM 服务连接安全桌面代理管道。
	const agentSDDL = "D:(A;;GA;;;SY)"
	servePipeLoop(agentCtx, agentPipeName(mySession), agentSDDL, func(req helperRequest) helperResponse {
		touch()
		switch req.Op {
		case "unlock":
			if err := performWinlogonUnlock(); err != nil {
				return helperResponse{OK: false, Error: err.Error()}
			}
			return helperResponse{OK: true}
		case "input":
			if req.Input == nil {
				return helperResponse{OK: false, Error: "missing input"}
			}
			injectOnInputDesktop(*req.Input)
			return helperResponse{OK: true}
		default:
			return helperResponse{OK: false, Error: "unsupported op"}
		}
	})
	return nil
}

func attachToCurrentInputDesktop() (desktopName string, cleanup func(), err error) {
	tid, _, _ := procGetCurrentThreadId.Call()
	origDesk, _, _ := procGetThreadDesktop.Call(tid)

	hDesk, _, oerr := procOpenInputDesktopUnlock.Call(0, 0, maximumAllowed)
	if hDesk == 0 {
		return "", func() {}, fmt.Errorf("OpenInputDesktop: %w", oerr)
	}
	name := queryDesktopName(hDesk)
	r, _, serr := procSetThreadDesktop.Call(hDesk)
	if r == 0 {
		procCloseDesktopUnlock.Call(hDesk)
		return name, func() {}, fmt.Errorf("SetThreadDesktop(%s): %w", name, serr)
	}
	return name, func() {
		if origDesk != 0 {
			procSetThreadDesktop.Call(origDesk)
		}
		procCloseDesktopUnlock.Call(hDesk)
	}, nil
}

func queryDesktopName(hDesk uintptr) string {
	var buf [128]uint16
	var needed uint32
	r, _, _ := procGetUserObjectInfoW.Call(
		hDesk,
		uoiName,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)*2),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return ""
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(utf16.Decode(buf[:n]))
}

func isCurrentDesktopWinlogon() bool {
	hDesk, _, _ := procOpenInputDesktopUnlock.Call(0, 0, desktopReadObjects)
	if hDesk == 0 {
		return false
	}
	defer procCloseDesktopUnlock.Call(hDesk)
	return strings.EqualFold(queryDesktopName(hDesk), "Winlogon")
}

func performWinlogonUnlock() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if !isCurrentDesktopWinlogon() {
		return nil
	}
	secretBytes, err := readCredentialDirect()
	if err != nil {
		return errors.New("未找到本机加密保存的 Windows PIN/密码")
	}
	defer wipeBytes(secretBytes)

	// 唤醒可能休眠的显示器。
	procSetThreadExecutionState.Call(esDisplayRequired | esSystemRequired)

	name, cleanup, err := attachToCurrentInputDesktop()
	if err != nil {
		return err
	}
	cleanup()
	if !strings.EqualFold(name, "Winlogon") {
		return nil
	}

	// 微移鼠标并敲空格拉起 Windows 11 锁屏幕布进入 PIN/密码框。
	if _, cl, aerr := attachToCurrentInputDesktop(); aerr == nil {
		sendMouseDeltaRaw(2, 0)
		sendVKRaw(0x20, true) // VK_SPACE
		time.Sleep(25 * time.Millisecond)
		sendVKRaw(0x20, false)
		cl()
	}

	// 等待锁屏幕布动画完成与输入框获焦。
	for i := 0; i < 13; i++ {
		time.Sleep(50 * time.Millisecond)
		if !isCurrentDesktopWinlogon() {
			return nil
		}
	}

	// 重新绑定输入桌面并逐字符输入保存的 PIN/密码。
	name, cleanup, err = attachToCurrentInputDesktop()
	if err != nil {
		return err
	}
	defer cleanup()
	if !strings.EqualFold(name, "Winlogon") {
		return nil
	}

	runes := []rune(string(secretBytes))
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			// 首次输入若恰逢锁屏幕布尚未完全展开，先清理可能残留字符并稍作等待后重试一次。
			time.Sleep(600 * time.Millisecond)
			if !isCurrentDesktopWinlogon() {
				return nil
			}
		}

		// 清空输入框中可能残留的字符（Ctrl+A -> Backspace）。
		sendVKRaw(0xA2, true) // VK_LCONTROL
		time.Sleep(10 * time.Millisecond)
		sendVKRaw(0x41, true) // 'A'
		time.Sleep(12 * time.Millisecond)
		sendVKRaw(0x41, false)
		time.Sleep(10 * time.Millisecond)
		sendVKRaw(0xA2, false)
		time.Sleep(15 * time.Millisecond)
		sendVKRaw(0x08, true) // VK_BACK
		time.Sleep(15 * time.Millisecond)
		sendVKRaw(0x08, false)
		time.Sleep(40 * time.Millisecond)

		for _, ch := range runes {
			if !isCurrentDesktopWinlogon() {
				return nil
			}
			sendRuneToWinlogon(ch)
			time.Sleep(28 * time.Millisecond)
		}

		// Windows Hello PIN 输入最后一位后通常自动提交；稍等片刻若仍停在锁屏再补发回车（兼容密码模式）。
		for i := 0; i < 8; i++ {
			time.Sleep(50 * time.Millisecond)
			if !isCurrentDesktopWinlogon() {
				return nil
			}
		}
		sendVKRaw(0x0D, true) // VK_RETURN
		time.Sleep(25 * time.Millisecond)
		sendVKRaw(0x0D, false)

		for i := 0; i < 18; i++ {
			time.Sleep(100 * time.Millisecond)
			if !isCurrentDesktopWinlogon() {
				return nil
			}
		}
	}
	return errors.New("已输入 PIN/密码但 Windows 仍停留在锁屏界面，请确认凭据正确或切换为密码/PIN输入框")
}

func sendRuneToWinlogon(ch rune) {
	// 优先对数字和基础 ASCII 走真实虚拟键码，确保 Windows Hello PIN 框 100% 识别。
	if ch >= '0' && ch <= '9' {
		vk := uint16(ch)
		sendVKRaw(vk, true)
		time.Sleep(10 * time.Millisecond)
		sendVKRaw(vk, false)
		return
	}
	if ch >= 'a' && ch <= 'z' {
		vk := uint16(ch - 'a' + 'A')
		sendVKRaw(vk, true)
		time.Sleep(10 * time.Millisecond)
		sendVKRaw(vk, false)
		return
	}
	if ch >= 'A' && ch <= 'Z' {
		sendVKRaw(0xA0, true) // VK_LSHIFT
		time.Sleep(8 * time.Millisecond)
		sendVKRaw(uint16(ch), true)
		time.Sleep(10 * time.Millisecond)
		sendVKRaw(uint16(ch), false)
		time.Sleep(8 * time.Millisecond)
		sendVKRaw(0xA0, false)
		return
	}
	if ch < 0x80 && procVkKeyScanW.Find() == nil {
		res, _, _ := procVkKeyScanW.Call(uintptr(ch))
		signed := int16(res)
		if signed != -1 {
			vk := uint16(signed & 0xFF)
			shift := (signed >> 8) & 1
			if shift != 0 {
				sendVKRaw(0xA0, true)
				time.Sleep(6 * time.Millisecond)
			}
			sendVKRaw(vk, true)
			time.Sleep(10 * time.Millisecond)
			sendVKRaw(vk, false)
			if shift != 0 {
				time.Sleep(6 * time.Millisecond)
				sendVKRaw(0xA0, false)
			}
			return
		}
	}
	// 其余符号与非 ASCII 字符采用 KEYEVENTF_UNICODE。
	for _, u := range utf16.Encode([]rune{ch}) {
		var down, up winKeybdInputU
		down.Type = inputKeyboardU
		down.Ki.WScan = u
		down.Ki.DwFlags = keyUnicodeU
		up.Type = inputKeyboardU
		up.Ki.WScan = u
		up.Ki.DwFlags = keyUnicodeU | keyUpU
		procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&down)), unsafe.Sizeof(down))
		time.Sleep(8 * time.Millisecond)
		procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&up)), unsafe.Sizeof(up))
	}
}

func injectOnInputDesktop(msg SecureInputMsg) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, cleanup, err := attachToCurrentInputDesktop()
	if err != nil {
		return
	}
	defer cleanup()

	switch msg.Op {
	case "mouse_move":
		if msg.DX != 0 || msg.DY != 0 {
			sendMouseDeltaRaw(msg.DX, msg.DY)
		} else {
			sendMouseAbsRaw(msg.X, msg.Y)
		}
	case "mouse_btn":
		var flag uint32
		switch msg.Button {
		case 1:
			if msg.Down {
				flag = mouseLeftDownU
			} else {
				flag = mouseLeftUpU
			}
		case 2:
			if msg.Down {
				flag = mouseRightDownU
			} else {
				flag = mouseRightUpU
			}
		case 3:
			if msg.Down {
				flag = mouseMidDownU
			} else {
				flag = mouseMidUpU
			}
		}
		if flag != 0 {
			var in winMouseInputU
			in.Type = inputMouseU
			in.Mi.DwFlags = flag
			procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
	case "mouse_wheel":
		if msg.DY != 0 {
			var in winMouseInputU
			in.Type = inputMouseU
			in.Mi.DwFlags = mouseWheelU
			in.Mi.MouseData = uint32(msg.DY * 120)
			procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
		if msg.DX != 0 {
			var in winMouseInputU
			in.Type = inputMouseU
			in.Mi.DwFlags = mouseHWheelU
			in.Mi.MouseData = uint32(msg.DX * 120)
			procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		}
	case "key":
		sendVKRaw(msg.VK, msg.Down)
	}
}

func sendMouseDeltaRaw(dx, dy int32) {
	var in winMouseInputU
	in.Type = inputMouseU
	in.Mi.Dx = dx
	in.Mi.Dy = dy
	in.Mi.DwFlags = mouseMoveU
	procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendMouseAbsRaw(x, y int32) {
	vLeft, _, _ := procGetSystemMetricsUnlock.Call(smXVirtualScreenU)
	vTop, _, _ := procGetSystemMetricsUnlock.Call(smYVirtualScreenU)
	vW, _, _ := procGetSystemMetricsUnlock.Call(smCXVirtualScreenU)
	vH, _, _ := procGetSystemMetricsUnlock.Call(smCYVirtualScreenU)
	if int32(vW) <= 1 || int32(vH) <= 1 {
		return
	}
	nx := int32(float64(x-int32(vLeft)) * 65535.0 / float64(int32(vW)-1))
	ny := int32(float64(y-int32(vTop)) * 65535.0 / float64(int32(vH)-1))
	var in winMouseInputU
	in.Type = inputMouseU
	in.Mi.Dx = nx
	in.Mi.Dy = ny
	in.Mi.DwFlags = mouseMoveU | mouseAbsU | mouseVDeskU
	procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendVKRaw(vk uint16, down bool) {
	var flags uint32
	if !down {
		flags |= keyUpU
	}
	switch vk {
	case 0x25, 0x26, 0x27, 0x28, 0x24, 0x23, 0x21, 0x22, 0x2E, 0xA3, 0xA5, 0x5B, 0x5C:
		flags |= keyExtU
	}
	var scan uint16
	if procMapVirtualKeyWUnlock.Find() == nil {
		s, _, _ := procMapVirtualKeyWUnlock.Call(uintptr(vk), 0) // MAPVK_VK_TO_VSC
		scan = uint16(s & 0xFF)
	}
	var in winKeybdInputU
	in.Type = inputKeyboardU
	in.Ki.WVk = vk
	in.Ki.WScan = scan
	in.Ki.DwFlags = flags
	procSendInputUnlock.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func servePipeLoop(ctx context.Context, pipeName, sddl string, handler func(helperRequest) helperResponse) {
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return
	}

	var saPtr uintptr
	var sd uintptr
	if sddl != "" && procConvertStringSDToSDW.Find() == nil {
		sddlPtr, _ := syscall.UTF16PtrFromString(sddl)
		if r, _, _ := procConvertStringSDToSDW.Call(uintptr(unsafe.Pointer(sddlPtr)), 1, uintptr(unsafe.Pointer(&sd)), 0); r != 0 && sd != 0 {
			defer procLocalFreeUnlock.Call(sd)
			sa := securityAttributes{
				nLength:              uint32(unsafe.Sizeof(securityAttributes{})),
				lpSecurityDescriptor: sd,
			}
			saPtr = uintptr(unsafe.Pointer(&sa))
		}
	}

	// 退出时用一次空连接唤醒阻塞在 ConnectNamedPipe 的循环。
	go func() {
		<-ctx.Done()
		_, _ = callPipe(pipeName, helperRequest{Op: "ping"}, 200*time.Millisecond)
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		h, _, _ := procCreateNamedPipeW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			pipeAccessDuplex,
			pipeTypeByte|pipeReadModeByte|pipeWait,
			pipeUnlimitedInstances,
			4096,
			4096,
			0,
			saPtr,
		)
		if h == uintptr(syscall.InvalidHandle) || h == 0 {
			time.Sleep(150 * time.Millisecond)
			continue
		}
		r, _, cerr := procConnectNamedPipe.Call(h, 0)
		if r == 0 {
			if errno, ok := cerr.(syscall.Errno); !ok || errno != errorPipeConnected {
				procCloseHandleUnlock.Call(h)
				continue
			}
		}
		if ctx.Err() != nil {
			procDisconnectNamedPipe.Call(h)
			procCloseHandleUnlock.Call(h)
			return
		}
		line, rerr := readLineHandle(h)
		if rerr == nil && len(line) > 0 {
			var req helperRequest
			var resp helperResponse
			if err := json.Unmarshal(line, &req); err != nil {
				resp = helperResponse{OK: false, Error: "bad request"}
			} else {
				resp = handler(req)
			}
			b, _ := json.Marshal(resp)
			b = append(b, '\n')
			_ = writeAllHandle(h, b)
			procFlushFileBuffers.Call(h)
		}
		procDisconnectNamedPipe.Call(h)
		procCloseHandleUnlock.Call(h)
	}
}
