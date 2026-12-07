package tunnel_test

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/tunnel"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAgent is a minimal agent end of the tunnel: it serves HTTP streams by
// dialing local ports and speaks the UDP channel.
type testAgent struct {
	t     *testing.T
	conn  *tls.Conn
	sess  *yamux.Session
	hello *tunnelproto.Hello
	udp   *net.UDPConn
	seq   uint64
	ports map[string]string // server id -> local address
}

// dialAgent connects a v1 tunnel, which serves the whole node.
func dialAgent(t *testing.T, port int, cert *tls.Certificate, relayFP string, ports map[string]string) (*testAgent, error) {
	return dial(t, port, cert, relayFP, nil, ports)
}

// dial connects a tunnel; with claims it is a v2 tunnel serving only those servers.
func dial(t *testing.T, port int, cert *tls.Certificate, relayFP string, claims []string, ports map[string]string) (*testAgent, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	var protos []string
	if claims != nil {
		protos = []string{tunnelproto.ALPNv2}
	}
	conn, err := tls.Dial("tcp", addr, tunnelproto.ClientTLSConfig(cert, relayFP, protos...))
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	hello, err := tunnelproto.ReadHello(conn)
	if err == nil && claims != nil {
		if err = tunnelproto.WriteClaim(conn, claims); err == nil {
			err = tunnelproto.ReadClaimResult(conn)
		}
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	sess, err := yamux.Server(conn, cfg)
	require.NoError(t, err)
	udp, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	require.NoError(t, err)
	a := &testAgent{t: t, conn: conn, sess: sess, hello: hello, udp: udp, ports: ports}
	t.Cleanup(a.close)
	go a.serve()
	return a, nil
}

func (a *testAgent) close() {
	a.sess.Close()
	a.udp.Close()
}

func (a *testAgent) serve() {
	for {
		st, err := a.sess.Accept()
		if err != nil {
			return
		}
		go func() {
			defer st.Close()
			_, id, err := tunnelproto.ReadStreamHeader(st)
			if err != nil {
				return
			}
			target, ok := a.ports[id]
			if !ok {
				_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamUnknownServer)
				return
			}
			up, err := net.Dial("tcp", target)
			if err != nil {
				_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamDialFailed)
				return
			}
			defer up.Close()
			_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamOK)
			go io.Copy(up, st)
			_, _ = io.Copy(st, up)
		}()
	}
}

func (a *testAgent) datagram(typ tunnelproto.DatagramType, server string, session uint32, payload string) []byte {
	a.seq++
	d := &tunnelproto.Datagram{Type: typ, ConnID: a.hello.ConnID, Seq: a.seq, Session: session, ServerID: server, Payload: []byte(payload)}
	b, err := d.Marshal(nil, &a.hello.Key)
	require.NoError(a.t, err)
	return b
}

func (a *testAgent) send(b []byte) {
	_, err := a.udp.Write(b)
	require.NoError(a.t, err)
}

// receive reads one datagram, or returns nil after a short wait.
func receive(t *testing.T, c *net.UDPConn, key *[tunnelproto.KeySize]byte, wait time.Duration) *tunnelproto.Datagram {
	buf := make([]byte, 2048)
	_ = c.SetReadDeadline(time.Now().Add(wait))
	n, err := c.Read(buf)
	if err != nil {
		return nil
	}
	d, err := tunnelproto.ParseDatagram(buf[:n], key)
	require.NoError(t, err)
	return d
}

type delivery struct {
	node, server string
	session      uint32
	payload      string
}

type recorder struct {
	mu   sync.Mutex
	list []delivery
}

func (r *recorder) handle(node, server string, session uint32, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, delivery{node, server, session, string(payload)})
}

func (r *recorder) all() []delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]delivery(nil), r.list...)
}

type fixture struct {
	srv     *tunnel.Server
	port    int
	relayFP string
	rec     *recorder
}

