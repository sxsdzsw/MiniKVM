//go:build darwin

package unlock

/*
#cgo LDFLAGS: -framework Security -framework CoreGraphics -framework CoreFoundation -framework IOKit -framework ApplicationServices -framework Foundation
#include <stdlib.h>

extern int mk_unlock_save_password(const char *pwd);
extern int mk_unlock_has_password(void);
extern int mk_unlock_clear_password(void);
extern int mk_unlock_is_locked(void);
extern int mk_unlock_perform(void);
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"unsafe"
)

func platformStatus() Status {
	return Status{
		Supported:        true,
		HasCredential:    C.mk_unlock_has_password() != 0,
		ServiceInstalled: true,
		ServiceRunning:   true,
		SecureDesktopOK:  true,
		Locked:           C.mk_unlock_is_locked() != 0,
	}
}

func platformHasCredential() bool {
	return C.mk_unlock_has_password() != 0
}

func platformIsScreenLocked() bool {
	return C.mk_unlock_is_locked() != 0
}

func platformSaveCredential(secret string) error {
	cs := C.CString(secret)
	defer func() {
		// 释放前擦除 C 字符串内存，防止明文残留堆中。
		buf := unsafe.Slice((*byte)(unsafe.Pointer(cs)), len(secret))
		wipeBytes(buf)
		C.free(unsafe.Pointer(cs))
	}()
	if rc := C.mk_unlock_save_password(cs); rc != 0 {
		return fmt.Errorf("写入 macOS 钥匙串失败 (OSStatus=%d)", int(rc))
	}
	return nil
}

func platformClearCredential() error {
	if rc := C.mk_unlock_clear_password(); rc != 0 {
		return fmt.Errorf("清除 macOS 钥匙串失败 (OSStatus=%d)", int(rc))
	}
	return nil
}

func platformUnlock(_ string) error {
	rc := int(C.mk_unlock_perform())
	switch rc {
	case 0:
		return nil
	case 1:
		return errors.New("未找到 macOS 钥匙串中的登录密码")
	case 2:
		return errors.New("未授予 macOS 辅助功能权限，无法自动输入解锁密码")
	case 3:
		return errors.New("已发送登录密码但屏幕仍处于锁定状态，请确认保存的登录密码正确")
	default:
		return fmt.Errorf("macOS 自动解锁失败 (code=%d)", rc)
	}
}

// InstallService / UninstallService are Windows-only operations.
func InstallService() error {
	return errors.New("macOS 无需安装系统服务，直接保存登录密码即可自动解锁")
}

func UninstallService() error {
	return errors.New("macOS 无 Windows 后台服务")
}

func IsScreenLocked() bool {
	return platformIsScreenLocked()
}

func TryForwardSecureInput(_ SecureInputMsg) bool {
	return false
}

func RunWindowsService(_ context.Context) error {
	return errors.New("unsupported on darwin")
}

func RunWindowsSecureAgent(_ context.Context) error {
	return errors.New("unsupported on darwin")
}
