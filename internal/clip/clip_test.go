package clip

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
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

func TestPNGDIBRoundTrip(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	src.SetNRGBA(3, 2, color.NRGBA{R: 12, G: 180, B: 90, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}

	dib, err := PNGToDIB(buf.Bytes())
	if err != nil {
		t.Fatalf("PNGToDIB failed: %v", err)
	}
	outPNG, err := DIBToPNG(dib)
	if err != nil {
		t.Fatalf("DIBToPNG failed: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(outPNG))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if decoded.Bounds() != src.Bounds() {
		t.Fatalf("bounds mismatch: %v vs %v", decoded.Bounds(), src.Bounds())
	}
	c1 := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	c2 := color.NRGBAModel.Convert(decoded.At(3, 2)).(color.NRGBA)
	if c1.R != 255 || c1.G != 0 || c1.B != 0 {
		t.Fatalf("pixel (0,0) mismatch: %+v", c1)
	}
	if c2.R != 12 || c2.G != 180 || c2.B != 90 {
		t.Fatalf("pixel (3,2) mismatch: %+v", c2)
	}
}
