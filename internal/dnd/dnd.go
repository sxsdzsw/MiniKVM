package dnd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"minikvm/internal/proto"
)

// Payload holds locally captured or staged cross-screen drag-and-drop content.
type Payload struct {
	Kind  proto.ClipKind // files | text | image
	Files []string       // local file or directory paths
	Data  []byte         // UTF-8 text or PNG image bytes
}

// Empty reports whether the payload carries no transferable content.
func (p Payload) Empty() bool {
	switch p.Kind {
	case proto.ClipKindFiles:
		return len(p.Files) == 0
	case proto.ClipKindText, proto.ClipKindImage:
		return len(p.Data) == 0
	default:
		return true
	}
}

// Backend abstracts OS-native invisible dual-window drag handoff (Catcher + Initiator).
type Backend interface {
	Start(ctx context.Context) error
	// ProbeCapture positions an invisible Catcher window at screen coordinates (x, y)
	// and waits up to timeout for an OS drag-enter event carrying transferable content.
	ProbeCapture(x, y float64, timeout time.Duration) (Payload, bool)
	// CancelSourceDrag hides Catcher and cancels the local OS drag safely (never moves/deletes source files).
	CancelSourceDrag()
	// BeginTargetDrag positions an invisible Initiator window at (x, y), injects a synthetic left click,
	// and starts a native OS drag session. onEnd fires once the drag drops or cancels.
	BeginTargetDrag(x, y float64, payload Payload, onEnd func(completed bool)) error
	// CancelTargetDrag aborts an active target-side drag session safely.
	CancelTargetDrag()
	Stop()
}

// NewDragID generates a fresh random identifier for a cross-screen drag session.
func NewDragID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
