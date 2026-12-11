package clip

import (
	"bytes"
	"testing"

	"minikvm/internal/proto"
)

func TestGuardAntiLoop(t *testing.T) {
	g := NewGuard("mac1")

	if !g.ShouldIgnoreRemote(proto.ClipSyncEvent{OriginDeviceID: "mac1", ContentHash: "abc"}) {
		t.Fatal("expected own event to be ignored")
	}

	ev := proto.ClipSyncEvent{OriginDeviceID: "master", ContentHash: "hash1"}
	if g.ShouldIgnoreRemote(ev) {
		t.Fatal("expected remote event to be accepted")
	}
	g.MarkRemoteApplied(ev.ContentHash)

	if g.ShouldPublishLocal("hash1") {
		t.Fatal("expected suppressed local echo not to publish")
	}
	if !g.ShouldPublishLocal("hash2") {
		t.Fatal("expected new local content to publish")
	}
}

func TestCompressDecompress(t *testing.T) {
	orig := bytes.Repeat([]byte("MiniKVM clipboard payload "), 100)
	comp, err := Compress(orig)
	if err != nil {
		t.Fatal(err)
	}
	if len(comp) >= len(orig) {
		t.Fatalf("expected gzip compression to shrink payload: %d >= %d", len(comp), len(orig))
	}
	got, err := Decompress(comp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, orig) {
		t.Fatal("decompressed payload mismatch")
	}
}
