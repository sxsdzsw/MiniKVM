//go:build darwin

package input

/*
#cgo LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework CoreFoundation
#include <stdint.h>

extern int mk_master_run_tap(void);
extern void mk_master_stop_tap(void);
extern void mk_master_set_remote_cursor(int remote);
extern void mk_master_warp_to_edge(int isRight, double normY);
extern void mk_master_warp_to_edge_pos(int isRight, double normY, double *outX, double *outY);
extern int mk_master_is_left_down(void);
extern void mk_master_cursor_pos(double *outX, double *outY);
extern void mk_lock_screen_now(void);
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"minikvm/internal/proto"
)

const cornerDeadZoneMac = 6.0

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

type MasterHook struct {
	cb               MasterCallbacks
	remoteActive     atomic.Bool
	physicalLeftDown atomic.Bool
	switchDelayMs    atomic.Int64
	ctrlAsCmd        atomic.Bool

	mu                 sync.Mutex
	lastFlags          uint64
	remoteHeldKeys     map[uint16]proto.KeyEvent
	edgeStartSide      string
	edgeTimer          *time.Timer
	cooldownUntil      time.Time
	dragProbeUntil     time.Time
}

var (
	darwinMasterMu sync.Mutex
	darwinMaster   *MasterHook
)

func EnableDPIAwareness() {}

func LockWorkStation() {
	C.mk_lock_screen_now()
}

func NewMasterHook(ctrlAsCmd bool, cb MasterCallbacks) *MasterHook {
	h := &MasterHook{
		cb:             cb,
		remoteHeldKeys: make(map[uint16]proto.KeyEvent),
	}
	h.ctrlAsCmd.Store(ctrlAsCmd)
	h.switchDelayMs.Store(0)
	return h
}

func (h *MasterHook) SetCtrlAsCmd(v bool) { h.ctrlAsCmd.Store(v) }
func (h *MasterHook) SetKeyProbe(_ bool)  {}

func (h *MasterHook) SetSwitchDelayMs(ms int) {
	if ms < 0 {
		ms = 0
	}
	h.switchDelayMs.Store(int64(ms))
}

func (h *MasterHook) cancelEdgeTimerLocked() {
	if h.edgeTimer != nil {
		h.edgeTimer.Stop()
		h.edgeTimer = nil
	}
	h.edgeStartSide = ""
}

// ReleaseRemoteKeys 离开远端屏幕前，向远端补发尚未松开的按键与全套修饰键释放事件。
func (h *MasterHook) ReleaseRemoteKeys() {
	h.mu.Lock()
	held := make([]proto.KeyEvent, 0, len(h.remoteHeldKeys))
	for _, ev := range h.remoteHeldKeys {
		ev.Down = false
		ev.Modifiers = 0
		held = append(held, ev)
	}
	h.remoteHeldKeys = make(map[uint16]proto.KeyEvent)
	h.lastFlags = 0
	cb := h.cb.OnKey
	h.mu.Unlock()

	if cb == nil {
		return
	}
	for _, ev := range held {
		cb(ev)
	}
	for _, mk := range []uint16{MacKeyCommand, MacKeyOption, MacKeyControl, MacKeyShift} {
		vk, _ := MapMacKeyToWinVK(mk)
		cb(proto.KeyEvent{
			SourceOS:   "darwin",
			MacKeyCode: mk,
			WinVK:      vk,
			Down:       false,
			Modifiers:  0,
		})
	}
}

func (h *MasterHook) SetRemoteActive(remote bool) {
	if remote {
		h.mu.Lock()
		h.lastFlags = 0
		h.remoteHeldKeys = make(map[uint16]proto.KeyEvent)
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		h.remoteActive.Store(true)
		C.mk_master_set_remote_cursor(1)
	} else {
		h.mu.Lock()
		h.lastFlags = 0
		h.remoteHeldKeys = make(map[uint16]proto.KeyEvent)
		h.cancelEdgeTimerLocked()
		h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
		h.mu.Unlock()
		h.remoteActive.Store(false)
		C.mk_master_set_remote_cursor(0)
	}
}

func (h *MasterHook) WarpToEdge(edge string, normY float64) {
	_, _ = h.WarpToEdgePos(edge, normY)
}

func (h *MasterHook) WarpToEdgePos(edge string, normY float64) (float64, float64) {
	h.mu.Lock()
	h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
	h.cancelEdgeTimerLocked()
	h.mu.Unlock()
	var ox, oy C.double
	if edge == "right" {
		C.mk_master_warp_to_edge_pos(1, C.double(normY), &ox, &oy)
	} else if edge == "left" {
		C.mk_master_warp_to_edge_pos(0, C.double(normY), &ox, &oy)
	}
	return float64(ox), float64(oy)
}

func (h *MasterHook) IsLocalLeftButtonDown() bool {
	if h.physicalLeftDown.Load() {
		return true
	}
	return C.mk_master_is_left_down() != 0
}

func (h *MasterHook) LocalCursorPos() (float64, float64) {
	var ox, oy C.double
	C.mk_master_cursor_pos(&ox, &oy)
	return float64(ox), float64(oy)
}

func (h *MasterHook) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if !CheckAccessibility(true) {
		return errors.New("macOS 尚未授予辅助功能权限，无法启动主控模式")
	}

	darwinMasterMu.Lock()
	darwinMaster = h
	darwinMasterMu.Unlock()
	defer func() {
		darwinMasterMu.Lock()
		if darwinMaster == h {
			darwinMaster = nil
		}
		darwinMasterMu.Unlock()
	}()

	go func() {
		<-ctx.Done()
		C.mk_master_stop_tap()
	}()

	if rc := C.mk_master_run_tap(); rc != 0 {
		return errors.New("创建 macOS 事件钩子失败，请确认已授予「辅助功能」权限")
	}
	return nil
}

//export goDarwinMasterEvent
func goDarwinMasterEvent(
	evType C.int,
	x, y C.double,
	dx, dy C.int64_t,
	button, down C.int,
	keycode C.uint16_t,
	flags C.uint64_t,
	minX, minY, maxX, maxY C.double,
) C.int {
	darwinMasterMu.Lock()
	h := darwinMaster
	darwinMasterMu.Unlock()
	if h == nil {
		return 0
	}

	// 无论处于本机还是远端，始终忠实记录物理鼠标左键的真实按压状态。
	if evType == 2 && button == 1 {
		h.physicalLeftDown.Store(down != 0)
	}

	mods := cgFlagsToProtoMods(uint64(flags))

	// macOS 切屏快捷键（本地与远端模式均生效）：
	// 1. 推荐：Control + Option + 1/2/3（同时兼容 Control + Option + Shift + 1/2/3）
	// 2. 兼容外接 Windows 键盘在 macOS 互换 Option/Command 后的 Control + Command + Shift + 1/2/3
	// 均同时支持主键盘数字键与小键盘数字键。
	if evType == 4 && down != 0 {
		if slot := matchDarwinEscapeSlot(uint16(keycode), mods); slot != 0 {
			if h.cb.OnEscapeSlot != nil {
				go h.cb.OnEscapeSlot(slot)
			}
			return 1
		}
	}

	// Sync lock hotkey on Mac: Ctrl + Cmd + Q
	if evType == 4 && down != 0 && uint16(keycode) == MacKeyQ && (mods&(proto.ModControl|proto.ModCommand)) == (proto.ModControl|proto.ModCommand) {
		if h.cb.OnLockAll != nil {
			go h.cb.OnLockAll()
		}
		return 0
	}

	if !h.remoteActive.Load() {
		if evType == 1 && (h.cb.OnEdgeHit != nil || h.cb.OnDragEdgeHit != nil) {
			h.checkEdge(float64(x), float64(y), int64(dx), int(button), float64(minX), float64(minY), float64(maxX), float64(maxY))
		} else if evType == 4 && down != 0 && uint16(keycode) == MacKeyV && (mods&proto.ModCommand) != 0 {
			if h.cb.OnLocalPaste != nil {
				go h.cb.OnLocalPaste()
			}
		}
		return 0
	}

	switch evType {
	case 1: // Mouse move / drag
		if (dx != 0 || dy != 0) && h.cb.OnMouseMove != nil {
			h.cb.OnMouseMove(int32(dx), int32(dy))
		}
		return 1
	case 2: // Mouse button
		if h.cb.OnMouseButton != nil {
			h.cb.OnMouseButton(proto.MouseButtonEvent{
				Button: proto.MouseButton(button),
				Down:   down != 0,
			})
		}
		return 1
	case 3: // Scroll wheel
		if (dx != 0 || dy != 0) && h.cb.OnMouseWheel != nil {
			h.cb.OnMouseWheel(proto.MouseWheelEvent{DX: int32(dx), DY: int32(dy)})
		}
		return 1
	case 4: // Key down / up
		if h.cb.OnKey != nil {
			vk, _ := MapMacKeyToWinVK(uint16(keycode))
			ev := proto.KeyEvent{
				SourceOS:   "darwin",
				MacKeyCode: uint16(keycode),
				WinVK:      vk,
				Down:       down != 0,
				Modifiers:  mods,
			}
			h.mu.Lock()
			if ev.Down {
				h.remoteHeldKeys[uint16(keycode)] = ev
			} else {
				delete(h.remoteHeldKeys, uint16(keycode))
			}
			h.mu.Unlock()
			h.cb.OnKey(ev)
		}
		return 1
	case 5: // Modifier flags changed
		h.mu.Lock()
		prev := h.lastFlags
		h.lastFlags = uint64(flags)
		isDown := uint64(flags) > prev
		vk, _ := MapMacKeyToWinVK(uint16(keycode))
		ev := proto.KeyEvent{
			SourceOS:   "darwin",
			MacKeyCode: uint16(keycode),
			WinVK:      vk,
			Down:       isDown,
			Modifiers:  mods,
		}
		if isDown {
			h.remoteHeldKeys[uint16(keycode)] = ev
		} else {
			delete(h.remoteHeldKeys, uint16(keycode))
		}
		h.mu.Unlock()
		if h.cb.OnKey != nil {
			h.cb.OnKey(ev)
		}
		return 1
	}
	return 0
}

func (h *MasterHook) checkEdge(x, y float64, dx int64, dragBtn int, minX, minY, maxX, maxY float64) {
	now := time.Now()
	delay := time.Duration(h.switchDelayMs.Load()) * time.Millisecond

	h.mu.Lock()
	if now.Before(h.cooldownUntil) {
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		return
	}
	if y <= minY+cornerDeadZoneMac || y >= maxY-cornerDeadZoneMac {
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		return
	}

	var side string
	if x <= minX+2 && dx <= 0 {
		side = "left"
	} else if x >= maxX-2 && dx >= 0 {
		side = "right"
	}
	if side == "" {
		h.cancelEdgeTimerLocked()
		h.mu.Unlock()
		return
	}

	normY := 0.5
	if maxY > minY {
		normY = (y - minY) / (maxY - minY)
		if normY < 0 {
			normY = 0
		} else if normY > 1 {
			normY = 1
		}
	}

	// 按住鼠标键拖动撞边：绝不直接切屏（防止把本机应用窗口拖丢）；左键拖动时走跨屏拖拽探测。
	if dragBtn != 0 {
		h.cancelEdgeTimerLocked()
		if dragBtn == 1 && h.cb.OnDragEdgeHit != nil && now.After(h.dragProbeUntil) {
			h.dragProbeUntil = now.Add(400 * time.Millisecond)
			cb := h.cb.OnDragEdgeHit
			h.mu.Unlock()
			go cb(side, normY, x, y)
			return
		}
		h.mu.Unlock()
		return
	}

	if h.cb.OnEdgeHit == nil {
		h.mu.Unlock()
		return
	}

	if delay <= 0 {
		h.cancelEdgeTimerLocked()
		h.cooldownUntil = now.Add(200 * time.Millisecond)
		h.mu.Unlock()
		go h.cb.OnEdgeHit(side, normY)
		return
	}

	if h.edgeStartSide == side && h.edgeTimer != nil {
		h.mu.Unlock()
		return
	}
	h.cancelEdgeTimerLocked()
	h.edgeStartSide = side
	capturedSide := side
	capturedNormY := normY
	h.edgeTimer = time.AfterFunc(delay, func() {
		h.mu.Lock()
		if h.remoteActive.Load() || h.edgeStartSide != capturedSide {
			h.mu.Unlock()
			return
		}
		h.cancelEdgeTimerLocked()
		h.cooldownUntil = time.Now().Add(200 * time.Millisecond)
		h.mu.Unlock()
		h.cb.OnEdgeHit(capturedSide, capturedNormY)
	})
	h.mu.Unlock()
}

func cgFlagsToProtoMods(f uint64) proto.ModifierFlags {
	const (
		maskShift   = 1 << 17
		maskControl = 1 << 18
		maskOption  = 1 << 19
		maskCommand = 1 << 20
	)
	var m proto.ModifierFlags
	if f&maskShift != 0 {
		m |= proto.ModShift
	}
	if f&maskControl != 0 {
		m |= proto.ModControl
	}
	if f&maskOption != 0 {
		m |= proto.ModOption
	}
	if f&maskCommand != 0 {
		m |= proto.ModCommand
	}
	return m
}

// matchDarwinEscapeSlot 识别 macOS 主控端切屏快捷键：
// - Control + Option + 1/2/3（含 Shift 兼容）且不含 Command
// - Control + Command + Shift + 1/2/3（兼容外接 Win 键盘交换 Option/Command）
// 同时兼容主键盘 1/2/3 与数字小键盘 1/2/3。
func matchDarwinEscapeSlot(keycode uint16, mods proto.ModifierFlags) int {
	const (
		macKeypad1 uint16 = 0x53
		macKeypad2 uint16 = 0x54
		macKeypad3 uint16 = 0x55
	)

	var slot int
	switch keycode {
	case MacKey1, macKeypad1:
		slot = 1
	case MacKey2, macKeypad2:
		slot = 2
	case MacKey3, macKeypad3:
		slot = 3
	default:
		return 0
	}

	ctrlOpt := (mods&(proto.ModControl|proto.ModOption)) == (proto.ModControl|proto.ModOption) && (mods&proto.ModCommand) == 0
	ctrlCmdShift := (mods & (proto.ModControl | proto.ModCommand | proto.ModShift)) == (proto.ModControl | proto.ModCommand | proto.ModShift)
	if ctrlOpt || ctrlCmdShift {
		return slot
	}
	return 0
}