func newFixture(t *testing.T) *fixture {
	cert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	rec := &recorder{}
	srv := tunnel.New(cert, rec.handle)
	require.NoError(t, srv.Listen(0))
	t.Cleanup(func() { srv.Close() })
	return &fixture{srv: srv, port: srv.Port(), relayFP: tunnelproto.Fingerprint(cert.Certificate[0]), rec: rec}
}

func newCert(t *testing.T) (*tls.Certificate, string) {
	cert, err := tunnelproto.GenerateCert("agent")
	require.NoError(t, err)
	return cert, tunnelproto.Fingerprint(cert.Certificate[0])
}

func connected(srv *tunnel.Server, node string) bool {
	for _, st := range srv.Status() {
		if st.NodeID == node {
			return st.Connected
		}
	}
	return false
}

func TestTunnelHTTP(t *testing.T) {
	f := newFixture(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("mtui " + r.URL.Path))
	}))
	defer backend.Close()

	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}, {NodeID: "n2"}})
	_, err := dialAgent(t, f.port, cert, f.relayFP, map[string]string{
		"s1": backend.Listener.Addr().String(),
		"s2": "127.0.0.1:1", // nothing listens there
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	st, err := f.srv.OpenStream(t.Context(), "n1", "s1")
	require.NoError(t, err)
	req, _ := http.NewRequest("GET", "http://world.example/api/x", nil)
	require.NoError(t, req.Write(st))
	resp, err := http.ReadResponse(bufio.NewReader(st), req)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	assert.Equal(t, "mtui /api/x", string(body))
	st.Close()

	_, err = f.srv.OpenStream(t.Context(), "n1", "unknown")
	assert.Equal(t, tunnelproto.StreamUnknownServer, err)
	_, err = f.srv.OpenStream(t.Context(), "n1", "s2")
	assert.Equal(t, tunnelproto.StreamDialFailed, err)
	_, err = f.srv.OpenStream(t.Context(), "n2", "s1")
	assert.ErrorIs(t, err, tunnel.ErrNotConnected)

	status := f.srv.Status()
	require.Len(t, status, 2)
	assert.Equal(t, "n1", status[0].NodeID)
	assert.True(t, status[0].Connected)
	assert.NotZero(t, status[0].Since)
	assert.Positive(t, status[0].RxBytes)
	assert.Positive(t, status[0].TxBytes)
	assert.Equal(t, agentapi.TunnelState{NodeID: "n2"}, status[1])
}

func TestTunnelUDP(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	a, err := dialAgent(t, f.port, cert, f.relayFP, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	// the relay does not know where to send until the agent spoke
	assert.ErrorIs(t, f.srv.SendDatagram("n1", "s1", 1, []byte("x")), tunnel.ErrNoUDPAddress)

	a.send(a.datagram(tunnelproto.AgentKeepalive, "", 0, ""))
	ack := receive(t, a.udp, &a.hello.Key, 2*time.Second)
	require.NotNil(t, ack)
	assert.Equal(t, tunnelproto.RelayKeepaliveAck, ack.Type)

	// relay -> agent
	require.NoError(t, f.srv.SendDatagram("n1", "s1", 7, []byte("from player")))
	d := receive(t, a.udp, &a.hello.Key, 2*time.Second)
	require.NotNil(t, d)
	assert.Equal(t, tunnelproto.RelayData, d.Type)
	assert.Equal(t, uint32(7), d.Session)
	assert.Equal(t, "s1", d.ServerID)
	assert.Equal(t, "from player", string(d.Payload))
	assert.Greater(t, d.Seq, ack.Seq)

	// agent -> relay
	data := a.datagram(tunnelproto.AgentData, "s1", 7, "to player")
	a.send(data)
	require.Eventually(t, func() bool { return len(f.rec.all()) == 1 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, delivery{"n1", "s1", 7, "to player"}, f.rec.all()[0])

	// forged datagrams are dropped: wrong key, tampered payload, a reflected relay datagram
	forger, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.port})
	require.NoError(t, err)
	defer forger.Close()
	wrongKey := [tunnelproto.KeySize]byte{1}
	fake := &tunnelproto.Datagram{Type: tunnelproto.AgentData, ConnID: a.hello.ConnID, Seq: 1000, Session: 7, ServerID: "s1", Payload: []byte("forged")}
	b, _ := fake.Marshal(nil, &wrongKey)
	_, _ = forger.Write(b)
	tampered := a.datagram(tunnelproto.AgentData, "s1", 7, "tampered")
	tampered[len(tampered)-tunnelproto.MACSize-1] ^= 1
	_, _ = forger.Write(tampered)
	a.send(a.datagram(tunnelproto.RelayData, "s1", 7, "reflected"))

	// a recorded datagram replayed from another address does not take over
	_, _ = forger.Write(data)
	time.Sleep(50 * time.Millisecond)
	assert.Len(t, f.rec.all(), 1)
	require.NoError(t, f.srv.SendDatagram("n1", "s1", 7, []byte("still to the agent")))
	d = receive(t, a.udp, &a.hello.Key, 2*time.Second)
	require.NotNil(t, d)
	assert.Equal(t, "still to the agent", string(d.Payload))
	assert.Nil(t, receive(t, forger, &a.hello.Key, 50*time.Millisecond))

	// a NAT rebinding: a fresh datagram from a new address moves the agent
	moved, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.port})
	require.NoError(t, err)
	defer moved.Close()
	_, err = moved.Write(a.datagram(tunnelproto.AgentKeepalive, "", 0, ""))
	require.NoError(t, err)
	require.NotNil(t, receive(t, moved, &a.hello.Key, 2*time.Second))
	require.NoError(t, f.srv.SendDatagram("n1", "s1", 7, []byte("to the new address")))
	d = receive(t, moved, &a.hello.Key, 2*time.Second)
	require.NotNil(t, d)
	assert.Equal(t, "to the new address", string(d.Payload))
}

