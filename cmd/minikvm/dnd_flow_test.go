package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"minikvm/internal/dnd"
	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
)

func TestBuildAndMaterializeDragFlow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srcDir := t.TempDir()
	docDir := filepath.Join(srcDir, "项目资料")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docDir, "readme.txt"), []byte("hello drag folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	singleFile := filepath.Join(srcDir, "notes.md")
	if err := os.WriteFile(singleFile, []byte("# notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	fs := netchan.NewFileServer(addr, addr, 100)
	go func() {
		_ = fs.Serve(ctx)
	}()
	time.Sleep(40 * time.Millisecond)

	app := newMiniKVMApp(ctx)
	app.cfg.Clipboard.DownloadDir = t.TempDir()
	app.settings.DragDropMaxMB = 100

	// 1. 多选：同时拖放一个文件 + 一个文件夹。
	ev, err := app.buildDragEnterEvent(fs, "MacBook", "right", 0.5, dnd.Payload{
		Kind:  proto.ClipKindFiles,
		Files: []string{singleFile, docDir},
	}, 10)
	if err != nil {
		t.Fatalf("buildDragEnterEvent failed: %v", err)
	}
	if len(ev.Files) != 2 {
		t.Fatalf("expected 2 file metas, got %d", len(ev.Files))
	}

	out, fallback, err := app.materializeDragPayload(ctx, ev)
	if err != nil {
		t.Fatalf("materializeDragPayload failed: %v", err)
	}
	if fallback {
		t.Fatalf("expected direct drag for small payload")
	}
	if out.Kind != proto.ClipKindFiles || len(out.Files) != 2 {
		t.Fatalf("unexpected materialized payload: %+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(out.Files[1], "readme.txt")); err != nil || string(b) != "hello drag folder" {
		t.Fatalf("folder content mismatch: %q err=%v", string(b), err)
	}

	// 2. 文本拖放压缩与解压回环。
	txtEv, err := app.buildDragEnterEvent(fs, "Win11", "left", 0.3, dnd.Payload{
		Kind: proto.ClipKindText,
		Data: []byte("跨屏拖拽文本测试"),
	}, 10)
	if err != nil {
		t.Fatalf("build text drag failed: %v", err)
	}
	txtOut, _, err := app.materializeDragPayload(ctx, txtEv)
	if err != nil || string(txtOut.Data) != "跨屏拖拽文本测试" {
		t.Fatalf("text roundtrip mismatch: %+v err=%v", txtOut, err)
	}
}
