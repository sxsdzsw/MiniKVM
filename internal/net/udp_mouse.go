package netchan

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"minikvm/internal/proto"
)

// MouseCoalescer aggregates high-polling-rate relative mouse deltas (dx, dy)
// and flushes a single UDP datagram every interval (default 5ms).
// Packets are fire-and-forget so Wi-Fi loss never causes TCP head-of-line blocking.
type MouseCoalescer struct {
	interval time.Duration

	mu     sync.Mutex
	target *net.UDPAddr
	dx     int32
	dy     int32

	conn *net.UDPConn
	seq  atomic.Uint32
}

// NewMouseCoalescer creates a UDP mouse sender with the given coalescing interval.
func NewMouseCoalescer(interval time.Duration) (*MouseCoalescer, error) {
	if interval <= 0 {
		interval = 5 * time.Millisecond
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, fmt.Errorf("listen udp sender: %w", err)
	}
	return &MouseCoalescer{
		interval: interval,
		conn:     conn,
	}, nil
}

// SetTarget switches the active destination Mac UDP address.
// Passing nil pauses UDP transmission (e.g., when focus is back on Master).
func (m *MouseCoalescer) SetTarget(addr *net.UDPAddr) {
	m.mu.Lock()
	m.target = addr
	m.dx = 0
	m.dy = 0
	m.mu.Unlock()
}

// AddDelta accumulates a relative mouse delta; thread-safe and non-blocking.
func (m *MouseCoalescer) AddDelta(dx, dy int32) {
	m.mu.Lock()
	m.dx += dx
	m.dy += dy
	m.mu.Unlock()
}

// Run flushes accumulated deltas on every coalescing tick until ctx is canceled.
func (m *MouseCoalescer) Run(ctx context.Context) {
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	defer m.conn.Close()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.flushOnce()
		}
	}
}

func (m *MouseCoalescer) flushOnce() {
	m.mu.Lock()
	target := m.target
	dx := m.dx
	dy := m.dy
	m.dx = 0
	m.dy = 0
	m.mu.Unlock()

	if target == nil || (dx == 0 && dy == 0) {
		return
	}

	pkt := proto.MarshalUDPMouseMove(proto.UDPMouseMove{
		Seq:       m.seq.Add(1),
		DX:        clampInt16(dx),
		DY:        clampInt16(dy),
		Timestamp: time.Now().UnixMicro(),
	})
	_, _ = m.conn.WriteToUDP(pkt[:], target)
}

// MouseReceiver listens on a UDP port and dispatches relative mouse moves.
// Out-of-order stale packets are dropped by comparing sequence numbers.
type MouseReceiver struct {
	addr string
}

func NewMouseReceiver(listenAddr string) *MouseReceiver {
	return &MouseReceiver{addr: listenAddr}
}

func (r *MouseReceiver) Serve(ctx context.Context, onMove func(dx, dy int16)) error {
	udpAddr, err := net.ResolveUDPAddr("udp4", r.addr)
	if err != nil {
		return fmt.Errorf("resolve udp %q: %w", r.addr, err)
	}
	conn, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return fmt.Errorf("listen udp %q: %w", r.addr, err)
	}
	defer conn.Close()

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	var buf [64]byte
	var lastSeq uint32
	var hasSeq bool

	for {
		n, _, err := conn.ReadFromUDP(buf[:])
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		pkt, err := proto.UnmarshalUDPMouseMove(buf[:n])
		if err != nil {
			continue
		}
		if hasSeq && pkt.Seq < lastSeq && (lastSeq-pkt.Seq) < 10000 {
			continue
		}
		lastSeq = pkt.Seq
		hasSeq = true
		onMove(pkt.DX, pkt.DY)
	}
}

func clampInt16(v int32) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}
