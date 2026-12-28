//go:build !darwin && !windows

package dnd

func ResolveDropDirAt(_, _ float64) (string, bool) {
	return "", false
}
