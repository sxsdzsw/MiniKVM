package input

import "minikvm/internal/proto"

// Windows Virtual-Key codes (subset used by Logitech MX Keys & KVM mapping).
const (
	VKBack      uint32 = 0x08
	VKTab       uint32 = 0x09
	VKReturn    uint32 = 0x0D
	VKEscape    uint32 = 0x1B
	VKSpace     uint32 = 0x20
	VKPageUp    uint32 = 0x21
	VKPageDown  uint32 = 0x22
	VKEnd       uint32 = 0x23
	VKHome      uint32 = 0x24
	VKLeft      uint32 = 0x25
	VKUp        uint32 = 0x26
	VKRight     uint32 = 0x27
	VKDown      uint32 = 0x28
	VKDelete    uint32 = 0x2E
	VK0         uint32 = 0x30
	VK1         uint32 = 0x31
	VK2         uint32 = 0x32
	VK3         uint32 = 0x33
	VK4         uint32 = 0x34
	VKA         uint32 = 0x41
	VKC         uint32 = 0x43
	VKL         uint32 = 0x4C
	VKQ         uint32 = 0x51
	VKS         uint32 = 0x53
	VKV         uint32 = 0x56
	VKX         uint32 = 0x58
	VKZ         uint32 = 0x5A
	VKLWin      uint32 = 0x5B
	VKRWin      uint32 = 0x5C
	VKF1        uint32 = 0x70
	VKF12       uint32 = 0x7B
	VKLShift    uint32 = 0xA0
	VKRShift    uint32 = 0xA1
	VKLControl  uint32 = 0xA2
	VKRControl  uint32 = 0xA3
	VKLMenu     uint32 = 0xA4 // Left Alt
	VKRMenu     uint32 = 0xA5 // Right Alt
	VKVolMute   uint32 = 0xAD
	VKVolDown   uint32 = 0xAE
	VKVolUp     uint32 = 0xAF
	VKMediaNext uint32 = 0xB0
	VKMediaPrev uint32 = 0xB1
	VKMediaPlay uint32 = 0xB3
	VKOEMPeriod uint32 = 0xBE
	VKOEMComma  uint32 = 0xBC
	VKOEMMinus  uint32 = 0xBD
	VKOEMPlus   uint32 = 0xBB
	VKOEM1      uint32 = 0xBA // ;
	VKOEM2      uint32 = 0xBF // /
	VKOEM3      uint32 = 0xC0 // `
	VKOEM4      uint32 = 0xDB // [
	VKOEM5      uint32 = 0xDC // \
	VKOEM6      uint32 = 0xDD // ]
	VKOEM7      uint32 = 0xDE // '
)

