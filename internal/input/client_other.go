//go:build !darwin && !windows

package input

import "minikvm/internal/proto"

type ClientInjector struct{}

func NewClientInjector() *ClientInjector                  { return &ClientInjector{} }
func CheckAccessibility(_ bool) bool                      { return true }
func (*ClientInjector) SetOnReturnEdge(_ func(float64))                  {}
func (*ClientInjector) SetOnDragReturnEdge(_ func(float64, float64, float64)) {}
func (*ClientInjector) SetSuppressReturnEdge(_ bool)                         {}
func (*ClientInjector) SetDragButtonActive(_ bool)                       {}
func (*ClientInjector) CurrentCursorPos() (float64, float64)             { return 0, 0 }
func (*ClientInjector) LeaveForDragHandoff()                             {}
func (*ClientInjector) OnFocusEnter(_ string, _ float64, _ bool) {}
func (*ClientInjector) OnFocusLeave()                     {}
func (*ClientInjector) MoveRelative(_, _ int16)           {}
func (*ClientInjector) MouseButton(_ proto.MouseButtonEvent) {}
func (*ClientInjector) MouseWheel(_ proto.MouseWheelEvent) {}
func (*ClientInjector) KeyEvent(_ proto.KeyEvent)         {}
func (*ClientInjector) MediaKey(_ proto.MediaKeyEvent)    {}
func (*ClientInjector) LockScreen()                       {}
