//go:build !darwin && !windows

package dnd

func InspectDropTargetAt(_, _ float64) DropTarget {
	return DropTarget{}
}
