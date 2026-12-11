//go:build !darwin

package input

import "minikvm/internal/proto"

// ClientInjector is a no-op stub on non-macOS hosts.
type ClientInjector struct{}

func NewClientInjector() *ClientInjector { return &ClientInjector{} }

func (c *ClientInjector) MoveRelative(_, _ int16)          {}
func (c *ClientInjector) MouseButton(_ proto.MouseButtonEvent) {}
func (c *ClientInjector) MouseWheel(_ proto.MouseWheelEvent)   {}
func (c *ClientInjector) KeyEvent(_ proto.KeyEvent)        {}
func (c *ClientInjector) MediaKey(_ proto.MediaKeyEvent)   {}
