//go:build !windows && !darwin

package clip

import "minikvm/internal/proto"

func ReadLocalClipboard() (Snapshot, bool) {
	return Snapshot{}, false
}

func WriteLocalClipboard(_ proto.ClipKind, _ []byte, _ []string) error {
	return nil
}
