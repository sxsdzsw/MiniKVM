package dnd

import (
	"testing"

	"minikvm/internal/proto"
)

func TestPayloadEmptyAndDragID(t *testing.T) {
	if !(Payload{}).Empty() {
		t.Fatalf("zero payload must be empty")
	}
	if !(Payload{Kind: proto.ClipKindFiles}).Empty() {
		t.Fatalf("empty files payload must be empty")
	}
	if (Payload{Kind: proto.ClipKindFiles, Files: []string{"/tmp/a.txt"}}).Empty() {
		t.Fatalf("non-empty files payload must not be empty")
	}
	if (Payload{Kind: proto.ClipKindText, Data: []byte("hi")}).Empty() {
		t.Fatalf("non-empty text payload must not be empty")
	}

	id1 := NewDragID()
	id2 := NewDragID()
	if len(id1) != 24 || id1 == id2 {
		t.Fatalf("unexpected drag IDs: %q vs %q", id1, id2)
	}
}
