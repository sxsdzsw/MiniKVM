package input

import (
	"testing"

	"minikvm/internal/proto"
)

func TestEscapeHatchHotkeys(t *testing.T) {
	tr := NewMXKeysTranslator(false)
	mods := WinModState{Ctrl: true, Alt: true, Shift: true}

	for _, tc := range []struct {
		vk   uint32
		want int
	}{
		{VK1, 1},
		{VK2, 2},
		{VK3, 3},
	} {
		act := tr.Translate(tc.vk, true, mods)
		if act.EscapeSlot != tc.want || act.Valid {
			t.Fatalf("vk=0x%X: got slot=%d valid=%v, want slot=%d valid=false", tc.vk, act.EscapeSlot, act.Valid, tc.want)
		}
	}
}

func TestSemanticShortcuts(t *testing.T) {
	tr := NewMXKeysTranslator(false)

	tests := []struct {
		name     string
		vk       uint32
		mods     WinModState
		wantCode uint16
		wantMod  proto.ModifierFlags
	}{
		{"Screenshot", VKS, WinModState{Win: true, Shift: true}, MacKey4, proto.ModCommand | proto.ModShift},
		{"MissionControl", VKTab, WinModState{Win: true}, MacKeyUp, proto.ModControl},
		{"Emoji", VKOEMPeriod, WinModState{Win: true}, MacKeySpace, proto.ModControl | proto.ModCommand},
		{"LockScreen", VKL, WinModState{Win: true}, MacKeyQ, proto.ModControl | proto.ModCommand},
	}

	for _, tc := range tests {
		act := tr.Translate(tc.vk, true, tc.mods)
		if !act.Valid || act.Key.MacKeyCode != tc.wantCode || act.Key.Modifiers != tc.wantMod {
			t.Fatalf("%s: got %+v, want code=0x%X mod=%d", tc.name, act.Key, tc.wantCode, tc.wantMod)
		}
	}
}

func TestModifierSwapAndCtrlAsCmd(t *testing.T) {
	def := NewMXKeysTranslator(false)
	act := def.Translate(VKC, true, WinModState{Alt: true})
	if act.Key.Modifiers != proto.ModCommand {
		t.Fatalf("expected Alt -> Command, got %v", act.Key.Modifiers)
	}

	ctrlCmd := NewMXKeysTranslator(true)
	act2 := ctrlCmd.Translate(VKC, true, WinModState{Ctrl: true})
	if act2.Key.Modifiers != proto.ModCommand {
		t.Fatalf("expected Ctrl -> Command when ctrl_as_cmd=true, got %v", act2.Key.Modifiers)
	}
}

func TestMediaKeyTranslation(t *testing.T) {
	tr := NewMXKeysTranslator(false)
	act := tr.Translate(VKVolUp, true, WinModState{})
	if !act.IsMedia || act.Media.NXKeyType != NXKeyTypeSoundUp {
		t.Fatalf("unexpected media action: %+v", act)
	}
}
