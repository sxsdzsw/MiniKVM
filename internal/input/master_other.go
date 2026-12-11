//go:build !windows

package input

import (
	"context"
	"errors"

	"minikvm/internal/proto"
)

type MasterCallbacks struct {
	OnEscapeSlot  func(slot int)
	OnEdgeHit     func(edge string, normY float64)
	OnLockAll     func()
	OnLocalPaste  func()
	OnKeyProbe    func(vk, scan uint32, down bool)
	OnMouseMove   func(dx, dy int32)
	OnMouseButton func(ev proto.MouseButtonEvent)
	OnMouseWheel  func(ev proto.MouseWheelEvent)
	OnKey         func(ev proto.KeyEvent)
	OnMediaKey    func(ev proto.MediaKeyEvent)
}

type MasterHook struct{}

func NewMasterHook(_ bool, _ MasterCallbacks) *MasterHook { return &MasterHook{} }
func EnableDPIAwareness()                                 {}
func LockWorkStation()                                    {}
func (h *MasterHook) SetCtrlAsCmd(_ bool)                 {}
func (h *MasterHook) SetSwitchDelayMs(_ int)              {}
func (h *MasterHook) SetKeyProbe(_ bool)                  {}
func (h *MasterHook) SetRemoteActive(_ bool)              {}
func (h *MasterHook) WarpToEdge(_ string, _ float64)      {}
func (h *MasterHook) Run(_ context.Context) error {
	return errors.New("minikvm master hook is only supported on Windows 11")
}
