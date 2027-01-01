//go:build windows

package unlock

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	winServiceName        = "MiniKVMHelper"
	winServiceDisplayName = "MiniKVM Lock Screen & Auto-Unlock Helper"
	helperPipeName        = `\\.\pipe\MiniKVM_Helper_v1`

	cryptProtectUIForbidden  = 0x01
	cryptProtectLocalMachine = 0x04

	wtsCurrentServerHandle = 0
	wtsCurrentSession      = ^uintptr(0) // (DWORD)-1
	wtsSessionInfoEx       = 25
	wtsSessionStateLock    = 0

	scManagerConnect       = 0x0001
	scManagerCreateService = 0x0002
	scManagerAllAccess     = 0xF003F
	serviceQueryStatus     = 0x0004
	serviceStart           = 0x0010
	serviceStop            = 0x0020
	serviceAllAccess       = 0xF01FF
	serviceWin32OwnProcess = 0x00000010
	serviceAutoStart       = 0x00000002
	serviceErrorNormal     = 0x00000001
	serviceRunning         = 0x00000004
	serviceStopped         = 0x00000001
	serviceControlStop     = 0x00000001

	desktopReadObjects = 0x0001
	errorAccessDenied  = 5
)

var (
	crypt32Unlock   = syscall.NewLazyDLL("crypt32.dll")
	kernel32Unlock  = syscall.NewLazyDLL("kernel32.dll")
	advapi32Unlock  = syscall.NewLazyDLL("advapi32.dll")
	user32Unlock    = syscall.NewLazyDLL("user32.dll")
	shell32Unlock   = syscall.NewLazyDLL("shell32.dll")
	wtsapi32Unlock  = syscall.NewLazyDLL("wtsapi32.dll")

	procCryptProtectData       = crypt32Unlock.NewProc("CryptProtectData")
	procCryptUnprotectData     = crypt32Unlock.NewProc("CryptUnprotectData")
	procLocalFreeUnlock        = kernel32Unlock.NewProc("LocalFree")
	procWaitNamedPipeW         = kernel32Unlock.NewProc("WaitNamedPipeW")
	procCreateFileWUnlock      = kernel32Unlock.NewProc("CreateFileW")
	procReadFileUnlock         = kernel32Unlock.NewProc("ReadFile")
	procWriteFileUnlock        = kernel32Unlock.NewProc("WriteFile")
	procCloseHandleUnlock      = kernel32Unlock.NewProc("CloseHandle")
	procOpenSCManagerW         = advapi32Unlock.NewProc("OpenSCManagerW")
	procOpenServiceW           = advapi32Unlock.NewProc("OpenServiceW")
	procCreateServiceW         = advapi32Unlock.NewProc("CreateServiceW")
	procChangeServiceConfigW   = advapi32Unlock.NewProc("ChangeServiceConfigW")
	procStartServiceW          = advapi32Unlock.NewProc("StartServiceW")
	procControlService         = advapi32Unlock.NewProc("ControlService")
	procDeleteService          = advapi32Unlock.NewProc("DeleteService")
	procQueryServiceStatus     = advapi32Unlock.NewProc("QueryServiceStatus")
	procCloseServiceHandle     = advapi32Unlock.NewProc("CloseServiceHandle")
	procOpenInputDesktopUnlock = user32Unlock.NewProc("OpenInputDesktop")
	procCloseDesktopUnlock     = user32Unlock.NewProc("CloseDesktop")
	procShellExecuteWUnlock    = shell32Unlock.NewProc("ShellExecuteW")
	procWTSQuerySessionInfoW   = wtsapi32Unlock.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory          = wtsapi32Unlock.NewProc("WTSFreeMemory")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

type serviceStatus struct {
	dwServiceType             uint32
	dwCurrentState            uint32
	dwControlsAccepted        uint32
	dwWin32ExitCode           uint32
	dwServiceSpecificExitCode uint32
	dwCheckPoint              uint32
	dwWaitHint                uint32
}

// wtsInfoExHeader matches the leading fields of Windows WTSINFOEXW (64-bit aligned).
// In WTSINFOEXW, DWORD Level (4B) is followed by an 8-byte-aligned union WTSINFOEX_LEVEL_W
// (which contains LARGE_INTEGER timestamps), introducing 4 bytes of padding before SessionId.
type wtsInfoExHeader struct {
	Level        uint32
	_            uint32
	SessionId    uint32
	SessionState uint32
	SessionFlags int32
}

type helperRequest struct {
	Op     string          `json:"op"`
	Secret string          `json:"secret,omitempty"`
	Input  *SecureInputMsg `json:"input,omitempty"`
}

type helperResponse struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Locked  bool   `json:"locked,omitempty"`
	HasCred bool   `json:"has_cred,omitempty"`
}