func TestTunnelRejects(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	stranger, _ := newCert(t)
	pending, _ := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}, {NodeID: "n2"}})

	// an agent the relay does not know
	_, err := dialAgent(t, f.port, stranger, f.relayFP, nil)
	assert.Error(t, err)
	// a node whose fingerprint has not arrived yet
	_, err = dialAgent(t, f.port, pending, f.relayFP, nil)
	assert.Error(t, err)
	// a relay with another certificate than the pinned one
	_, err = dialAgent(t, f.port, cert, fp, nil)
	assert.ErrorContains(t, err, "pinned fingerprint")

	assert.False(t, connected(f.srv, "n1"))
	assert.False(t, connected(f.srv, "n2"))
}

func TestTunnelRotationAndRemoval(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	a, err := dialAgent(t, f.port, cert, f.relayFP, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	// the agent reconnects: the new connection replaces the old one
	b, err := dialAgent(t, f.port, cert, f.relayFP, nil)
	require.NoError(t, err)
	select {
	case <-a.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("the old connection stays open")
	}
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	// the agent lost its key: the old certificate is no longer accepted
	newCert, newFP := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: newFP}})
	select {
	case <-b.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("the connection with the old certificate stays open")
	}
	_, err = dialAgent(t, f.port, cert, f.relayFP, nil)
	assert.Error(t, err)
	c, err := dialAgent(t, f.port, newCert, f.relayFP, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	// the node is unassigned
	f.srv.SetNodes(nil)
	select {
	case <-c.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("the connection of a removed node stays open")
	}
	assert.Empty(t, f.srv.Status())
}

