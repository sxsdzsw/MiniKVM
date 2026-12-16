package netchan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"sync"
	"time"

	"minikvm/internal/proto"
)

type queuedFrame struct {
	ptype   proto.PacketType
	payload []byte
}

// ControlPeer wraps a TCP connection with TCP_NODELAY enabled and serialized writes.
type ControlPeer struct {
	DeviceID string
	Platform string
	RemoteIP string
	UDPPort  int
	HTTPPort int

	conn    net.Conn
	wmu     sync.Mutex
	asyncCh chan queuedFrame
	done    chan struct{}
	closeMu sync.Once
}

func newControlPeer(conn net.Conn, deviceID string, udpPort, httpPort int) *ControlPeer {
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(15 * time.Second)
	}
	remoteIP, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	if udpPort <= 0 {
		udpPort = 24801
	}
	if httpPort <= 0 {
		httpPort = 24802
	}
	p := &ControlPeer{
		DeviceID: deviceID,
		RemoteIP: remoteIP,
		UDPPort:  udpPort,
		HTTPPort: httpPort,
		conn:     conn,
		asyncCh:  make(chan queuedFrame, 256),
		done:     make(chan struct{}),
	}
	go p.asyncWriteLoop()
	return p
}

func (p *ControlPeer) asyncWriteLoop() {
	for {
		select {
		case <-p.done:
			return
		case f := <-p.asyncCh:
			p.wmu.Lock()
			_ = p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err := proto.WriteFrame(p.conn, f.ptype, f.payload)
			p.wmu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (p *ControlPeer) SendJSON(ptype proto.PacketType, v any) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return proto.WriteJSONFrame(p.conn, ptype, v)
}

// SendJSONAsync enqueues a control frame for ordered non-blocking transmission
// so low-level OS input hooks never stall on TCP writes or clipboard broadcasts.
func (p *ControlPeer) SendJSONAsync(ptype proto.PacketType, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	select {
	case <-p.done:
		return errors.New("peer closed")
	case p.asyncCh <- queuedFrame{ptype: ptype, payload: b}:
		return nil
	default:
		return errors.New("peer async send queue full")
	}
}

func (p *ControlPeer) Close() error {
	var err error
	p.closeMu.Do(func() {
		close(p.done)
		err = p.conn.Close()
	})
	return err
}

// FrameHandler handles incoming TCP control-plane frames from a peer.
type FrameHandler func(peer *ControlPeer, ptype proto.PacketType, payload []byte)

// ControlServer runs on the Windows Master to accept authenticated macOS Clients.
type ControlServer struct {
	addr         string
	secret       string
	OnConnect    func(peer *ControlPeer)
	OnDisconnect func(peer *ControlPeer)

	mu    sync.RWMutex
	peers map[string]*ControlPeer
}

func NewControlServer(listenAddr, sharedSecret string) *ControlServer {
	return &ControlServer{
		addr:   listenAddr,
		secret: sharedSecret,
		peers:  make(map[string]*ControlPeer),
	}
}

func (s *ControlServer) Peer(deviceID string) (*ControlPeer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[deviceID]
	return p, ok
}

func (s *ControlServer) BroadcastJSON(excludeDeviceID string, ptype proto.PacketType, v any) {
	s.mu.RLock()
	targets := make([]*ControlPeer, 0, len(s.peers))
	for id, p := range s.peers {
		if id != excludeDeviceID {
			targets = append(targets, p)
		}
	}
	s.mu.RUnlock()

	for _, p := range targets {
		if err := p.SendJSON(ptype, v); err != nil {
			log.Printf("[tcp] broadcast to %s failed: %v", p.DeviceID, err)
		}
	}
}

func (s *ControlServer) Serve(ctx context.Context, onFrame FrameHandler) error {
	ln, err := net.Listen("tcp4", s.addr)
	if err != nil {
		return fmt.Errorf("listen tcp %q: %w", s.addr, err)
	}
	defer ln.Close()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		go s.handleConn(ctx, conn, onFrame)
	}
}

func (s *ControlServer) handleConn(ctx context.Context, conn net.Conn, onFrame FrameHandler) {
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	ptype, payload, err := proto.ReadFrame(conn)
	if err != nil || ptype != proto.PacketAuth {
		return
	}
	var auth proto.AuthMessage
	if err := json.Unmarshal(payload, &auth); err != nil {
		return
	}
	if auth.Secret != s.secret || auth.DeviceID == "" {
		_ = proto.WriteJSONFrame(conn, proto.PacketAuthAck, proto.AuthAckMessage{
			OK:      false,
			Message: "authentication failed",
		})
		return
	}
	if err := proto.WriteJSONFrame(conn, proto.PacketAuthAck, proto.AuthAckMessage{OK: true}); err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	peer := newControlPeer(conn, auth.DeviceID, auth.UDPPort, auth.HTTPPort)
	defer peer.Close()
	peer.Platform = auth.Platform
	s.mu.Lock()
	if old, ok := s.peers[peer.DeviceID]; ok {
		_ = old.Close()
	}
	s.peers[peer.DeviceID] = peer
	s.mu.Unlock()

	log.Printf("[tcp] client %q connected from %s (udp=%d, http=%d)", peer.DeviceID, peer.RemoteIP, peer.UDPPort, peer.HTTPPort)
	if s.OnConnect != nil {
		s.OnConnect(peer)
	}

	defer func() {
		s.mu.Lock()
		if cur, ok := s.peers[peer.DeviceID]; ok && cur == peer {
			delete(s.peers, peer.DeviceID)
		}
		s.mu.Unlock()
		log.Printf("[tcp] client %q disconnected", peer.DeviceID)
		if s.OnDisconnect != nil {
			s.OnDisconnect(peer)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		ptype, payload, err := proto.ReadFrame(conn)
		if err != nil {
			return
		}
		if ptype == proto.PacketHeartbeat {
			continue
		}
		if onFrame != nil {
			onFrame(peer, ptype, payload)
		}
	}
}

// ControlClient runs on each macOS Client and maintains an auto-reconnecting TCP_NODELAY link to Master.
type ControlClient struct {
	masterAddr   string
	deviceID     string
	sharedSecret string
	udpPort      int
	httpPort     int
	heartbeatSec int
	OnConnected  func(addr string)
	OnError      func(err error)

	mu   sync.RWMutex
	peer *ControlPeer
}

func NewControlClient(masterAddr, deviceID, sharedSecret string, udpPort, httpPort, heartbeatSec int) *ControlClient {
	if heartbeatSec <= 0 {
		heartbeatSec = 3
	}
	if udpPort <= 0 {
		udpPort = 24801
	}
	if httpPort <= 0 {
		httpPort = 24802
	}
	return &ControlClient{
		masterAddr:   masterAddr,
		deviceID:     deviceID,
		sharedSecret: sharedSecret,
		udpPort:      udpPort,
		httpPort:     httpPort,
		heartbeatSec: heartbeatSec,
	}
}

func (c *ControlClient) SendJSON(ptype proto.PacketType, v any) error {
	c.mu.RLock()
	p := c.peer
	c.mu.RUnlock()
	if p == nil {
		return errors.New("not connected to master")
	}
	return p.SendJSON(ptype, v)
}

func (c *ControlClient) SendJSONAsync(ptype proto.PacketType, v any) error {
	c.mu.RLock()
	p := c.peer
	c.mu.RUnlock()
	if p == nil {
		return errors.New("not connected to master")
	}
	return p.SendJSONAsync(ptype, v)
}

func (c *ControlClient) Run(ctx context.Context, onFrame FrameHandler) {
	for {
		if ctx.Err() != nil {
			return
		}
		if err := c.connectAndServe(ctx, onFrame); err != nil && ctx.Err() == nil {
			log.Printf("[tcp] connection to master %s ended: %v (retrying in 2s)", c.masterAddr, err)
			if c.OnError != nil {
				c.OnError(err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *ControlClient) connectAndServe(ctx context.Context, onFrame FrameHandler) error {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp4", c.masterAddr)
	if err != nil {
		return err
	}
	defer conn.Close()

	peer := newControlPeer(conn, "master", 24801, 24802)
	defer peer.Close()
	if err := peer.SendJSON(proto.PacketAuth, proto.AuthMessage{
		DeviceID: c.deviceID,
		Role:     "client",
		Platform: runtime.GOOS,
		Secret:   c.sharedSecret,
		UDPPort:  c.udpPort,
		HTTPPort: c.httpPort,
	}); err != nil {
		return fmt.Errorf("send auth: %w", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	ptype, payload, err := proto.ReadFrame(conn)
	if err != nil {
		return fmt.Errorf("read auth ack: %w", err)
	}
	if ptype != proto.PacketAuthAck {
		return fmt.Errorf("unexpected auth ack type: %d", ptype)
	}
	var ack proto.AuthAckMessage
	if err := json.Unmarshal(payload, &ack); err != nil || !ack.OK {
		return fmt.Errorf("auth rejected: %s", ack.Message)
	}
	_ = conn.SetReadDeadline(time.Time{})

	c.mu.Lock()
	c.peer = peer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.peer == peer {
			c.peer = nil
		}
		c.mu.Unlock()
	}()

	log.Printf("[tcp] connected to master %s", c.masterAddr)
	if c.OnConnected != nil {
		c.OnConnected(c.masterAddr)
	}

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		ticker := time.NewTicker(time.Duration(c.heartbeatSec) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				if err := peer.SendJSON(proto.PacketHeartbeat, struct{}{}); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	for {
		ptype, payload, err := proto.ReadFrame(conn)
		if err != nil {
			return err
		}
		if ptype == proto.PacketHeartbeat {
			continue
		}
		if onFrame != nil {
			onFrame(peer, ptype, payload)
		}
	}
}
