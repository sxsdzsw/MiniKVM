//go:build !darwin && !windows

package dnd

import (
	"context"
	"errors"
	"time"
)

type noopBackend struct{}

func NewBackend() Backend                                             { return noopBackend{} }
func (noopBackend) Start(_ context.Context) error                     { return nil }
func (noopBackend) ProbeCapture(_, _ float64, _ time.Duration) (Payload, bool) { return Payload{}, false }
func (noopBackend) CancelSourceDrag()                                 {}
func (noopBackend) BeginTargetDrag(_, _ float64, _ Payload, _ func(bool)) error {
	return errors.New("unsupported platform")
}
func (noopBackend) CancelTargetDrag() {}
func (noopBackend) Stop()             {}
