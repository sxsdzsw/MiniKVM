//go:build !darwin && !windows

package unlock

import (
	"context"
	"errors"
)

func platformStatus() Status                  { return Status{} }
func platformHasCredential() bool             { return false }
func platformIsScreenLocked() bool            { return false }
func platformSaveCredential(_ string) error   { return errors.New("unsupported platform") }
func platformClearCredential() error          { return nil }
func platformUnlock(_ string) error           { return errors.New("unsupported platform") }
func InstallService() error                   { return errors.New("unsupported platform") }
func UninstallService() error                 { return errors.New("unsupported platform") }
func IsScreenLocked() bool                    { return false }
func TryForwardSecureInput(_ SecureInputMsg) bool { return false }
func RunWindowsService(_ context.Context) error   { return errors.New("unsupported platform") }
func RunWindowsSecureAgent(_ context.Context) error { return errors.New("unsupported platform") }
