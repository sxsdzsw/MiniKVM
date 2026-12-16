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
// using leading-edge throttling: the first delta after idle is sent immediately
// with zero wait, while rapid bursts within interval (default 2ms) are coalesced
// into a single UDP datagram.
type MouseCoalescer struct {
	interval time.Duration

	mu       sync.Mutex
	target   *net.UDPAddr
	dx       int32
	dy       int32
	lastSent time.Time

	wakeCh chan struct{}
	conn   *net.UDPConn
	seq    atomic.Uint32
}

// NewMouseCoalescer creates a UDP mouse sender with the given coalescing interval.
func NewMouseCoalescer(interval time.Duration) (*MouseCoalescer, error) {
	if interval <= 0 {
		interval = 2 * time.Millisecond
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, fmt.Errorf("listen udp sender: %w", err)
	}
	_ = conn.SetWriteBuffer(256 * 1024)
	return &MouseCoalescer{
		interval: interval,
		wakeCh:   make(chan struct{}, 1),
		conn:     conn,
	}, nil
}

// SetTarget switches the active destination client UDP address.
// Passing nil pauses UDP transmission (e.g., when focus is back on Master).
func (m *MouseCoalescer) SetTarget(addr *net.UDPAddr) {
	m.mu.Lock()
	m.target = addr
	m.dx = 0
	m.dy = 0
	m.lastSent = time.Time{}
	m.mu.Unlock()
}

// AddDelta accumulates a relative mouse delta; thread-safe and non-blocking.
func (m *MouseCoalescer) AddDelta(dx, dy int32) {
	if dx == 0 && dy == 0 {
		return
	}
	m.mu.Lock()
	m.dx += dx
	m.dy += dy
	hasTarget := m.target != nil
	m.mu.Unlock()

	if hasTarget {
		select {
		case m.wakeCh <- struct{}{}:
		default:
		}
	}
}

// FlushNow immediately sends any buffered relative mouse delta without waiting
// for the coalescing window (used right before mouse button presses/releases).
func (m *MouseCoalescer) FlushNow() {
	m.flushOnce()
}

// Run dispatches accumulated deltas immediately on leading edge and coalesces bursts within interval.
func (m *MouseCoalescer) Run(ctx context.Context) {
	defer m.conn.Close()

	var timer *time.Timer
	var timerC <-chan time.Time
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	defer stopTimer()

	scheduleOrFlush := func() {
		m.mu.Lock()
		hasPending := m.target != nil && (m.dx != 0 || m.dy != 0)
		last := m.lastSent
		m.mu.Unlock()
		if !hasPending {
			return
		}
		elapsed := time.Since(last)
		if last.IsZero() || elapsed >= m.interval {
			stopTimer()
			m.flushOnce()
			return
		}
		if timer == nil {
			wait := m.interval - elapsed
			if wait < 100*time.Microsecond {
				wait = 100 * time.Microsecond
			}
			timer = time.NewTimer(wait)
			timerC = timer.C
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wakeCh:
			scheduleOrFlush()
		case <-timerC:
			timer = nil
			timerC = nil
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
	if target != nil && (dx != 0 || dy != 0) {
		m.lastSent = time.Now()
	}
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
	_ = conn.SetReadBuffer(256 * 1024)
	defer conn.Close()

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	var buf [64]byte
	var lastSeq uint32
	var hasSeq bool
	var lastPktAt time.Time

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
		now := time.Now()
		// 若空闲超过 500ms（例如主机重启或重新切屏），重置序列号基准，避免重启后新序列号被误丢弃。
		if hasSeq && now.Sub(lastPktAt) < 500*time.Millisecond {
			if int32(pkt.Seq-lastSeq) <= 0 {
				continue
			}
		}
		lastSeq = pkt.Seq
		hasSeq = true
		lastPktAt = now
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