func TestTunnelPortChange(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	a, err := dialAgent(t, f.port, cert, f.relayFP, nil)
	require.NoError(t, err)

	// pick a free port for the new endpoint
	ln, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	newPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	require.NoError(t, f.srv.Listen(newPort))
	assert.Equal(t, newPort, f.srv.Port())
	select {
	case <-a.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("tunnels stay open after a port change")
	}
	_, err = dialAgent(t, newPort, cert, f.relayFP, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)
}

// backend is an HTTP server that answers with its name.
func backend(t *testing.T, name string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(name))
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func get(t *testing.T, srv *tunnel.Server, node, server string) string {
	st, err := srv.OpenStream(t.Context(), node, server)
	require.NoError(t, err)
	defer st.Close()
	req, _ := http.NewRequest("GET", "http://world.example/", nil)
	require.NoError(t, req.Write(st))
	resp, err := http.ReadResponse(bufio.NewReader(st), req)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// tryGet is get for polling while routes change: a stream that fails, as one
// opened on a tunnel that is going away does, reads as "".
func tryGet(t *testing.T, srv *tunnel.Server, node, server string) string {
	st, err := srv.OpenStream(t.Context(), node, server)
	if err != nil {
		return ""
	}
	defer st.Close()
	req, _ := http.NewRequest("GET", "http://world.example/", nil)
	if req.Write(st) != nil {
		return ""
	}
	resp, err := http.ReadResponse(bufio.NewReader(st), req)
	if err != nil {
		return ""
	}
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// register sends a keepalive so the relay learns the tunnel's UDP address.
func (a *testAgent) register() {
	a.send(a.datagram(tunnelproto.AgentKeepalive, "", 0, ""))
	require.NotNil(a.t, receive(a.t, a.udp, &a.hello.Key, 2*time.Second))
}

// payloadTo sends a datagram for server and returns what the agent received, or "".
func payloadTo(t *testing.T, srv *tunnel.Server, node, server string, a *testAgent) string {
	require.NoError(t, srv.SendDatagram(node, server, 1, []byte("to "+server)))
	d := receive(t, a.udp, &a.hello.Key, 200*time.Millisecond)
	if d == nil {
		return ""
	}
	return string(d.Payload)
}

func TestTunnelClaims(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}, {NodeID: "n2", CertFingerprint: "ff"}})
	f.srv.SetServers(map[string]string{"s1": "n1", "s2": "n1", "s3": "n2"})

	// two relay-clients of one node, same certificate, one server each
	a1, err := dial(t, f.port, cert, f.relayFP, []string{"s1"}, map[string]string{"s1": backend(t, "mtui 1")})
	require.NoError(t, err)
	a2, err := dial(t, f.port, cert, f.relayFP, []string{"s2"}, map[string]string{"s2": backend(t, "mtui 2")})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)

	// each gets its own HTTP and UDP traffic; the relay accepts a claim
	// before it routes to it, so wait for both routes
	require.Eventually(t, func() bool { return tryGet(t, f.srv, "n1", "s1") == "mtui 1" }, 2*time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool { return tryGet(t, f.srv, "n1", "s2") == "mtui 2" }, 2*time.Second, 5*time.Millisecond)
	a1.register()
	a2.register()
	assert.Equal(t, "to s1", payloadTo(t, f.srv, "n1", "s1", a1))
	assert.Equal(t, "to s2", payloadTo(t, f.srv, "n1", "s2", a2))
	assert.Nil(t, receive(t, a1.udp, &a1.hello.Key, 50*time.Millisecond), "nothing for s2 on s1's tunnel")

	// a tunnel's game traffic counts only for its own server
	a1.send(a1.datagram(tunnelproto.AgentData, "s2", 1, "spoofed"))
	a1.send(a1.datagram(tunnelproto.AgentData, "s1", 1, "to player"))
	require.Eventually(t, func() bool { return len(f.rec.all()) == 1 }, 2*time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, []delivery{{"n1", "s1", 1, "to player"}}, f.rec.all())

	// one node in the status, its traffic summed
	status := f.srv.Status()
	require.Len(t, status, 2)
	assert.True(t, status[0].Connected)
	assert.Positive(t, status[0].RxBytes)

	// claims for a server of another node, or one without a route, are refused
	_, err = dial(t, f.port, cert, f.relayFP, []string{"s3"}, nil)
	assert.Equal(t, tunnelproto.ClaimRejected, err)
	_, err = dial(t, f.port, cert, f.relayFP, []string{"unknown"}, nil)
	assert.Equal(t, tunnelproto.ClaimRejected, err)
	_, err = dial(t, f.port, cert, f.relayFP, []string{"s1", "s3"}, nil)
	assert.Equal(t, tunnelproto.ClaimRejected, err)
	assert.Equal(t, "mtui 1", get(t, f.srv, "n1", "s1"), "a refused claim leaves the others alone")

	// the last tunnel of the node goes: disconnected
	a1.close()
	a2.close()
	require.Eventually(t, func() bool { return !connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)
}