var (
	helperProbeMu    sync.Mutex
	helperProbeAt    time.Time
	helperProbeAlive bool
)

func credentialFilePath() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "MiniKVM", "unlock.dpapi")
}

func encryptDPAPILocalMachine(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty secret")
	}
	in := dataBlob{
		cbData: uint32(len(plain)),
		pbData: &plain[0],
	}
	var out dataBlob
	r, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		uintptr(cryptProtectLocalMachine|cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 || out.pbData == nil || out.cbData == 0 {
		return nil, fmt.Errorf("CryptProtectData failed: %w", err)
	}
	defer procLocalFreeUnlock.Call(uintptr(unsafe.Pointer(out.pbData)))

	dst := make([]byte, out.cbData)
	copy(dst, unsafe.Slice(out.pbData, out.cbData))
	return dst, nil
}

func decryptDPAPILocalMachine(cipher []byte) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, errors.New("empty cipher")
	}
	in := dataBlob{
		cbData: uint32(len(cipher)),
		pbData: &cipher[0],
	}
	var out dataBlob
	r, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 || out.pbData == nil || out.cbData == 0 {
		return nil, fmt.Errorf("CryptUnprotectData failed: %w", err)
	}
	defer func() {
		raw := unsafe.Slice(out.pbData, out.cbData)
		wipeBytes(raw)
		procLocalFreeUnlock.Call(uintptr(unsafe.Pointer(out.pbData)))
	}()

	dst := make([]byte, out.cbData)
	copy(dst, unsafe.Slice(out.pbData, out.cbData))
	return dst, nil
}

func saveCredentialDirect(secret string) error {
	raw := []byte(secret)
	defer wipeBytes(raw)

	enc, err := encryptDPAPILocalMachine(raw)
	if err != nil {
		return err
	}
	p := credentialFilePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, enc, 0o600)
}

func clearCredentialDirect() error {
	err := os.Remove(credentialFilePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func hasCredentialDirect() bool {
	info, err := os.Stat(credentialFilePath())
	return err == nil && !info.IsDir() && info.Size() > 0
}

func readCredentialDirect() ([]byte, error) {
	enc, err := os.ReadFile(credentialFilePath())
	if err != nil {
		return nil, err
	}
	return decryptDPAPILocalMachine(enc)
}

func queryServiceState() (installed, running bool) {
	scm, _, _ := procOpenSCManagerW.Call(0, 0, scManagerConnect)
	if scm == 0 {
		return false, false
	}
	defer procCloseServiceHandle.Call(scm)

	namePtr, _ := syscall.UTF16PtrFromString(winServiceName)
	svc, _, _ := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(namePtr)), serviceQueryStatus)
	if svc == 0 {
		return false, false
	}
	defer procCloseServiceHandle.Call(svc)

	var st serviceStatus
	r, _, _ := procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
	if r == 0 {
		return true, false
	}
	return true, st.dwCurrentState == serviceRunning
}

func platformStatus() Status {
	installed, running := queryServiceState()
	hasCred := hasCredentialDirect()
	locked := platformIsScreenLocked()
	secureOK := false
	if running {
		if resp, err := callPipe(helperPipeName, helperRequest{Op: "ping"}, 400*time.Millisecond); err == nil && resp.OK {
			secureOK = true
			if resp.HasCred {
				hasCred = true
			}
			if resp.Locked {
				locked = true
			}
		}
	}
	return Status{
		Supported:        true,
		HasCredential:    hasCred,
		ServiceInstalled: installed,
		ServiceRunning:   running,
		SecureDesktopOK:  secureOK,
		Locked:           locked,
	}
}

