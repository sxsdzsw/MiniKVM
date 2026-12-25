package input

import (
	"testing"
	"time"
)

func TestOnFocusLeaveNoOpWhenUnfocused(t *testing.T) {
	c := NewClientInjector()
	c.savedX = 123
	c.savedY = 456
	c.hasSavedPos = true
	c.lastMoveAt = time.Now()

	// 未聚焦且无残留按键时调用 OnFocusLeave，不应覆盖坐标或触发任何系统光标跳转。
	c.OnFocusLeave()

	if c.focused {
		t.Fatalf("expected focused=false")
	}
	if c.savedX != 123 || c.savedY != 456 || !c.hasSavedPos {
		t.Fatalf("expected saved cursor position untouched, got (%.1f, %.1f) hasSavedPos=%v", c.savedX, c.savedY, c.hasSavedPos)
	}
}
