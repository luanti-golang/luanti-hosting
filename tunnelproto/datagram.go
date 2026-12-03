package tunnelproto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// DatagramType is the first byte of a datagram on the tunnel's UDP channel.
// The direction is part of the type, so a datagram cannot be reflected back
// to its sender.
type DatagramType byte

const (
	// agent -> relay
	AgentData      DatagramType = 0x01 // game traffic from a server to a player
	AgentKeepalive DatagramType = 0x02 // registers the agent's address, keeps its NAT mapping open
	// relay -> agent
	RelayData         DatagramType = 0x81 // game traffic from a player to a server
	RelayKeepaliveAck DatagramType = 0x82 // answer to AgentKeepalive
)

// MACSize is the length of the truncated HMAC-SHA256 that ends every datagram.
const MACSize = 16

const (
	baseHeaderSize = 1 + ConnIDSize + 8 // type, conn id, seq
	// MaxOverhead is the most a datagram adds to a game packet.
	MaxOverhead = baseHeaderSize + 4 + 1 + maxServerIDLen + MACSize
)

// Datagram is one message on the UDP channel:
//
//	type(1) conn_id(8) seq(8) [session(4) len(1) server_id payload] mac(16)
//
// The bracketed part is only present in the data types. Seq counts up per
// sender and connection; the relay uses it so that a replayed datagram
// cannot move the agent's registered address.
type Datagram struct {
	Type     DatagramType
	ConnID   [ConnIDSize]byte
	Seq      uint64
	Session  uint32
	ServerID string
	Payload  []byte
}

func (t DatagramType) isData() bool { return t == AgentData || t == RelayData }

// Marshal appends the datagram with its MAC to buf and returns the result.
func (d *Datagram) Marshal(buf []byte, key *[KeySize]byte) ([]byte, error) {
	if d.Type.isData() && (len(d.ServerID) == 0 || len(d.ServerID) > maxServerIDLen) {
		return nil, errors.New("invalid server id length")
	}
	start := len(buf)
	buf = append(buf, byte(d.Type))
	buf = append(buf, d.ConnID[:]...)
	buf = binary.BigEndian.AppendUint64(buf, d.Seq)
	if d.Type.isData() {
		buf = binary.BigEndian.AppendUint32(buf, d.Session)
		buf = append(buf, byte(len(d.ServerID)))
		buf = append(buf, d.ServerID...)
		buf = append(buf, d.Payload...)
	}
	return append(buf, mac(key, buf[start:])...), nil
}

func mac(key *[KeySize]byte, data []byte) []byte {
	h := hmac.New(sha256.New, key[:])
	h.Write(data)
	return h.Sum(nil)[:MACSize]
}

var (
	ErrShortDatagram = errors.New("datagram too short")
	ErrBadMAC        = errors.New("datagram MAC mismatch")
)

// PeekConnID returns the connection id of a raw datagram, so the receiver can
// pick the key to verify it with.
func PeekConnID(b []byte) ([ConnIDSize]byte, bool) {
	if len(b) < baseHeaderSize+MACSize {
		return [ConnIDSize]byte{}, false
	}
	return [ConnIDSize]byte(b[1 : 1+ConnIDSize]), true
}

// ParseDatagram checks the MAC and decodes b. The payload aliases b.
func ParseDatagram(b []byte, key *[KeySize]byte) (*Datagram, error) {
	if len(b) < baseHeaderSize+MACSize {
		return nil, ErrShortDatagram
	}
	body, sum := b[:len(b)-MACSize], b[len(b)-MACSize:]
	if !hmac.Equal(sum, mac(key, body)) {
		return nil, ErrBadMAC
	}
	d := &Datagram{
		Type:   DatagramType(body[0]),
		ConnID: [ConnIDSize]byte(body[1 : 1+ConnIDSize]),
		Seq:    binary.BigEndian.Uint64(body[1+ConnIDSize : baseHeaderSize]),
	}
	if !d.Type.isData() {
		return d, nil
	}
	rest := body[baseHeaderSize:]
	if len(rest) < 5 {
		return nil, ErrShortDatagram
	}
	d.Session = binary.BigEndian.Uint32(rest)
	n := int(rest[4])
	rest = rest[5:]
	if n == 0 || len(rest) < n {
		return nil, ErrShortDatagram
	}
	d.ServerID = string(rest[:n])
	d.Payload = rest[n:]
	return d, nil
}
