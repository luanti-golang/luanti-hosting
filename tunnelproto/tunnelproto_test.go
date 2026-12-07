package tunnelproto_test

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadOrCreateCert(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay", "tunnel.key")
	cert, fp, err := tunnelproto.LoadOrCreateCert(path, "test")
	require.NoError(t, err)
	assert.Regexp(t, `^[0-9a-f]{64}$`, fp)
	assert.Equal(t, tunnelproto.Fingerprint(cert.Certificate[0]), fp)
	st, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	// stable across restarts
	_, fp2, err := tunnelproto.LoadOrCreateCert(path, "test")
	require.NoError(t, err)
	assert.Equal(t, fp, fp2)

	// a lost key means a new fingerprint
	require.NoError(t, os.Remove(path))
	_, fp3, err := tunnelproto.LoadOrCreateCert(path, "test")
	require.NoError(t, err)
	assert.NotEqual(t, fp, fp3)

	require.NoError(t, os.WriteFile(path, []byte("garbage"), 0o600))
	_, _, err = tunnelproto.LoadOrCreateCert(path, "test")
	assert.ErrorContains(t, err, "corrupt tunnel key")

	assert.Equal(t, "abcd", tunnelproto.NormalizeFingerprint(" AB:cd "))
}

// tcpPair returns both ends of a loopback TCP connection.
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	b, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	a := <-accepted
	require.NotNil(t, a)
	return a, b
}

// handshake runs a TLS handshake over loopback and returns both sides' errors.
func handshake(t *testing.T, server, client *tls.Config) (error, error) {
	a, b := tcpPair(t)
	defer a.Close()
	defer b.Close()
	srvErr := make(chan error, 1)
	go func() {
		c := tls.Server(a, server)
		err := c.Handshake()
		if err == nil {
			// read the client's first byte so its handshake completes
			_, err = c.Read(make([]byte, 1))
		}
		c.Close()
		srvErr <- err
	}()
	c := tls.Client(b, client)
	cliErr := c.Handshake()
	if cliErr == nil {
		_, cliErr = c.Write([]byte{1})
	}
	if cliErr == nil {
		// in TLS 1.3 the client learns about a rejected certificate only on read
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) && !os.IsTimeout(err) {
			cliErr = err
		}
	}
	c.Close()
	return <-srvErr, cliErr
}

func TestTLSPinning(t *testing.T) {
	relayCert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	agentCert, err := tunnelproto.GenerateCert("agent")
	require.NoError(t, err)
	otherCert, err := tunnelproto.GenerateCert("other")
	require.NoError(t, err)
	relayFP := tunnelproto.Fingerprint(relayCert.Certificate[0])
	agentFP := tunnelproto.Fingerprint(agentCert.Certificate[0])

	var seen string
	server := tunnelproto.ServerTLSConfig(relayCert, func(fp string) error {
		seen = fp
		if fp != agentFP {
			return errors.New("unknown agent")
		}
		return nil
	})

	srvErr, cliErr := handshake(t, server, tunnelproto.ClientTLSConfig(agentCert, relayFP))
	require.NoError(t, srvErr)
	require.NoError(t, cliErr)
	assert.Equal(t, agentFP, seen)

	// an unknown agent is turned away by the relay
	srvErr, _ = handshake(t, server, tunnelproto.ClientTLSConfig(otherCert, relayFP))
	assert.ErrorContains(t, srvErr, "unknown agent")

	// the agent refuses a relay with another certificate, and an empty pin
	_, cliErr = handshake(t, server, tunnelproto.ClientTLSConfig(agentCert, tunnelproto.Fingerprint(otherCert.Certificate[0])))
	assert.ErrorContains(t, cliErr, "does not match the pinned fingerprint")
	_, cliErr = handshake(t, server, tunnelproto.ClientTLSConfig(agentCert, ""))
	assert.ErrorContains(t, cliErr, "does not match")

	// TLS 1.2 is refused
	old := tunnelproto.ClientTLSConfig(agentCert, relayFP)
	old.MaxVersion = tls.VersionTLS12
	_, cliErr = handshake(t, server, old)
	assert.Error(t, cliErr)
}

