package config

import (
	"path/filepath"
	"testing"
)

func TestLoadExampleConfig(t *testing.T) {
	path := filepath.Join("..", "..", "config.example.yaml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load example config failed: %v", err)
	}
	if cfg.Device.ID != "master" || cfg.Device.Role != "master" {
		t.Fatalf("unexpected device: %+v", cfg.Device)
	}
	if cfg.Network.MouseCoalesceMs != 5 || cfg.Network.FileRateLimitMBps != 30 {
		t.Fatalf("unexpected network: %+v", cfg.Network)
	}
	if len(cfg.Clients) != 2 {
		t.Fatalf("expected 2 clients, got %d", len(cfg.Clients))
	}
	c1, ok := cfg.ClientByEdge("left")
	if !ok || c1.ID != "mac1" || c1.Slot != 2 {
		t.Fatalf("unexpected left edge client: %+v", c1)
	}
	c2, ok := cfg.ClientBySlot(3)
	if !ok || c2.ID != "mac2" || c2.Edge != "right" {
		t.Fatalf("unexpected slot 3 client: %+v", c2)
	}
}
