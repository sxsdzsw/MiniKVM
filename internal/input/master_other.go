//go:build !windows && !darwin

package input

import (
	"context"
	"errors"

	"minikvm/internal/proto"
)

type MasterCallbacks struct {
	OnEscapeSlot  func(slot int)
	OnEdgeHit     func(edge string, normY float64)
	OnDragEdgeHit func(edge string, normY, screenX, screenY float64)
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

func EnableDPIAwareness()                             {}
func LockWorkStation()                                {}
func NewMasterHook(_ bool, _ MasterCallbacks) *MasterHook { return &MasterHook{} }
func (*MasterHook) SetCtrlAsCmd(_ bool)               {}
func (*MasterHook) SetSwitchDelayMs(_ int)            {}
func (*MasterHook) SetKeyProbe(_ bool)                {}
func (*MasterHook) ReleaseRemoteKeys()                {}
func (*MasterHook) SetRemoteActive(_ bool)                     {}
func (*MasterHook) WarpToEdge(_ string, _ float64)             {}
func (*MasterHook) WarpToEdgePos(_ string, _ float64) (float64, float64) { return 0, 0 }
func (*MasterHook) IsLocalLeftButtonDown() bool                          { return false }
func (*MasterHook) LocalCursorPos() (float64, float64)                   { return 0, 0 }
func (*MasterHook) Run(_ context.Context) error {
	return errors.New("master input hook is supported on Windows and macOS")
}
