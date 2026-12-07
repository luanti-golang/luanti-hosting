package tunnelproto

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// Version is the tunnel protocol version, carried in the hello and in every
// stream header. Both sides refuse other versions.
const Version = 1

var helloMagic = [3]byte{'L', 'H', 'T'}

const (
	ConnIDSize = 8
	KeySize    = 32
	helloSize  = len(helloMagic) + 1 + ConnIDSize + KeySize
)

// Hello is what the relay writes on a new tunnel connection right after the
// TLS handshake, before the stream multiplexer starts. The agent uses ConnID
// and Key for its datagrams on the UDP channel.
type Hello struct {
	ConnID [ConnIDSize]byte
	Key    [KeySize]byte
}

// NewHello returns a hello with a random connection id and key.
func NewHello() (*Hello, error) {
	h := &Hello{}
	if _, err := rand.Read(h.ConnID[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(h.Key[:]); err != nil {
		return nil, err
	}
	return h, nil
}

func WriteHello(w io.Writer, h *Hello) error {
	b := make([]byte, 0, helloSize)
	b = append(b, helloMagic[:]...)
	b = append(b, Version)
	b = append(b, h.ConnID[:]...)
	b = append(b, h.Key[:]...)
	_, err := w.Write(b)
	return err
}

func ReadHello(r io.Reader) (*Hello, error) {
	b := make([]byte, helloSize)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("reading the tunnel hello: %w", err)
	}
	if [3]byte(b[:3]) != helloMagic {
		return nil, errors.New("not a tunnel hello")
	}
	if b[3] != Version {
		return nil, fmt.Errorf("unsupported tunnel protocol version %d (want %d)", b[3], Version)
	}
	h := &Hello{}
	copy(h.ConnID[:], b[4:4+ConnIDSize])
	copy(h.Key[:], b[4+ConnIDSize:])
	return h, nil
}

// StreamKind says what a multiplexed stream carries.
type StreamKind byte

const (
	// StreamHTTP is a TCP connection to a server's mtui port. The relay
	// speaks HTTP over it; the agent only pipes bytes.
	StreamHTTP StreamKind = 1
)

// StreamResult is the agent's one-byte answer to a stream header.
type StreamResult byte

const (
	StreamOK            StreamResult = 0
	StreamUnknownServer StreamResult = 1
	StreamDialFailed    StreamResult = 2
	StreamBadRequest    StreamResult = 3
)

func (r StreamResult) Error() string {
	switch r {
	case StreamOK:
		return "ok"
	case StreamUnknownServer:
		return "the agent does not know the server"
	case StreamDialFailed:
		return "the agent could not reach the server"
	case StreamBadRequest:
		return "the agent rejected the stream"
	}
	return fmt.Sprintf("stream result %d", byte(r))
}

const maxServerIDLen = 255

// WriteStreamHeader opens a stream: version, kind and the server it is for.
// The agent maps the server to its local port from its own desired state.
func WriteStreamHeader(w io.Writer, kind StreamKind, serverID string) error {
	if len(serverID) == 0 || len(serverID) > maxServerIDLen {
		return errors.New("invalid server id length")
	}
	b := make([]byte, 0, 3+len(serverID))
	b = append(b, Version, byte(kind), byte(len(serverID)))
	b = append(b, serverID...)
	_, err := w.Write(b)
	return err
}

func ReadStreamHeader(r io.Reader) (StreamKind, string, error) {
	var h [3]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, "", err
	}
	if h[0] != Version {
		return 0, "", fmt.Errorf("unsupported stream version %d", h[0])
	}
	if h[2] == 0 {
		return 0, "", errors.New("empty server id")
	}
	id := make([]byte, h[2])
	if _, err := io.ReadFull(r, id); err != nil {
		return 0, "", err
	}
	return StreamKind(h[1]), string(id), nil
}

func WriteStreamResult(w io.Writer, res StreamResult) error {
	_, err := w.Write([]byte{byte(res)})
	return err
}

// ReadStreamResult returns nil for StreamOK and the result as error otherwise.
func ReadStreamResult(r io.Reader) error {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return fmt.Errorf("reading the stream result: %w", err)
	}
	if res := StreamResult(b[0]); res != StreamOK {
		return res
	}
	return nil
}

// Protocol versions are negotiated through TLS ALPN. A client that offers no
// protocol speaks v1: one tunnel serves the whole node. A v2 client writes a
// claim after the hello and serves only the servers it claimed, so one node
// can hold many tunnels, one per relay-client.
const (
	ALPNv1 = "lht/1"
	ALPNv2 = "lht/2"
)

// ClaimVersion is the first byte of a claim.
const ClaimVersion = 1

const maxClaim = 255

// ClaimResult is the relay's one-byte answer to a claim.
type ClaimResult byte

const (
	ClaimOK       ClaimResult = 0
	ClaimRejected ClaimResult = 1 // a server is not routed to the node
)

func (r ClaimResult) Error() string {
	switch r {
	case ClaimOK:
		return "ok"
	case ClaimRejected:
		return "the relay rejected the claim: the server is not routed to this node (yet)"
	}
	return fmt.Sprintf("claim result %d", byte(r))
}

// WriteClaim names the servers a v2 tunnel serves:
//
//	version(1) count(1) [len(1) server_id]...
func WriteClaim(w io.Writer, serverIDs []string) error {
	if len(serverIDs) == 0 || len(serverIDs) > maxClaim {
		return errors.New("invalid number of claimed servers")
	}
	b := []byte{ClaimVersion, byte(len(serverIDs))}
	for _, id := range serverIDs {
		if len(id) == 0 || len(id) > maxServerIDLen {
			return errors.New("invalid server id length")
		}
		b = append(b, byte(len(id)))
		b = append(b, id...)
	}
	_, err := w.Write(b)
	return err
}

func ReadClaim(r io.Reader) ([]string, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, fmt.Errorf("reading the claim: %w", err)
	}
	if h[0] != ClaimVersion {
		return nil, fmt.Errorf("unsupported claim version %d", h[0])
	}
	if h[1] == 0 {
		return nil, errors.New("empty claim")
	}
	ids := make([]string, 0, h[1])
	for range int(h[1]) {
		var n [1]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return nil, fmt.Errorf("reading the claim: %w", err)
		}
		if n[0] == 0 {
			return nil, errors.New("empty server id in the claim")
		}
		id := make([]byte, n[0])
		if _, err := io.ReadFull(r, id); err != nil {
			return nil, fmt.Errorf("reading the claim: %w", err)
		}
		ids = append(ids, string(id))
	}
	return ids, nil
}

func WriteClaimResult(w io.Writer, res ClaimResult) error {
	_, err := w.Write([]byte{byte(res)})
	return err
}

// ReadClaimResult returns nil for ClaimOK and the result as error otherwise.
func ReadClaimResult(r io.Reader) error {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return fmt.Errorf("reading the claim result: %w", err)
	}
	if res := ClaimResult(b[0]); res != ClaimOK {
		return res
	}
	return nil
}
