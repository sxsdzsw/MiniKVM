//go:build !windows && !darwin

package clip

import "minikvm/internal/proto"

func ClipboardSeq() int64 { return 0 }

func ReadLocalClipboard() (Snapshot, bool) {
	return Snapshot{}, false
}

func WriteLocalClipboard(_ proto.ClipKind, _ []byte, _ []string) error {
	return nil
}