func platformHasCredential() bool {
	if hasCredentialDirect() {
		return true
	}
	resp, err := callPipe(helperPipeName, helperRequest{Op: "ping"}, 300*time.Millisecond)
	return err == nil && resp.OK && resp.HasCred
}

// IsScreenLocked checks WTS session lock state and secure desktop access.
func IsScreenLocked() bool {
	return platformIsScreenLocked()
}

func platformIsScreenLocked() bool {
	if procWTSQuerySessionInfoW.Find() == nil {
		var buf uintptr
		var bytes uint32
		r, _, _ := procWTSQuerySessionInfoW.Call(
			wtsCurrentServerHandle,
			wtsCurrentSession,
			wtsSessionInfoEx,
			uintptr(unsafe.Pointer(&buf)),
			uintptr(unsafe.Pointer(&bytes)),
		)
		if r != 0 && buf != 0 {
			defer procWTSFreeMemory.Call(buf)
			if bytes >= uint32(unsafe.Sizeof(wtsInfoExHeader{})) {
				hdr := (*wtsInfoExHeader)(unsafe.Pointer(buf))
				if hdr.Level == 1 && hdr.SessionFlags == wtsSessionStateLock {
					return true
				}
			}
		}
	}
	return false
}

// IsSecureDesktopActive returns true when normal user desktop cannot open the active input desktop
// (such as Windows Lock Screen / Winlogon or UAC secure prompt).
func IsSecureDesktopActive() bool {
	if platformIsScreenLocked() {
		return true
	}
	hDesk, _, err := procOpenInputDesktopUnlock.Call(0, 0, desktopReadObjects)
	if hDesk != 0 {
		procCloseDesktopUnlock.Call(hDesk)
		return false
	}
	if errno, ok := err.(syscall.Errno); ok && errno == errorAccessDenied {
		return true
	}
	return false
}

func platformSaveCredential(secret string) error {
	// 若 SYSTEM 后台服务在运行，优先交由服务以受保护权限落盘；否则本机直接 DPAPI 加密写入。
	if resp, err := callPipe(helperPipeName, helperRequest{Op: "save_cred", Secret: secret}, 1500*time.Millisecond); err == nil && resp.OK {
		return nil
	}
	return saveCredentialDirect(secret)
}

func platformClearCredential() error {
	if resp, err := callPipe(helperPipeName, helperRequest{Op: "clear_cred"}, 1500*time.Millisecond); err == nil && resp.OK {
		return nil
	}
	return clearCredentialDirect()
}

func platformUnlock(_ string) error {
	resp, err := callPipe(helperPipeName, helperRequest{Op: "unlock"}, 8*time.Second)
	if err != nil {
		return errors.New("Windows 锁屏解锁服务未运行，请在设置中点击「安装锁屏解锁服务」")
	}
	if !resp.OK {
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		return errors.New("Windows 自动解锁失败")
	}
	return nil
}

// TryForwardSecureInput routes mouse/keyboard events to the SYSTEM secure-desktop helper
// only when the machine is locked or showing a UAC prompt.
func TryForwardSecureInput(msg SecureInputMsg) bool {
	if !IsSecureDesktopActive() {
		return false
	}
	now := time.Now()
	helperProbeMu.Lock()
	recentlyChecked := now.Sub(helperProbeAt) < 2*time.Second
	alive := helperProbeAlive
	helperProbeMu.Unlock()

	if recentlyChecked && !alive {
		return false
	}
	resp, err := callPipe(helperPipeName, helperRequest{Op: "input", Input: &msg}, 250*time.Millisecond)
	ok := err == nil && resp.OK
	helperProbeMu.Lock()
	helperProbeAt = now
	helperProbeAlive = ok
	helperProbeMu.Unlock()
	return ok
}

