package proto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// Magic bytes for UDP mouse packets ("MK").
	UDPMagic0 byte = 'M'
	UDPMagic1 byte = 'K'
	Version   byte = 1

	// UDP packet size: 2(magic) + 1(ver) + 1(type) + 4(seq) + 2(dx) + 2(dy) + 8(ts_us) = 20 bytes.
	UDPMousePacketSize = 20

	// MaxTCPFrameSize caps a single TCP frame payload at 32 MB.
	MaxTCPFrameSize = 32 * 1024 * 1024
)

// PacketType identifies control-plane TCP messages and UDP datagrams.
type PacketType uint8

const (
	PacketAuth        PacketType = 1
	PacketAuthAck     PacketType = 2
	PacketHeartbeat   PacketType = 3
	PacketMouseMove   PacketType = 10 // UDP relative move
	PacketMouseButton PacketType = 11 // TCP mouse button press/release
	PacketMouseWheel  PacketType = 12 // TCP mouse scroll wheel
	PacketKeyEvent    PacketType = 13 // TCP keyboard press/release
	PacketMediaKey    PacketType = 14 // TCP macOS NX_KEYTYPE_* media key
	PacketFocusSwitch PacketType = 15 // TCP focus enter/leave notification
	PacketClipSync    PacketType = 20 // TCP clipboard text/image/file metadata
)

// ModifierBitmask mirrors macOS/cross-platform modifier flags.
type ModifierFlags uint16

const (
	ModShift   ModifierFlags = 1 << 0
	ModControl ModifierFlags = 1 << 1
	ModOption  ModifierFlags = 1 << 2
	ModCommand ModifierFlags = 1 << 3
)

// MouseButton enumerates mouse buttons.
type MouseButton uint8

const (
	MouseLeft   MouseButton = 1
	MouseRight  MouseButton = 2
	MouseMiddle MouseButton = 3
	MouseX1     MouseButton = 4
	MouseX2     MouseButton = 5
)

// UDPMouseMove represents a coalesced relative mouse delta packet sent over UDP.
type UDPMouseMove struct {
	Seq       uint32
	DX        int16
	DY        int16
	Timestamp int64 // Unix microseconds
}

// MarshalUDPMouseMove encodes UDPMouseMove into a fixed 20-byte buffer.
func MarshalUDPMouseMove(m UDPMouseMove) [UDPMousePacketSize]byte {
	var buf [UDPMousePacketSize]byte
	buf[0] = UDPMagic0
	buf[1] = UDPMagic1
	buf[2] = Version
	buf[3] = byte(PacketMouseMove)
	binary.BigEndian.PutUint32(buf[4:8], m.Seq)
	binary.BigEndian.PutUint16(buf[8:10], uint16(m.DX))
	binary.BigEndian.PutUint16(buf[10:12], uint16(m.DY))
	binary.BigEndian.PutUint64(buf[12:20], uint64(m.Timestamp))
	return buf
}

// UnmarshalUDPMouseMove decodes a 20-byte UDP packet.
func UnmarshalUDPMouseMove(b []byte) (UDPMouseMove, error) {
	if len(b) < UDPMousePacketSize {
		return UDPMouseMove{}, errors.New("udp packet too short")
	}
	if b[0] != UDPMagic0 || b[1] != UDPMagic1 || b[2] != Version {
		return UDPMouseMove{}, errors.New("invalid udp header")
	}
	if PacketType(b[3]) != PacketMouseMove {
		return UDPMouseMove{}, fmt.Errorf("unexpected udp packet type %d", b[3])
	}
	return UDPMouseMove{
		Seq:       binary.BigEndian.Uint32(b[4:8]),
		DX:        int16(binary.BigEndian.Uint16(b[8:10])),
		DY:        int16(binary.BigEndian.Uint16(b[10:12])),
		Timestamp: int64(binary.BigEndian.Uint64(b[12:20])),
	}, nil
}

// TCP Frame format:
//   [1 byte: PacketType] [4 bytes: big-endian payload length] [N bytes: payload]

func WriteFrame(w io.Writer, ptype PacketType, payload []byte) error {
	if len(payload) > MaxTCPFrameSize {
		return fmt.Errorf("frame payload too large: %d", len(payload))
	}
	var hdr [5]byte
	hdr[0] = byte(ptype)
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := w.Write(payload)
		return err
	}
	return nil
}

func ReadFrame(r io.Reader) (PacketType, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	ptype := PacketType(hdr[0])
	n := binary.BigEndian.Uint32(hdr[1:5])
	if n > MaxTCPFrameSize {
		return 0, nil, fmt.Errorf("frame size %d exceeds max %d", n, MaxTCPFrameSize)
	}
	payload := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return ptype, payload, nil
}

// WriteJSONFrame marshals v as JSON and writes it as a TCP frame.
func WriteJSONFrame(w io.Writer, ptype PacketType, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFrame(w, ptype, b)
}

// AuthMessage is sent on TCP connect to authenticate the peer.
type AuthMessage struct {
	DeviceID string `json:"device_id"`
	Role     string `json:"role"`
	Secret   string `json:"secret"`
	UDPPort  int    `json:"udp_port"`
	HTTPPort int    `json:"http_port"`
}

type AuthAckMessage struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// MouseButtonEvent is sent over TCP for reliable click/release delivery.
type MouseButtonEvent struct {
	Button MouseButton `json:"button"`
	Down   bool        `json:"down"`
}

// MouseWheelEvent is sent over TCP for vertical/horizontal scrolling.
type MouseWheelEvent struct {
	DX int32 `json:"dx"`
	DY int32 `json:"dy"`
}

// KeyEvent transmits a translated macOS virtual keycode (kVK_*) and modifier flags.
type KeyEvent struct {
	MacKeyCode uint16        `json:"mac_key_code"`
	Down       bool          `json:"down"`
	Modifiers  ModifierFlags `json:"modifiers"`
}

// MediaKeyEvent transmits a macOS NX_KEYTYPE_* media key action.
type MediaKeyEvent struct {
	NXKeyType int32 `json:"nx_key_type"`
	Down      bool  `json:"down"`
}

// FocusSwitchEvent notifies a client that it gained or lost active KVM focus.
type FocusSwitchEvent struct {
	Active bool   `json:"active"`
	Edge   string `json:"edge,omitempty"` // entry edge: "left" or "right"
}

// ClipKind distinguishes text, image, and lazy file metadata clipboard syncs.
type ClipKind string

const (
	ClipKindText  ClipKind = "text"
	ClipKindImage ClipKind = "image"
	ClipKindFiles ClipKind = "files"
)

// FileMeta describes a file available for lazy HTTP download on paste.
type FileMeta struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"download_url"`
	Token       string `json:"token"`
}

// ClipSyncEvent carries clipboard updates with anti-loop metadata.
type ClipSyncEvent struct {
	OriginDeviceID string     `json:"origin_device_id"`
	ContentHash    string     `json:"content_hash"`
	Kind           ClipKind   `json:"kind"`
	Compressed     bool       `json:"compressed"` // true if Data is gzip-compressed
	Data           []byte     `json:"data,omitempty"`
	Files          []FileMeta `json:"files,omitempty"`
}
