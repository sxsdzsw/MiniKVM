package clip

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	netchan "minikvm/internal/net"
	"minikvm/internal/proto"
)

// Snapshot represents a locally observed clipboard payload.
type Snapshot struct {
	Kind  proto.ClipKind
	Data  []byte   // UTF-8 text or PNG image bytes
	Files []string // Local file paths (for lazy transfer)
	Hash  string
}

// Guard prevents infinite clipboard sync loops across Master and Mac Clients.
type Guard struct {
	deviceID string

	mu                 sync.Mutex
	lastAppliedHash    string
	suppressNextChange bool
}

func NewGuard(deviceID string) *Guard {
	return &Guard{deviceID: deviceID}
}

func (g *Guard) ShouldIgnoreRemote(ev proto.ClipSyncEvent) bool {
	if ev.OriginDeviceID == g.deviceID {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return ev.ContentHash != "" && ev.ContentHash == g.lastAppliedHash
}

func (g *Guard) MarkRemoteApplied(contentHash string) {
	g.mu.Lock()
	g.lastAppliedHash = contentHash
	g.suppressNextChange = true
	g.mu.Unlock()
}

func (g *Guard) ShouldPublishLocal(contentHash string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.suppressNextChange {
		g.suppressNextChange = false
		if contentHash == g.lastAppliedHash {
			return false
		}
	}
	if contentHash == g.lastAppliedHash {
		return false
	}
	g.lastAppliedHash = contentHash
	return true
}

// Manager coordinates clipboard polling, anti-loop suppression, gzip compression,
// and lazy file download on paste.
type Manager struct {
	deviceID     string
	maxInline    int
	pollInterval time.Duration
	downloadDir  string
	fileServer   *netchan.FileServer
	guard        *Guard
	publish      func(ev proto.ClipSyncEvent)

	mu           sync.Mutex
	pendingFiles []proto.FileMeta
}

func NewManager(
	deviceID string,
	maxInlineMB int,
	pollIntervalMs int,
	downloadDir string,
	fileServer *netchan.FileServer,
	publish func(ev proto.ClipSyncEvent),
) *Manager {
	if maxInlineMB <= 0 {
		maxInlineMB = 10
	}
	if pollIntervalMs <= 0 {
		pollIntervalMs = 250
	}
	return &Manager{
		deviceID:     deviceID,
		maxInline:    maxInlineMB * 1024 * 1024,
		pollInterval: time.Duration(pollIntervalMs) * time.Millisecond,
		downloadDir:  downloadDir,
		fileServer:   fileServer,
		guard:        NewGuard(deviceID),
		publish:      publish,
	}
}

// Run polls the native clipboard and emits compressed ClipSyncEvents or lazy file metadata.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap, ok := ReadLocalClipboard()
			if !ok || snap.Hash == "" {
				continue
			}
			if !m.guard.ShouldPublishLocal(snap.Hash) {
				continue
			}
			m.handleLocalSnapshot(snap)
		}
	}
}

func (m *Manager) handleLocalSnapshot(snap Snapshot) {
	ev := proto.ClipSyncEvent{
		OriginDeviceID: m.deviceID,
		ContentHash:    snap.Hash,
		Kind:           snap.Kind,
	}

	switch snap.Kind {
	case proto.ClipKindFiles:
		if m.fileServer == nil || len(snap.Files) == 0 {
			return
		}
		metas, err := m.fileServer.RegisterFiles(snap.Files)
		if err != nil || len(metas) == 0 {
			return
		}
		ev.Files = metas
	case proto.ClipKindText, proto.ClipKindImage:
		if len(snap.Data) == 0 || len(snap.Data) > m.maxInline {
			return
		}
		comp, err := Compress(snap.Data)
		if err != nil {
			return
		}
		ev.Compressed = true
		ev.Data = comp
	default:
		return
	}

	if m.publish != nil {
		m.publish(ev)
	}
}

// ApplyRemote applies an incoming ClipSyncEvent from a peer.
// For files, it stores only the metadata (Lazy Transfer) until PullPendingFiles is triggered.
func (m *Manager) ApplyRemote(ev proto.ClipSyncEvent) {
	if m.guard.ShouldIgnoreRemote(ev) {
		return
	}

	switch ev.Kind {
	case proto.ClipKindFiles:
		m.mu.Lock()
		m.pendingFiles = append([]proto.FileMeta(nil), ev.Files...)
		m.mu.Unlock()
		log.Printf("[clip] received %d lazy file(s) metadata from %s (will pull on paste)", len(ev.Files), ev.OriginDeviceID)
	case proto.ClipKindText, proto.ClipKindImage:
		data := ev.Data
		if ev.Compressed {
			var err error
			data, err = Decompress(ev.Data)
			if err != nil {
				log.Printf("[clip] decompress failed: %v", err)
				return
			}
		}
		m.guard.MarkRemoteApplied(ev.ContentHash)
		if err := WriteLocalClipboard(ev.Kind, data, nil); err != nil {
			log.Printf("[clip] write local clipboard failed: %v", err)
		}
	}
}

// PullPendingFiles downloads any lazy-transferred files over the isolated HTTP channel
// and places their local file URLs onto the local clipboard ready for paste.
func (m *Manager) PullPendingFiles(ctx context.Context) ([]string, error) {
	m.mu.Lock()
	pending := m.pendingFiles
	m.pendingFiles = nil
	m.mu.Unlock()

	if len(pending) == 0 {
		return nil, nil
	}

	paths := make([]string, 0, len(pending))
	for _, meta := range pending {
		p, err := netchan.DownloadFile(ctx, meta, m.downloadDir)
		if err != nil {
			return paths, err
		}
		paths = append(paths, p)
	}

	hash := HashBytes([]byte(strings.Join(paths, "\n")))
	m.guard.MarkRemoteApplied(hash)
	if err := WriteLocalClipboard(proto.ClipKindFiles, nil, paths); err != nil {
		return paths, err
	}
	return paths, nil
}

func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func Compress(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func Decompress(compressed []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}