// macOS Carbon virtual keycodes (HIToolbox/Events.h).
const (
	MacKeyA         uint16 = 0x00
	MacKeyS         uint16 = 0x01
	MacKeyD         uint16 = 0x02
	MacKeyF         uint16 = 0x03
	MacKeyH         uint16 = 0x04
	MacKeyG         uint16 = 0x05
	MacKeyZ         uint16 = 0x06
	MacKeyX         uint16 = 0x07
	MacKeyC         uint16 = 0x08
	MacKeyV         uint16 = 0x09
	MacKeyB         uint16 = 0x0B
	MacKeyQ         uint16 = 0x0C
	MacKeyW         uint16 = 0x0D
	MacKeyE         uint16 = 0x0E
	MacKeyR         uint16 = 0x0F
	MacKeyY         uint16 = 0x10
	MacKeyT         uint16 = 0x11
	MacKey1         uint16 = 0x12
	MacKey2         uint16 = 0x13
	MacKey3         uint16 = 0x14
	MacKey4         uint16 = 0x15
	MacKey6         uint16 = 0x16
	MacKey5         uint16 = 0x17
	MacKeyEqual     uint16 = 0x18
	MacKey9         uint16 = 0x19
	MacKey7         uint16 = 0x1A
	MacKeyMinus     uint16 = 0x1B
	MacKey8         uint16 = 0x1C
	MacKey0         uint16 = 0x1D
	MacKeyRBracket  uint16 = 0x1E
	MacKeyO         uint16 = 0x1F
	MacKeyU         uint16 = 0x20
	MacKeyLBracket  uint16 = 0x21
	MacKeyI         uint16 = 0x22
	MacKeyP         uint16 = 0x23
	MacKeyReturn    uint16 = 0x24
	MacKeyL         uint16 = 0x25
	MacKeyJ         uint16 = 0x26
	MacKeyQuote     uint16 = 0x27
	MacKeyK         uint16 = 0x28
	MacKeySemicolon uint16 = 0x29
	MacKeyBackslash uint16 = 0x2A
	MacKeyComma     uint16 = 0x2B
	MacKeySlash     uint16 = 0x2C
	MacKeyN         uint16 = 0x2D
	MacKeyM         uint16 = 0x2E
	MacKeyPeriod    uint16 = 0x2F
	MacKeyTab       uint16 = 0x30
	MacKeySpace     uint16 = 0x31
	MacKeyGrave     uint16 = 0x32
	MacKeyDelete    uint16 = 0x33
	MacKeyEscape    uint16 = 0x35
	MacKeyCommand   uint16 = 0x37
	MacKeyShift     uint16 = 0x38
	MacKeyOption    uint16 = 0x3A
	MacKeyControl   uint16 = 0x3B
	MacKeyFwdDelete uint16 = 0x75
	MacKeyLeft      uint16 = 0x7B
	MacKeyRight     uint16 = 0x7C
	MacKeyDown      uint16 = 0x7D
	MacKeyUp        uint16 = 0x7E
)

// macOS IOKit NX_KEYTYPE_* constants for system media keys.
const (
	NXKeyTypeSoundUp   int32 = 0
	NXKeyTypeSoundDown int32 = 1
	NXKeyTypeMute      int32 = 7
	NXKeyTypePlay      int32 = 16
	NXKeyTypeNext      int32 = 17
	NXKeyTypePrevious  int32 = 18
)

// WinModState tracks the physical modifier keys currently held on Windows Master.
type WinModState struct {
	Shift bool
	Ctrl  bool
	Alt   bool
	Win   bool
}

// TranslatedAction is the output of translating a Windows key event for macOS.
type TranslatedAction struct {
	EscapeSlot int // 1=Windows, 2=Mac1, 3=Mac2, 0=not an escape-hatch hotkey
	IsMedia    bool
	Media      proto.MediaKeyEvent
	Key        proto.KeyEvent
	Valid      bool
}

// MXKeysTranslator implements Logitech MX Keys Win -> Mac translation rules.
type MXKeysTranslator struct {
	CtrlAsCmd bool
}

func NewMXKeysTranslator(ctrlAsCmd bool) *MXKeysTranslator {
	return &MXKeysTranslator{CtrlAsCmd: ctrlAsCmd}
}

// CheckEscapeHatch returns slot 1/2/3 when Ctrl+Alt+Shift+1/2/3 is pressed.
// Escape hatch has highest priority and is NEVER forwarded to remote Macs.
func (t *MXKeysTranslator) CheckEscapeHatch(vk uint32, down bool, mods WinModState) int {
	if !down || !(mods.Ctrl && mods.Alt && mods.Shift) {
		return 0
	}
	switch vk {
	case VK1:
		return 1
	case VK2:
		return 2
	case VK3:
		return 3
	default:
		return 0
	}
}