// InstallService installs and starts MiniKVMHelper as a LocalSystem auto-start service.
// Automatically triggers UAC elevation if called from a non-elevated process.
func InstallService() error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	if err := installServiceDirect(exePath); err == nil {
		return nil
	} else if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return err
	}

	// 普通用户权限，使用 ShellExecuteW("runas") 触发一次 UAC 提权完成安装。
	if err := runElevatedFlag(exePath, "-install-service"); err != nil {
		return err
	}
	for i := 0; i < 15; i++ {
		time.Sleep(250 * time.Millisecond)
		if installed, running := queryServiceState(); installed && running {
			return nil
		}
	}
	installed, running := queryServiceState()
	if installed && running {
		return nil
	}
	if installed {
		return errors.New("服务已安装但尚未启动，请稍候刷新或以管理员权限重试")
	}
	return errors.New("需要管理员权限安装服务（UAC 已取消或失败）")
}

// UninstallService stops and removes MiniKVMHelper service.
func UninstallService() error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	if err := uninstallServiceDirect(); err == nil {
		return nil
	} else if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return err
	}

	if err := runElevatedFlag(exePath, "-uninstall-service"); err != nil {
		return err
	}
	for i := 0; i < 12; i++ {
		time.Sleep(250 * time.Millisecond)
		if installed, _ := queryServiceState(); !installed {
			return nil
		}
	}
	if installed, _ := queryServiceState(); !installed {
		return nil
	}
	return errors.New("卸载服务失败或 UAC 被取消")
}

func runElevatedFlag(exePath, arg string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exePath)
	params, _ := syscall.UTF16PtrFromString(arg)
	ret, _, _ := procShellExecuteWUnlock.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0,
		0, // SW_HIDE
	)
	if ret <= 32 {
		return fmt.Errorf("提权启动失败 (code=%d)", ret)
	}
	return nil
}

func helperBinaryPath() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "MiniKVM", "MiniKVMHelper.exe")
}

