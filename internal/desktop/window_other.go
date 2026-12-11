//go:build !windows

package desktop

// OpenAppWindow is a no-op on non-Windows hosts where the master is not run.
func OpenAppWindow(_ string) {}
