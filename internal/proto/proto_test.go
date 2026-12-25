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

func TestDragAndUnlockFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	dragIn := DragEnterEvent{
		DragID:         "drag-100",
		OriginDeviceID: "MacBook-Pro",
		MasterEdge:     "right",
		EntryNormY:     0.42,
		Kind:           ClipKindFiles,
		TotalSize:      4096,
		Files: []FileMeta{
			{Name: "docs", Size: 4096, DownloadURL: "http://192.168.1.2:24802/files/abc", Token: "abc", IsDir: true},
		},
	}
	if err := WriteJSONFrame(&buf, PacketDragEnter, dragIn); err != nil {
		t.Fatalf("WriteJSONFrame drag failed: %v", err)
	}
	unlockIn := UnlockHintEvent{OriginDeviceID: "MacBook-Pro", Reason: "peer_unlock"}
	if err := WriteJSONFrame(&buf, PacketUnlockHint, unlockIn); err != nil {
		t.Fatalf("WriteJSONFrame unlock failed: %v", err)
	}

	pt1, p1, err := ReadFrame(&buf)
	if err != nil || pt1 != PacketDragEnter {
		t.Fatalf("ReadFrame drag failed: pt=%d err=%v", pt1, err)
	}
	var dragOut DragEnterEvent
	if err := json.Unmarshal(p1, &dragOut); err != nil {
		t.Fatalf("unmarshal drag failed: %v", err)
	}
	if dragOut.DragID != dragIn.DragID || len(dragOut.Files) != 1 || !dragOut.Files[0].IsDir {
		t.Fatalf("unexpected drag roundtrip: %+v", dragOut)
	}

	pt2, p2, err := ReadFrame(&buf)
	if err != nil || pt2 != PacketUnlockHint {
		t.Fatalf("ReadFrame unlock failed: pt=%d err=%v", pt2, err)
	}
	var unlockOut UnlockHintEvent
	if err := json.Unmarshal(p2, &unlockOut); err != nil {
		t.Fatalf("unmarshal unlock failed: %v", err)
	}
	if unlockOut != unlockIn {
		t.Fatalf("unexpected unlock roundtrip: %+v", unlockOut)
	}
}