func TestTunnelClaimWinsOverV1(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	f.srv.SetServers(map[string]string{"s1": "n1", "s2": "n1"})

	// an old agent's tunnel serves the whole node
	old, err := dialAgent(t, f.port, cert, f.relayFP, map[string]string{"s1": backend(t, "old 1"), "s2": backend(t, "old 2")})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return connected(f.srv, "n1") }, 2*time.Second, 5*time.Millisecond)
	old.register()
	assert.Equal(t, "old 1", get(t, f.srv, "n1", "s1"))
	assert.Equal(t, "to s1", payloadTo(t, f.srv, "n1", "s1", old))

	// a relay-client claims s1: s1 moves to it, s2 stays on the old tunnel
	rc, err := dial(t, f.port, cert, f.relayFP, []string{"s1"}, map[string]string{"s1": backend(t, "new 1")})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return tryGet(t, f.srv, "n1", "s1") == "new 1" }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, "old 2", get(t, f.srv, "n1", "s2"))
	rc.register()
	assert.Equal(t, "to s1", payloadTo(t, f.srv, "n1", "s1", rc))
	assert.Equal(t, "to s2", payloadTo(t, f.srv, "n1", "s2", old))

	// the claim's tunnel goes: s1 falls back to the old one
	rc.close()
	require.Eventually(t, func() bool { return tryGet(t, f.srv, "n1", "s1") == "old 1" }, 2*time.Second, 5*time.Millisecond)
}

func TestTunnelClaimReplacedAndClosed(t *testing.T) {
	f := newFixture(t)
	cert, fp := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	f.srv.SetServers(map[string]string{"s1": "n1", "s2": "n1"})
	a, err := dial(t, f.port, cert, f.relayFP, []string{"s1"}, nil)
	require.NoError(t, err)
	other, err := dial(t, f.port, cert, f.relayFP, []string{"s2"}, nil)
	require.NoError(t, err)

	// the relay-client reconnects: the new claim replaces the old connection
	b, err := dial(t, f.port, cert, f.relayFP, []string{"s1"}, map[string]string{"s1": backend(t, "b")})
	require.NoError(t, err)
	select {
	case <-a.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("the old claim stays open")
	}
	assert.Equal(t, "b", get(t, f.srv, "n1", "s1"))

	// s1 moves to another node: its claim closes, s2's stays
	f.srv.SetServers(map[string]string{"s1": "n2", "s2": "n1"})
	select {
	case <-b.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("the claim of a server that left the node stays open")
	}
	_, err = f.srv.OpenStream(t.Context(), "n1", "s1")
	assert.ErrorIs(t, err, tunnel.ErrNotConnected)
	assert.True(t, connected(f.srv, "n1"))

	// the node's certificate changes: every tunnel of it closes
	_, newFP := newCert(t)
	f.srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: newFP}})
	select {
	case <-other.sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("a claim with the old certificate stays open")
	}
	assert.False(t, connected(f.srv, "n1"))
}