// Translate converts a Windows virtual key event into a macOS key or media event.
func (t *MXKeysTranslator) Translate(vk uint32, down bool, mods WinModState) TranslatedAction {
	if slot := t.CheckEscapeHatch(vk, down, mods); slot != 0 {
		return TranslatedAction{EscapeSlot: slot}
	}

	if nx, ok := mapMediaKey(vk); ok {
		return TranslatedAction{
			IsMedia: true,
			Media:   proto.MediaKeyEvent{NXKeyType: nx, Down: down},
			Valid:   true,
		}
	}

	// Semantic shortcut translation table (Win -> Mac).
	if mods.Win {
		switch {
		case mods.Shift && vk == VKS:
			// Win + Shift + S -> Cmd + Shift + 4 (Screenshot)
			return TranslatedAction{
				Key: proto.KeyEvent{
					MacKeyCode: MacKey4,
					Down:       down,
					Modifiers:  proto.ModCommand | proto.ModShift,
				},
				Valid: true,
			}
		case vk == VKTab:
			// Win + Tab -> Ctrl + Up (Mission Control)
			return TranslatedAction{
				Key: proto.KeyEvent{
					MacKeyCode: MacKeyUp,
					Down:       down,
					Modifiers:  proto.ModControl,
				},
				Valid: true,
			}
		case vk == VKOEMPeriod:
			// Win + . -> Ctrl + Cmd + Space (Emoji picker)
			return TranslatedAction{
				Key: proto.KeyEvent{
					MacKeyCode: MacKeySpace,
					Down:       down,
					Modifiers:  proto.ModControl | proto.ModCommand,
				},
				Valid: true,
			}
		case vk == VKL:
			// Win + L -> Ctrl + Cmd + Q (Lock Screen)
			return TranslatedAction{
				Key: proto.KeyEvent{
					MacKeyCode: MacKeyQ,
					Down:       down,
					Modifiers:  proto.ModControl | proto.ModCommand,
				},
				Valid: true,
			}
		}
	}

	macCode, ok := t.mapVKToMac(vk)
	if !ok {
		return TranslatedAction{}
	}
	return TranslatedAction{
		Key: proto.KeyEvent{
			MacKeyCode: macCode,
			Down:       down,
			Modifiers:  t.translateModifiers(mods),
		},
		Valid: true,
	}
}

func (t *MXKeysTranslator) translateModifiers(m WinModState) proto.ModifierFlags {
	var flags proto.ModifierFlags
	if m.Shift {
		flags |= proto.ModShift
	}
	if t.CtrlAsCmd {
		if m.Ctrl {
			flags |= proto.ModCommand
		}
		if m.Alt {
			flags |= proto.ModOption
		}
		if m.Win {
			flags |= proto.ModControl
		}
	} else {
		if m.Alt {
			flags |= proto.ModCommand
		}
		if m.Win {
			flags |= proto.ModOption
		}
		if m.Ctrl {
			flags |= proto.ModControl
		}
	}
	return flags
}

func (t *MXKeysTranslator) mapVKToMac(vk uint32) (uint16, bool) {
	switch vk {
	case VKLShift, VKRShift:
		return MacKeyShift, true
	case VKLControl, VKRControl:
		if t.CtrlAsCmd {
			return MacKeyCommand, true
		}
		return MacKeyControl, true
	case VKLMenu, VKRMenu:
		if t.CtrlAsCmd {
			return MacKeyOption, true
		}
		return MacKeyCommand, true
	case VKLWin, VKRWin:
		if t.CtrlAsCmd {
			return MacKeyControl, true
		}
		return MacKeyOption, true
	}
	code, ok := winVKToMacKey[vk]
	return code, ok
}

func mapMediaKey(vk uint32) (int32, bool) {
	switch vk {
	case VKVolUp:
		return NXKeyTypeSoundUp, true
	case VKVolDown:
		return NXKeyTypeSoundDown, true
	case VKVolMute:
		return NXKeyTypeMute, true
	case VKMediaPlay:
		return NXKeyTypePlay, true
	case VKMediaNext:
		return NXKeyTypeNext, true
	case VKMediaPrev:
		return NXKeyTypePrevious, true
	default:
		return 0, false
	}
}

