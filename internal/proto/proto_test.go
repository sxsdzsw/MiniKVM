package proto

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestUDPMouseMoveRoundTrip(t *testing.T) {
	in := UDPMouseMove{
		Seq:       42,
		DX:        -18,
		DY:        27,
		Timestamp: 1733880000123456,
	}
	raw := MarshalUDPMouseMove(in)
	out, err := UnmarshalUDPMouseMove(raw[:])
	if err != nil {
		t.Fatalf("UnmarshalUDPMouseMove failed: %v", err)
	}
	if out != in {
		t.Fatalf("mismatch: got %+v, want %+v", out, in)
	}
}

func TestTCPFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	in := KeyEvent{
		MacKeyCode: 0x15, // kVK_ANSI_4
		Down:       true,
		Modifiers:  ModCommand | ModShift,
	}
	if err := WriteJSONFrame(&buf, PacketKeyEvent, in); err != nil {
		t.Fatalf("WriteJSONFrame failed: %v", err)
	}
	ptype, payload, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if ptype != PacketKeyEvent {
		t.Fatalf("unexpected type: %d", ptype)
	}
	var out KeyEvent
	if err := json.Unmarshal(payload, &out); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if out != in {
		t.Fatalf("mismatch: got %+v, want %+v", out, in)
	}
}
