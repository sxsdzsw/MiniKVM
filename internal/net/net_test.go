package netchan

import (
	"archive/tar"
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMouseCoalescerUDP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Pick an ephemeral UDP port
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().String()
	pc.Close()

	got := make(chan [2]int16, 4)
	recv := NewMouseReceiver(addr)
	go func() {
		_ = recv.Serve(ctx, func(dx, dy int16) {
			got <- [2]int16{dx, dy}
		})
	}()
	time.Sleep(20 * time.Millisecond)

	c, err := NewMouseCoalescer(20 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	udpAddr, _ := net.ResolveUDPAddr("udp4", addr)
	c.SetTarget(udpAddr)
	go c.Run(ctx)

	// 1. 首包零等待立即发送
	c.AddDelta(3, -2)
	select {
	case d := <-got:
		if d[0] != 3 || d[1] != -2 {
			t.Fatalf("expected immediate first delta (3,-2), got (%d,%d)", d[0], d[1])
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("timed out waiting for immediate first UDP mouse packet")
	}

	// 2. 节流窗口内的连续移动自动合并为一个 UDP 包
	c.AddDelta(4, 1)
	c.AddDelta(3, 4)
	select {
	case d := <-got:
		if d[0] != 7 || d[1] != 5 {
			t.Fatalf("expected coalesced burst delta (7,5), got (%d,%d)", d[0], d[1])
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for coalesced UDP mouse packet")
	}
}

func TestRateLimitedFileServer(t *testing.T) {
	tmp := t.TempDir()
	srcFile := filepath.Join(tmp, "sample.txt")
	content := []byte("hello MiniKVM lazy file transfer")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatal(err)
	}

	fs := NewFileServer("127.0.0.1:0", "127.0.0.1:24899", 30)
	metas, err := fs.RegisterFiles([]string{srcFile})
	if err != nil || len(metas) != 1 {
		t.Fatalf("RegisterFiles failed: %v, len=%d", err, len(metas))
	}
	if metas[0].Name != "sample.txt" || metas[0].Size != int64(len(content)) {
		t.Fatalf("unexpected file meta: %+v", metas[0])
	}

	// Verify rateLimitedReader preserves exact payload bytes
	var out bytes.Buffer
	rl := newRateLimitedReader(bytes.NewReader(content), 30*1024*1024)
	if _, err := out.ReadFrom(rl); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), content) {
		t.Fatalf("payload mismatch")
	}
}

func TestDirectoryTarStreamDownloadAndZipSlipGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srcRoot := t.TempDir()
	folder := filepath.Join(srcRoot, "测试文件夹")
	subDir := filepath.Join(folder, "nested")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "b.bin"), []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	fs := NewFileServer(addr, addr, 100)
	go func() {
		_ = fs.Serve(ctx)
	}()
	time.Sleep(40 * time.Millisecond)

	metas, err := fs.RegisterFiles([]string{folder})
	if err != nil || len(metas) != 1 {
		t.Fatalf("RegisterFiles dir failed: err=%v metas=%+v", err, metas)
	}
	if !metas[0].IsDir || metas[0].Name != "测试文件夹" || metas[0].Size != 9 {
		t.Fatalf("unexpected dir meta: %+v", metas[0])
	}

	destRoot := t.TempDir()
	gotDir, err := DownloadFile(ctx, metas[0], destRoot)
	if err != nil {
		t.Fatalf("DownloadFile dir failed: %v", err)
	}
	b1, err := os.ReadFile(filepath.Join(gotDir, "a.txt"))
	if err != nil || string(b1) != "alpha" {
		t.Fatalf("expected alpha, got %q err=%v", string(b1), err)
	}
	b2, err := os.ReadFile(filepath.Join(gotDir, "nested", "b.bin"))
	if err != nil || !bytes.Equal(b2, []byte{1, 2, 3, 4}) {
		t.Fatalf("expected nested binary match, got %v err=%v", b2, err)
	}

	var badTar bytes.Buffer
	tw := tar.NewWriter(&badTar)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0o644, Size: 3})
	_, _ = tw.Write([]byte("bad"))
	_ = tw.Close()
	if err := extractTarToDir(ctx, &badTar, filepath.Join(t.TempDir(), "safe")); err == nil {
		t.Fatalf("expected path traversal tar to be rejected")
	}
}

func TestDownloadFileBypassesHTTPProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srcFile := filepath.Join(t.TempDir(), "proxy_bypass.txt")
	if err := os.WriteFile(srcFile, []byte("direct-lan-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	fs := NewFileServer(addr, addr, 100)
	go func() {
		_ = fs.Serve(ctx)
	}()
	time.Sleep(40 * time.Millisecond)

	metas, err := fs.RegisterFiles([]string{srcFile})
	if err != nil || len(metas) != 1 {
		t.Fatalf("RegisterFiles failed: %v", err)
	}
	gotPath, err := DownloadFile(ctx, metas[0], t.TempDir())
	if err != nil {
		t.Fatalf("DownloadFile should bypass HTTP_PROXY, got error: %v", err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil || string(got) != "direct-lan-ok" {
		t.Fatalf("content mismatch: %q err=%v", string(got), err)
	}
}