var winVKToMacKey = map[uint32]uint16{
	0x41: MacKeyA, 0x42: MacKeyB, 0x43: MacKeyC, 0x44: MacKeyD,
	0x45: MacKeyE, 0x46: MacKeyF, 0x47: MacKeyG, 0x48: MacKeyH,
	0x49: MacKeyI, 0x4A: MacKeyJ, 0x4B: MacKeyK, 0x4C: MacKeyL,
	0x4D: MacKeyM, 0x4E: MacKeyN, 0x4F: MacKeyO, 0x50: MacKeyP,
	0x51: MacKeyQ, 0x52: MacKeyR, 0x53: MacKeyS, 0x54: MacKeyT,
	0x55: MacKeyU, 0x56: MacKeyV, 0x57: MacKeyW, 0x58: MacKeyX,
	0x59: MacKeyY, 0x5A: MacKeyZ,

	0x30: MacKey0, 0x31: MacKey1, 0x32: MacKey2, 0x33: MacKey3,
	0x34: MacKey4, 0x35: MacKey5, 0x36: MacKey6, 0x37: MacKey7,
	0x38: MacKey8, 0x39: MacKey9,

	VKReturn:    MacKeyReturn,
	VKTab:       MacKeyTab,
	VKSpace:     MacKeySpace,
	VKBack:      MacKeyDelete,
	VKEscape:    MacKeyEscape,
	VKDelete:    MacKeyFwdDelete,
	VKLeft:      MacKeyLeft,
	VKRight:     MacKeyRight,
	VKUp:        MacKeyUp,
	VKDown:      MacKeyDown,
	VKOEMMinus:  MacKeyMinus,
	VKOEMPlus:   MacKeyEqual,
	VKOEM4:      MacKeyLBracket,
	VKOEM6:      MacKeyRBracket,
	VKOEM5:      MacKeyBackslash,
	VKOEM1:      MacKeySemicolon,
	VKOEM7:      MacKeyQuote,
	VKOEM3:      MacKeyGrave,
	VKOEMComma:  MacKeyComma,
	VKOEMPeriod: MacKeyPeriod,
	VKOEM2:      MacKeySlash,
	VKHome:      0x73,
	VKEnd:       0x77,
	VKPageUp:    0x74,
	VKPageDown:  0x79,
	0x14:        0x39, // CapsLock

	// Numpad (Logitech MX Keys full-size keypad)
	0x60: 0x52, // Numpad 0
	0x61: 0x53, // Numpad 1
	0x62: 0x54, // Numpad 2
	0x63: 0x55, // Numpad 3
	0x64: 0x56, // Numpad 4
	0x65: 0x57, // Numpad 5
	0x66: 0x58, // Numpad 6
	0x67: 0x59, // Numpad 7
	0x68: 0x5B, // Numpad 8
	0x69: 0x5C, // Numpad 9
	0x6A: 0x43, // Numpad *
	0x6B: 0x45, // Numpad +
	0x6D: 0x4E, // Numpad -
	0x6E: 0x41, // Numpad .
	0x6F: 0x4B, // Numpad /
	0x90: 0x47, // NumLock / Clear

	// Function keys F1-F12
	0x70: 0x7A, 0x71: 0x78, 0x72: 0x63, 0x73: 0x76,
	0x74: 0x60, 0x75: 0x61, 0x76: 0x62, 0x77: 0x64,
	0x78: 0x65, 0x79: 0x6D, 0x7A: 0x67, 0x7B: 0x6F,
}

var macKeyToWinVK map[uint16]uint32

func init() {
	macKeyToWinVK = make(map[uint16]uint32, len(winVKToMacKey)+8)
	for vk, mk := range winVKToMacKey {
		if _, exists := macKeyToWinVK[mk]; !exists {
			macKeyToWinVK[mk] = vk
		}
	}
	macKeyToWinVK[MacKeyShift] = VKLShift
	macKeyToWinVK[0x3C] = VKRShift
	macKeyToWinVK[MacKeyControl] = VKLControl
	macKeyToWinVK[0x3E] = VKRControl
	macKeyToWinVK[MacKeyOption] = VKLMenu
	macKeyToWinVK[0x3D] = VKRMenu
	macKeyToWinVK[MacKeyCommand] = VKLControl // Mac Cmd maps to Win Ctrl by default
	macKeyToWinVK[0x36] = VKRControl
	macKeyToWinVK[0x4C] = VKReturn // Keypad Enter
}

// MapMacKeyToWinVK converts a macOS Carbon keycode into a Windows Virtual-Key code.
func MapMacKeyToWinVK(macCode uint16) (uint32, bool) {
	vk, ok := macKeyToWinVK[macCode]
	return vk, ok
}
