//go:build !windows

package input

import (
	"context"
	"errors"

	"minikvm/internal/proto"
)

// MasterCallbacks receives captured input events from the Windows low-level hooks.
type MasterCallbacks struct {
	OnEscapeSlot  func(slot int)
	OnEdgeHit     func(edge string)
	OnLocalPaste  func()
	OnMouseMove   func(dx, dy int32)
	OnMouseButton func(ev proto.MouseButtonEvent)
	OnMouseWheel  func(ev proto.MouseWheelEvent)
	OnKey         func(ev proto.KeyEvent)
	OnMediaKey    func(ev proto.MediaKeyEvent)
}

type MasterHook struct{}

func NewMasterHook(_ bool, _ MasterCallbacks) *MasterHook {
	return &MasterHook{}
}

func (h *MasterHook) SetRemoteActive(_ bool) {}

func (h *MasterHook) Run(_ context.Context) error {
	return errors.New("minikvm master hook is only supported on Windows 11")
}