func stageHelperBinary(srcExe string) (string, error) {
	dst := helperBinaryPath()
	if strings.EqualFold(filepath.Clean(srcExe), filepath.Clean(dst)) {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	data, err := os.ReadFile(srcExe)
	if err != nil {
		return "", err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

func stopServiceIfRunning(svc uintptr) {
	var st serviceStatus
	r, _, _ := procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
	if r == 0 || st.dwCurrentState == serviceStopped {
		return
	}
	procControlService.Call(svc, serviceControlStop, uintptr(unsafe.Pointer(&st)))
	for i := 0; i < 20; i++ {
		procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
		if st.dwCurrentState == serviceStopped {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func installServiceDirect(exePath string) error {
	scm, _, err := procOpenSCManagerW.Call(0, 0, scManagerAllAccess)
	if scm == 0 {
		return err
	}
	defer procCloseServiceHandle.Call(scm)

	namePtr, _ := syscall.UTF16PtrFromString(winServiceName)
	dispPtr, _ := syscall.UTF16PtrFromString(winServiceDisplayName)

	svc, _, _ := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(namePtr)), serviceAllAccess)
	if svc != 0 {
		// 先停止旧服务，再把新版二进制复制到稳定目录 %ProgramData%\MiniKVM\MiniKVMHelper.exe，
		// 避免服务直接占用桌面 exe 导致无法覆盖更新或移动文件后服务无法启动。
		stopServiceIfRunning(svc)
	}

	serviceExe := exePath
	if staged, serr := stageHelperBinary(exePath); serr == nil {
		serviceExe = staged
	}
	binCmd := fmt.Sprintf(`"%s" -service`, serviceExe)
	binPtr, _ := syscall.UTF16PtrFromString(binCmd)

	if svc == 0 {
		var cerr error
		svc, _, cerr = procCreateServiceW.Call(
			scm,
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(unsafe.Pointer(dispPtr)),
			serviceAllAccess,
			serviceWin32OwnProcess,
			serviceAutoStart,
			serviceErrorNormal,
			uintptr(unsafe.Pointer(binPtr)),
			0, 0, 0, 0, 0,
		)
		if svc == 0 {
			return fmt.Errorf("CreateServiceW failed: %w", cerr)
		}
	} else {
		// 更新可执行路径并确保为自动启动。
		procChangeServiceConfigW.Call(
			svc,
			serviceWin32OwnProcess,
			serviceAutoStart,
			serviceErrorNormal,
			uintptr(unsafe.Pointer(binPtr)),
			0, 0, 0, 0, 0,
			uintptr(unsafe.Pointer(dispPtr)),
		)
	}
	defer procCloseServiceHandle.Call(svc)

	var st serviceStatus
	procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
	if st.dwCurrentState == serviceRunning {
		return nil
	}
	r, _, serr := procStartServiceW.Call(svc, 0, 0)
	if r == 0 {
		// ERROR_SERVICE_ALREADY_RUNNING (1056) 视作成功
		if errno, ok := serr.(syscall.Errno); !ok || errno != 1056 {
			return fmt.Errorf("StartServiceW failed: %w", serr)
		}
	}
	return nil
}

func uninstallServiceDirect() error {
	scm, _, err := procOpenSCManagerW.Call(0, 0, scManagerAllAccess)
	if scm == 0 {
		return err
	}
	defer procCloseServiceHandle.Call(scm)

	namePtr, _ := syscall.UTF16PtrFromString(winServiceName)
	svc, _, oerr := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(namePtr)), serviceAllAccess)
	if svc == 0 {
		if errno, ok := oerr.(syscall.Errno); ok && errno == 1060 { // ERROR_SERVICE_DOES_NOT_EXIST
			return nil
		}
		return oerr
	}
	defer procCloseServiceHandle.Call(svc)

	var st serviceStatus
	procControlService.Call(svc, serviceControlStop, uintptr(unsafe.Pointer(&st)))
	for i := 0; i < 12; i++ {
		procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
		if st.dwCurrentState == serviceStopped {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	r, _, derr := procDeleteService.Call(svc)
	if r == 0 {
		return fmt.Errorf("DeleteService failed: %w", derr)
	}
	return nil
}

func callPipe(pipeName string, req helperRequest, waitTimeout time.Duration) (helperResponse, error) {
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return helperResponse{}, err
	}
	ms := uint32(waitTimeout.Milliseconds())
	if ms == 0 {
		ms = 300
	}
	procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(ms))

	const (
		genericRead  = 0x80000000
		genericWrite = 0x40000000
		openExisting = 3
	)
	h, _, cerr := procCreateFileWUnlock.Call(
		uintptr(unsafe.Pointer(namePtr)),
		genericRead|genericWrite,
		0, 0,
		openExisting,
		0, 0,
	)
	if h == uintptr(syscall.InvalidHandle) || h == 0 {
		return helperResponse{}, cerr
	}
	defer procCloseHandleUnlock.Call(h)

	payload, err := json.Marshal(req)
	if err != nil {
		return helperResponse{}, err
	}
	payload = append(payload, '\n')
	if err := writeAllHandle(h, payload); err != nil {
		return helperResponse{}, err
	}

	line, err := readLineHandle(h)
	if err != nil {
		return helperResponse{}, err
	}
	var resp helperResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return helperResponse{}, err
	}
	return resp, nil
}

func writeAllHandle(h uintptr, data []byte) error {
	for len(data) > 0 {
		var written uint32
		r, _, err := procWriteFileUnlock.Call(
			h,
			uintptr(unsafe.Pointer(&data[0])),
			uintptr(len(data)),
			uintptr(unsafe.Pointer(&written)),
			0,
		)
		if r == 0 {
			return err
		}
		data = data[written:]
	}
	return nil
}

type handleReader struct {
	h uintptr
}

func (hr handleReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var n uint32
	r, _, err := procReadFileUnlock.Call(
		hr.h,
		uintptr(unsafe.Pointer(&p[0])),
		uintptr(len(p)),
		uintptr(unsafe.Pointer(&n)),
		0,
	)
	if r == 0 {
		return int(n), err
	}
	return int(n), nil
}

func readLineHandle(h uintptr) ([]byte, error) {
	br := bufio.NewReaderSize(handleReader{h: h}, 4096)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	return line, nil
}
