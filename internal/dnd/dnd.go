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

// DropTarget describes the OS target under the cursor when a user drops a transferring payload.
type DropTarget struct {
	Dir      string // 非空表示桌面或打开的访达/资源管理器文件夹路径，可直接落盘
	WindowID uint64 // 目标窗口唯一标识（macOS CGWindowNumber / Windows root HWND），用于传完前防遮挡核验
	AppName  string // 目标应用/窗口名称（如「微信」「钉钉」「桌面」），用于进度卡片与日志提示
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

// Backend abstracts OS-native invisible dual-window drag handoff (Catcher + Initiator)
// as well as the follow-cursor ghost bubble + drop-paste workflow.
type Backend interface {
	Start(ctx context.Context) error
	// SetPhysicalLeftDownFunc injects a live physical left mouse button state check.
	// On Windows this drives IDropSource::QueryContinueDrag so synthetic drags never abort early.
	SetPhysicalLeftDownFunc(fn func() bool)
	// ProbeCapture positions an invisible Catcher window at screen coordinates (x, y)
	// and waits up to timeout for an OS drag-enter event carrying transferable content.
	ProbeCapture(x, y float64, timeout time.Duration) (Payload, bool)
	// CancelSourceDrag hides Catcher and cancels the local OS drag safely (never moves/deletes source files).
	CancelSourceDrag()
	// BeginTargetDrag positions an invisible Initiator window at (x, y), injects a synthetic left click,
	// and starts a native OS drag session. onEnd fires once the drag drops or cancels with diagnostic detail.
	BeginTargetDrag(x, y float64, payload Payload, onEnd func(completed bool, detail string)) error
	// CancelTargetDrag aborts an active target-side drag session safely.
	CancelTargetDrag()
	// ShowGhost displays a mouse-transparent follow-cursor capsule bubble near (x, y).
	ShowGhost(x, y float64, label string)
	// MoveGhost smoothly moves the ghost bubble near (x, y) clamped to screen bounds.
	MoveGhost(x, y float64)
	// HideGhost hides the ghost bubble immediately.
	HideGhost()
	// PerformDropPasteAt hides the ghost bubble, clicks (x, y) to activate the target window,
	// waits briefly for focus, and sends the OS standard paste shortcut.
	PerformDropPasteAt(x, y float64)
	// ShowProgress displays or updates a corner floating transfer progress card (percent 0..100; state: 0=running, 1=done, -1=error).
	ShowProgress(title, subtitle string, percent int, state int)
	// HideProgress hides the floating transfer progress card.
	HideProgress()
	Stop()
}

// NewDragID generates a fresh random identifier for a cross-screen drag session.
func NewDragID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
