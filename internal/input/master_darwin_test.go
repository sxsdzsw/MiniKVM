//go:build darwin

package input

import (
	"testing"

	"minikvm/internal/proto"
)

func TestMatchDarwinEscapeSlot(t *testing.T) {
	cases := []struct {
		name    string
		keycode uint16
		mods    proto.ModifierFlags
		want    int
	}{
		{"ctrl+opt+1", MacKey1, proto.ModControl | proto.ModOption, 1},
		{"ctrl+opt+2", MacKey2, proto.ModControl | proto.ModOption, 2},
		{"ctrl+opt+3", MacKey3, proto.ModControl | proto.ModOption, 3},
		{"ctrl+opt+shift+1", MacKey1, proto.ModControl | proto.ModOption | proto.ModShift, 1},
		{"ctrl+opt+shift+2", MacKey2, proto.ModControl | proto.ModOption | proto.ModShift, 2},
		{"ctrl+opt+shift+3", MacKey3, proto.ModControl | proto.ModOption | proto.ModShift, 3},
		{"ctrl+cmd+shift+1 (swapped ext keyboard)", MacKey1, proto.ModControl | proto.ModCommand | proto.ModShift, 1},
		{"ctrl+cmd+shift+2 (swapped ext keyboard)", MacKey2, proto.ModControl | proto.ModCommand | proto.ModShift, 2},
		{"numpad 1 with ctrl+opt", 0x53, proto.ModControl | proto.ModOption, 1},
		{"numpad 2 with ctrl+opt", 0x54, proto.ModControl | proto.ModOption, 2},
		{"numpad 3 with ctrl+cmd+shift", 0x55, proto.ModControl | proto.ModCommand | proto.ModShift, 3},
		{"plain 1 ignored", MacKey1, 0, 0},
		{"cmd+1 ignored", MacKey1, proto.ModCommand, 0},
		{"ctrl+opt+cmd+1 ignored", MacKey1, proto.ModControl | proto.ModOption | proto.ModCommand, 0},
		{"other key ignored", MacKeyA, proto.ModControl | proto.ModOption, 0},
	}

	for _, tc := range cases {
		if got := matchDarwinEscapeSlot(tc.keycode, tc.mods); got != tc.want {
			t.Fatalf("%s: matchDarwinEscapeSlot(0x%x, %v) = %d, want %d", tc.name, tc.keycode, tc.mods, got, tc.want)
		}
	}
}