func TestHello(t *testing.T) {
	h, err := tunnelproto.NewHello()
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, tunnelproto.WriteHello(&buf, h))
	raw := append([]byte(nil), buf.Bytes()...)
	got, err := tunnelproto.ReadHello(&buf)
	require.NoError(t, err)
	assert.Equal(t, h, got)

	raw[3] = 99
	_, err = tunnelproto.ReadHello(bytes.NewReader(raw))
	assert.ErrorContains(t, err, "unsupported tunnel protocol version")
	raw[0] = 'X'
	_, err = tunnelproto.ReadHello(bytes.NewReader(raw))
	assert.ErrorContains(t, err, "not a tunnel hello")
	_, err = tunnelproto.ReadHello(bytes.NewReader(raw[:10]))
	assert.Error(t, err)
}

func TestStreamHeader(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, tunnelproto.WriteStreamHeader(&buf, tunnelproto.StreamHTTP, "server-1"))
	require.NoError(t, tunnelproto.WriteStreamResult(&buf, tunnelproto.StreamDialFailed))
	kind, id, err := tunnelproto.ReadStreamHeader(&buf)
	require.NoError(t, err)
	assert.Equal(t, tunnelproto.StreamHTTP, kind)
	assert.Equal(t, "server-1", id)
	err = tunnelproto.ReadStreamResult(&buf)
	assert.Equal(t, tunnelproto.StreamDialFailed, err)

	require.NoError(t, tunnelproto.WriteStreamResult(&buf, tunnelproto.StreamOK))
	assert.NoError(t, tunnelproto.ReadStreamResult(&buf))

	assert.Error(t, tunnelproto.WriteStreamHeader(&buf, tunnelproto.StreamHTTP, ""))
	_, _, err = tunnelproto.ReadStreamHeader(bytes.NewReader([]byte{9, 1, 1, 'x'}))
	assert.ErrorContains(t, err, "unsupported stream version")
	_, _, err = tunnelproto.ReadStreamHeader(bytes.NewReader([]byte{tunnelproto.Version, 1, 0}))
	assert.ErrorContains(t, err, "empty server id")
}

func TestDatagram(t *testing.T) {
	key := &[tunnelproto.KeySize]byte{1, 2, 3}
	other := &[tunnelproto.KeySize]byte{4, 5, 6}
	d := &tunnelproto.Datagram{
		Type: tunnelproto.RelayData, ConnID: [8]byte{9, 8, 7}, Seq: 42,
		Session: 7, ServerID: "3f1c0a2e-0000-4000-8000-000000000001", Payload: []byte("hello luanti"),
	}
	b, err := d.Marshal(nil, key)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(b)-len(d.Payload), tunnelproto.MaxOverhead)

	connID, ok := tunnelproto.PeekConnID(b)
	require.True(t, ok)
	assert.Equal(t, d.ConnID, connID)

	got, err := tunnelproto.ParseDatagram(b, key)
	require.NoError(t, err)
	assert.Equal(t, d, got)

	_, err = tunnelproto.ParseDatagram(b, other)
	assert.ErrorIs(t, err, tunnelproto.ErrBadMAC)

	// any changed byte breaks the MAC: payload, session, type
	for _, i := range []int{len(b) - tunnelproto.MACSize - 1, 18, 0} {
		bad := append([]byte(nil), b...)
		bad[i] ^= 1
		_, err = tunnelproto.ParseDatagram(bad, key)
		assert.ErrorIs(t, err, tunnelproto.ErrBadMAC, "byte %d", i)
	}
	_, err = tunnelproto.ParseDatagram(b[:20], key)
	assert.Error(t, err)

	// a keepalive has no data part
	ka := &tunnelproto.Datagram{Type: tunnelproto.AgentKeepalive, ConnID: d.ConnID, Seq: 1}
	b, err = ka.Marshal(nil, key)
	require.NoError(t, err)
	got, err = tunnelproto.ParseDatagram(b, key)
	require.NoError(t, err)
	assert.Equal(t, ka, got)

	_, err = (&tunnelproto.Datagram{Type: tunnelproto.AgentData}).Marshal(nil, key)
	assert.Error(t, err, "data needs a server id")
}

