//go:build !darwin && !windows

package dnd

import (
	"context"
	"errors"
	"time"
)

type noopBackend struct{}

func NewBackend() Backend                                                      { return noopBackend{} }
func (noopBackend) Start(_ context.Context) error                              { return nil }
func (noopBackend) SetPhysicalLeftDownFunc(_ func() bool)                      {}
func (noopBackend) ProbeCapture(_, _ float64, _ time.Duration) (Payload, bool) { return Payload{}, false }
func (noopBackend) CancelSourceDrag()                                          {}
func (noopBackend) BeginTargetDrag(_, _ float64, _ Payload, _ func(bool, string)) error {
	return errors.New("unsupported platform")
}
func (noopBackend) CancelTargetDrag()           {}
func (noopBackend) ShowGhost(_, _ float64, _ string) {}
func (noopBackend) MoveGhost(_, _ float64)      {}
func (noopBackend) HideGhost()                  {}
func (noopBackend) PerformDropPasteAt(_, _ float64)                {}
func (noopBackend) ShowProgress(_, _ string, _, _ int)             {}
func (noopBackend) HideProgress()                                  {}
func (noopBackend) Stop()                                          {}
