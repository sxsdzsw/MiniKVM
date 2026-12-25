package proto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	UDPMagic0 byte = 'M'
	UDPMagic1 byte = 'K'
	Version   byte = 1

	UDPMousePacketSize = 20
	MaxTCPFrameSize    = 32 * 1024 * 1024
)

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
	PacketReturnEdge  PacketType = 16 // TCP client -> master: cursor hit return edge
	PacketLockScreen  PacketType = 17 // TCP master -> all clients: lock screen immediately
	PacketUnlockHint  PacketType = 18 // TCP peer -> peer: trigger local auto-unlock (no credentials on wire)
	PacketClipSync    PacketType = 20 // TCP clipboard text/image/file metadata
	PacketDragEnter   PacketType = 21 // TCP source -> target: cross-screen drag handoff payload
	PacketDragEnd     PacketType = 22 // TCP target -> source: cross-screen drag finished or canceled
)

type ModifierFlags uint16

const (
	ModShift   ModifierFlags = 1 << 0
	ModControl ModifierFlags = 1 << 1
	ModOption  ModifierFlags = 1 << 2
	ModCommand ModifierFlags = 1 << 3
)

type MouseButton uint8

const (
	MouseLeft   MouseButton = 1
	MouseRight  MouseButton = 2
	MouseMiddle MouseButton = 3
	MouseX1     MouseButton = 4
	MouseX2     MouseButton = 5
)

type UDPMouseMove struct {
	Seq       uint32
	DX        int16
	DY        int16
	Timestamp int64
}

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

func WriteJSONFrame(w io.Writer, ptype PacketType, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFrame(w, ptype, b)
}

type AuthMessage struct {
	DeviceID string `json:"device_id"`
	Role     string `json:"role"`
	Platform string `json:"platform,omitempty"`
	Secret   string `json:"secret"`
	UDPPort  int    `json:"udp_port"`
	HTTPPort int    `json:"http_port"`
}

type AuthAckMessage struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

type MouseButtonEvent struct {
	Button MouseButton `json:"button"`
	Down   bool        `json:"down"`
}

type MouseWheelEvent struct {
	DX int32 `json:"dx"`
	DY int32 `json:"dy"`
}

type KeyEvent struct {
	SourceOS   string        `json:"source_os,omitempty"`
	MacKeyCode uint16        `json:"mac_key_code"`
	WinVK      uint32        `json:"win_vk,omitempty"`
	Down       bool          `json:"down"`
	Modifiers  ModifierFlags `json:"modifiers"`
}

type MediaKeyEvent struct {
	NXKeyType int32 `json:"nx_key_type"`
	Down      bool  `json:"down"`
}

// FocusSwitchEvent notifies a client that it gained or lost active KVM focus.
// MasterEdge is which edge of Master this client sits on ("left" or "right").
// EntryNormY is the vertical entry position ratio [0.0, 1.0].
type FocusSwitchEvent struct {
	Active     bool    `json:"active"`
	MasterEdge string  `json:"master_edge,omitempty"`
	EntryNormY float64 `json:"entry_norm_y"`
	ViaHotkey  bool    `json:"via_hotkey,omitempty"`
}

// ReturnEdgeEvent is sent by a Mac client when the cursor crosses back toward Master.
type ReturnEdgeEvent struct {
	NormY float64 `json:"norm_y"`
}

// LockScreenEvent tells all connected Macs to lock their screens immediately.
type LockScreenEvent struct {
	Reason string `json:"reason,omitempty"`
}

// UnlockHintEvent asks peers to run local auto-unlock if enabled and locked.
// Credentials are never transmitted over the network.
type UnlockHintEvent struct {
	OriginDeviceID string `json:"origin_device_id"`
	Reason         string `json:"reason,omitempty"`
}

type ClipKind string

const (
	ClipKindText  ClipKind = "text"
	ClipKindImage ClipKind = "image"
	ClipKindFiles ClipKind = "files"
)

type FileMeta struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"download_url"`
	Token       string `json:"token"`
	IsDir       bool   `json:"is_dir,omitempty"`
}

type ClipSyncEvent struct {
	OriginDeviceID string     `json:"origin_device_id"`
	ContentHash    string     `json:"content_hash"`
	Kind           ClipKind   `json:"kind"`
	Compressed     bool       `json:"compressed"`
	Data           []byte     `json:"data,omitempty"`
	Files          []FileMeta `json:"files,omitempty"`
}

// DragEnterEvent hands off an active OS drag-and-drop session across screen edges.
type DragEnterEvent struct {
	DragID         string     `json:"drag_id"`
	OriginDeviceID string     `json:"origin_device_id"`
	MasterEdge     string     `json:"master_edge,omitempty"`
	EntryNormY     float64    `json:"entry_norm_y"`
	Kind           ClipKind   `json:"kind"`
	Compressed     bool       `json:"compressed,omitempty"`
	Data           []byte     `json:"data,omitempty"`
	Files          []FileMeta `json:"files,omitempty"`
	TotalSize      int64      `json:"total_size"`
}

// DragEndEvent notifies the source device that a cross-screen drag finished or was canceled.
type DragEndEvent struct {
	DragID    string `json:"drag_id"`
	Completed bool   `json:"completed"`
	Reason    string `json:"reason,omitempty"`
}