func TestClaim(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, tunnelproto.WriteClaim(&buf, []string{"server-1", "server-2"}))
	require.NoError(t, tunnelproto.WriteClaimResult(&buf, tunnelproto.ClaimRejected))
	ids, err := tunnelproto.ReadClaim(&buf)
	require.NoError(t, err)
	assert.Equal(t, []string{"server-1", "server-2"}, ids)
	assert.Equal(t, tunnelproto.ClaimRejected, tunnelproto.ReadClaimResult(&buf))
	require.NoError(t, tunnelproto.WriteClaimResult(&buf, tunnelproto.ClaimOK))
	assert.NoError(t, tunnelproto.ReadClaimResult(&buf))

	assert.Error(t, tunnelproto.WriteClaim(&buf, nil))
	assert.Error(t, tunnelproto.WriteClaim(&buf, []string{""}))
	_, err = tunnelproto.ReadClaim(bytes.NewReader([]byte{9, 1, 1, 'x'}))
	assert.ErrorContains(t, err, "unsupported claim version")
	_, err = tunnelproto.ReadClaim(bytes.NewReader([]byte{tunnelproto.ClaimVersion, 0}))
	assert.ErrorContains(t, err, "empty claim")
	_, err = tunnelproto.ReadClaim(bytes.NewReader([]byte{tunnelproto.ClaimVersion, 2, 1, 'x'}))
	assert.Error(t, err, "truncated")
}

// negotiated runs a handshake and returns the protocol the client ends up with.
func negotiated(t *testing.T, server, client *tls.Config) string {
	a, b := tcpPair(t)
	defer a.Close()
	defer b.Close()
	go func() {
		c := tls.Server(a, server)
		if c.Handshake() == nil {
			_, _ = c.Read(make([]byte, 1))
		}
		c.Close()
	}()
	c := tls.Client(b, client)
	require.NoError(t, c.Handshake())
	defer c.Close()
	return c.ConnectionState().NegotiatedProtocol
}

func TestALPN(t *testing.T) {
	relayCert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	nodeCert, err := tunnelproto.GenerateCert("node")
	require.NoError(t, err)
	relayFP := tunnelproto.Fingerprint(relayCert.Certificate[0])
	server := tunnelproto.ServerTLSConfig(relayCert, func(string) error { return nil })

	// a v2 client gets v2, an old client that offers nothing gets no protocol (v1)
	assert.Equal(t, tunnelproto.ALPNv2, negotiated(t, server, tunnelproto.ClientTLSConfig(nodeCert, relayFP, tunnelproto.ALPNv2)))
	assert.Equal(t, "", negotiated(t, server, tunnelproto.ClientTLSConfig(nodeCert, relayFP)))

	// an old relay offers nothing: the v2 client sees no protocol and knows the relay is too old
	old := tunnelproto.ServerTLSConfig(relayCert, func(string) error { return nil })
	old.NextProtos = nil
	assert.Equal(t, "", negotiated(t, old, tunnelproto.ClientTLSConfig(nodeCert, relayFP, tunnelproto.ALPNv2)))
}

func TestLoadCert(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tunnel.key")
	_, err := os.Stat(path)
	require.True(t, os.IsNotExist(err))
	_, _, err = tunnelproto.LoadCert(path)
	assert.Error(t, err, "not created")

	_, fp, err := tunnelproto.LoadOrCreateCert(path, "node")
	require.NoError(t, err)
	_, fp2, err := tunnelproto.LoadCert(path)
	require.NoError(t, err)
	assert.Equal(t, fp, fp2)
}
