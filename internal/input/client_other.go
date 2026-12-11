//go:build !darwin

package input

import "minikvm/internal/proto"

type ClientInjector struct{}

func NewClientInjector() *ClientInjector                  { return &ClientInjector{} }
func CheckAccessibility(_ bool) bool                      { return true }
func (c *ClientInjector) SetOnReturnEdge(_ func(float64)) {}
func (c *ClientInjector) OnFocusEnter(_ string, _ float64, _ bool) {}
func (c *ClientInjector) OnFocusLeave()                   {}
func (c *ClientInjector) MoveRelative(_, _ int16)         {}
func (c *ClientInjector) MouseButton(_ proto.MouseButtonEvent) {}
func (c *ClientInjector) MouseWheel(_ proto.MouseWheelEvent)   {}
func (c *ClientInjector) KeyEvent(_ proto.KeyEvent)       {}
func (c *ClientInjector) MediaKey(_ proto.MediaKeyEvent)  {}
func (c *ClientInjector) LockScreen()                     {}
