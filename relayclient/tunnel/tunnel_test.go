package tunnel_test

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/httpproxy"
	relaytunnel "github.com/luanti-hosting/luanti-hosting/relay/tunnel"
	"github.com/luanti-hosting/luanti-hosting/relay/udp"
	"github.com/luanti-hosting/luanti-hosting/relayclient/tunnel"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gameServer is a stand-in for one Luanti server on the node: mtui over HTTP
// (with a WebSocket echo) and the engine as a UDP echo, on the same port.
type gameServer struct {
	port int
	http *httptest.Server
}

func (g *gameServer) target() tunnel.Target {
	addr := "127.0.0.1:" + strconv.Itoa(g.port)
	return tunnel.Target{Engine: addr, UI: addr}
}

func newGameServer(t *testing.T, name string) *gameServer {
	for range 20 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		port := ln.Addr().(*net.TCPAddr).Port
		uc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			ln.Close()
			continue // the UDP port of that number is taken; try another
		}
		go func() {
			buf := make([]byte, 2048)
			for {
				n, from, err := uc.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				uc.WriteToUDPAddrPort(append([]byte(name+":"), buf[:n]...), from)
			}
		}()
		hs := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Upgrade") == "websocket" {
				conn, rw, _ := w.(http.Hijacker).Hijack()
				defer conn.Close()
				rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
				rw.Flush()
				b := make([]byte, 64)
				n, _ := rw.Read(b)
				rw.Write(append([]byte(name+" ws:"), b[:n]...))
				rw.Flush()
				return
			}
			io.WriteString(w, name+" "+r.Host+" "+r.Header.Get("X-Forwarded-For"))
		})}}
		hs.Start()
		t.Cleanup(func() { hs.Close(); uc.Close() })
		return &gameServer{port: port, http: hs}
	}
	t.Fatal("no port free for both TCP and UDP")
	return nil
}

// relayHost is the relay side, wired like relay.Relay does it.
type relayHost struct {
	t      *testing.T
	cert   *tls.Certificate
	fp     string
	tunnel *relaytunnel.Server
	udp    *udp.Forwarder
	proxy  *httpproxy.Proxy
	front  *httptest.Server
	port   int
}

func newRelay(t *testing.T, port int) *relayHost {
	cert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	return newRelayWithCert(t, port, cert)
}

// newRelayWithCert starts a relay with a given key, as after a restart.
func newRelayWithCert(t *testing.T, port int, cert *tls.Certificate) *relayHost {
	r := &relayHost{t: t, cert: cert, fp: tunnelproto.Fingerprint(cert.Certificate[0])}
	r.tunnel = relaytunnel.New(cert, func(node, server string, session uint32, payload []byte) {
		r.udp.FromAgent(node, server, session, payload)
	})
	r.udp = udp.New(r.tunnel)
	r.proxy = httpproxy.New(r.tunnel)
	r.front = httptest.NewServer(r.proxy)
	require.NoError(t, r.tunnel.Listen(port))
	r.port = r.tunnel.Port()
	t.Cleanup(r.close)
	return r
}

func (r *relayHost) close() {
	r.front.Close()
	r.proxy.Close()
	r.udp.Close()
	r.tunnel.Close()
}

func (r *relayHost) desired() *agentapi.DesiredRelay {
	return &agentapi.DesiredRelay{Endpoint: "127.0.0.1:" + strconv.Itoa(r.port), CertFingerprint: r.fp}
}

func (r *relayHost) connected(node string) bool {
	for _, st := range r.tunnel.Status() {
		if st.NodeID == node {
			return st.Connected
		}
	}
	return false
}

func freeUDP(t *testing.T) int {
	c, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func newAgent(t *testing.T) (*tunnel.Client, string) {
	cert, err := tunnelproto.GenerateCert("agent")
	require.NoError(t, err)
	c := tunnel.New(cert)
	c.Keepalive = 50 * time.Millisecond
	c.MinBackoff = 20 * time.Millisecond
	c.MaxBackoff = 100 * time.Millisecond
	t.Cleanup(c.Close)
	return c, tunnelproto.Fingerprint(cert.Certificate[0])
}

func player(t *testing.T, port int) *net.UDPConn {
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

// roundTrip sends msg until the echo arrives: the first packets may get lost
// while the agent's UDP address is not registered yet.
func roundTrip(t *testing.T, c *net.UDPConn, msg string) string {
	buf := make([]byte, 2048)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, err := c.Write([]byte(msg))
		require.NoError(t, err)
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if n, err := c.Read(buf); err == nil {
			return string(buf[:n])
		}
	}
	t.Fatalf("no answer to %q", msg)
	return ""
}

func httpGet(t *testing.T, r *relayHost, host string) (int, string) {
	req, _ := http.NewRequest("GET", r.front.URL+"/", nil)
	req.Host = host
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestTunnelEndToEnd(t *testing.T) {
	g1, g2 := newGameServer(t, "g1"), newGameServer(t, "g2")
	r := newRelay(t, 0)
	agent, agentFP := newAgent(t)

	pub1, pub2 := freeUDP(t), freeUDP(t)
	r.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agentFP}})
	st := r.udp.Apply([]agentapi.UDPRoute{
		{ServerID: "s1", PublicPort: pub1, NodeID: "n1"},
		{ServerID: "s2", PublicPort: pub2, NodeID: "n1"},
	})
	require.Equal(t, "OK", st[0].State)
	r.proxy.SetRoutes([]agentapi.HTTPRoute{
		{ServerID: "s1", FQDN: "one.example.org", NodeID: "n1"},
		{ServerID: "s2", FQDN: "two.example.org", NodeID: "n1"},
	})

	assert.Equal(t, &agentapi.TunnelInfo{}, agent.Info())
	agent.Apply(r.desired(), map[string]tunnel.Target{"s1": g1.target(), "s2": g2.target()})
	require.Eventually(t, func() bool { return r.connected("n1") && agent.Info().Connected }, 5*time.Second, 10*time.Millisecond)
	assert.NotZero(t, agent.Info().Since)

	// game traffic: two players on s1, one on s2, each gets its own answers
	a, b, c := player(t, pub1), player(t, pub1), player(t, pub2)
	assert.Equal(t, "g1:hello from a", roundTrip(t, a, "hello from a"))
	assert.Equal(t, "g1:hello from b", roundTrip(t, b, "hello from b"))
	assert.Equal(t, "g2:hello from c", roundTrip(t, c, "hello from c"))
	assert.Equal(t, "g1:again", roundTrip(t, a, "again"))

	// mtui over HTTP, routed by Host
	code, body := httpGet(t, r, "one.example.org")
	assert.Equal(t, 200, code)
	assert.Equal(t, "g1 one.example.org 203.0.113.9", body)
	_, body = httpGet(t, r, "two.example.org")
	assert.Equal(t, "g2 two.example.org 203.0.113.9", body)

	// and a WebSocket upgrade
	conn, err := net.Dial("tcp", r.front.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "GET /ws HTTP/1.1\r\nHost: one.example.org\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	require.NoError(t, err)
	assert.Equal(t, 101, resp.StatusCode)
	io.WriteString(conn, "ping")
	buf := make([]byte, 64)
	n, err := br.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "g1 ws:ping", string(buf[:n]))

	// a server the agent no longer runs is refused, even if the relay still routes it
	// (a new stream: open ones end when the server's mtui container goes)
	agent.Apply(r.desired(), map[string]tunnel.Target{"s1": g1.target()})
	r.proxy.Close()
	code, body = httpGet(t, r, "two.example.org")
	assert.Equal(t, 502, code)
	assert.Contains(t, body, "does not know the server")

	// the relay counts traffic
	for _, ts := range r.tunnel.Status() {
		assert.Positive(t, ts.RxBytes)
		assert.Positive(t, ts.TxBytes)
	}

	// unassigning closes the tunnel on both sides
	agent.Apply(nil, nil)
	assert.False(t, agent.Info().Connected)
	require.Eventually(t, func() bool { return !r.connected("n1") }, 5*time.Second, 10*time.Millisecond)
}

func TestTunnelReconnects(t *testing.T) {
	g := newGameServer(t, "g")
	r := newRelay(t, 0)
	port := r.port
	agent, agentFP := newAgent(t)
	pub := freeUDP(t)
	routes := []agentapi.UDPRoute{{ServerID: "s1", PublicPort: pub, NodeID: "n1"}}
	nodes := []agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agentFP}}
	r.tunnel.SetNodes(nodes)
	r.udp.Apply(routes)

	agent.Apply(r.desired(), map[string]tunnel.Target{"s1": g.target()})
	require.Eventually(t, func() bool { return r.connected("n1") }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "g:1", roundTrip(t, player(t, pub), "1"))

	// the relay restarts on the same port with the same key
	r.close()
	require.Eventually(t, func() bool { return !agent.Info().Connected }, 5*time.Second, 10*time.Millisecond)
	r2 := newRelayWithCert(t, port, r.cert)
	r2.tunnel.SetNodes(nodes)
	r2.udp.Apply(routes)
	require.Eventually(t, func() bool { return r2.connected("n1") && agent.Info().Connected }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "g:2", roundTrip(t, player(t, pub), "2"))
}

func TestTunnelKeyRotation(t *testing.T) {
	g := newGameServer(t, "g")
	r := newRelay(t, 0)
	agent, agentFP := newAgent(t)
	r.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agentFP}})
	r.proxy.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "one.example.org", NodeID: "n1"}})
	ports := map[string]tunnel.Target{"s1": g.target()}

	// the agent refuses a relay whose certificate does not match the pin
	wrong := r.desired()
	wrong.CertFingerprint = agentFP
	agent.Apply(wrong, ports)
	time.Sleep(200 * time.Millisecond)
	assert.False(t, r.connected("n1"))
	assert.False(t, agent.Info().Connected)

	// the right pin arrives with the next desired state
	agent.Apply(r.desired(), ports)
	require.Eventually(t, func() bool { return r.connected("n1") }, 5*time.Second, 10*time.Millisecond)

	// the relay lost its key: a new relay certificate, pinned anew after a poll
	r2 := newRelay(t, 0)
	r2.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agentFP}})
	r2.proxy.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "one.example.org", NodeID: "n1"}})
	agent.Apply(r2.desired(), ports)
	require.Eventually(t, func() bool { return r2.connected("n1") }, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return !r.connected("n1") }, 5*time.Second, 10*time.Millisecond)
	code, _ := httpGet(t, r2, "one.example.org")
	assert.Equal(t, 200, code)

	// the agent lost its key: the relay drops the old certificate and
	// accepts the new one once the manager passes it on
	agent2, agent2FP := newAgent(t)
	agent.Close()
	agent2.Apply(r2.desired(), ports)
	time.Sleep(200 * time.Millisecond)
	assert.False(t, r2.connected("n1"), "the new certificate is not known yet")
	r2.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agent2FP}})
	require.Eventually(t, func() bool { return r2.connected("n1") && agent2.Info().Connected }, 5*time.Second, 10*time.Millisecond)
	code, _ = httpGet(t, r2, "one.example.org")
	assert.Equal(t, 200, code)
}

func TestForgedDatagramsDoNotReachTheEngine(t *testing.T) {
	g := newGameServer(t, "g")
	r := newRelay(t, 0)
	agent, agentFP := newAgent(t)
	pub := freeUDP(t)
	r.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: agentFP}})
	r.udp.Apply([]agentapi.UDPRoute{{ServerID: "s1", PublicPort: pub, NodeID: "n1"}})
	agent.Apply(r.desired(), map[string]tunnel.Target{"s1": g.target()})
	require.Eventually(t, func() bool { return r.connected("n1") }, 5*time.Second, 10*time.Millisecond)
	p := player(t, pub)
	assert.Equal(t, "g:ok", roundTrip(t, p, "ok"))

	// a forger sending relay data with a guessed key toward the relay's
	// tunnel port reaches nobody: the relay drops relay-typed and bad-MAC datagrams
	forger := player(t, r.port)
	fake := &tunnelproto.Datagram{Type: tunnelproto.AgentData, Seq: 1 << 40, Session: 1, ServerID: "s1", Payload: []byte("forged")}
	b, err := fake.Marshal(nil, &[tunnelproto.KeySize]byte{7})
	require.NoError(t, err)
	_, _ = forger.Write(b)
	_ = p.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	_, err = p.Read(make([]byte, 64))
	assert.Error(t, err, "the player receives nothing forged")
	assert.Equal(t, "g:still ok", roundTrip(t, p, "still ok"))
}

func TestTunnelClaim(t *testing.T) {
	g1, g2 := newGameServer(t, "g1"), newGameServer(t, "g2")
	r := newRelay(t, 0)
	cert, err := tunnelproto.GenerateCert("node")
	require.NoError(t, err)
	fp := tunnelproto.Fingerprint(cert.Certificate[0])
	r.tunnel.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: fp}})
	pub1, pub2 := freeUDP(t), freeUDP(t)
	routes := []agentapi.UDPRoute{{ServerID: "s1", PublicPort: pub1, NodeID: "n1"}, {ServerID: "s2", PublicPort: pub2, NodeID: "n1"}}
	r.udp.Apply(routes)

	// two relay-clients with the node's certificate, one per server
	client := func(server string, g *gameServer) *tunnel.Client {
		c := tunnel.New(cert)
		c.Claim = []string{server}
		c.Keepalive = 50 * time.Millisecond
		c.MinBackoff = 20 * time.Millisecond
		c.MaxBackoff = 50 * time.Millisecond
		t.Cleanup(c.Close)
		c.Apply(r.desired(), map[string]tunnel.Target{server: g.target()})
		return c
	}
	c1 := client("s1", g1)

	// the relay does not route s1 to the node yet: the claim is refused
	require.Eventually(t, func() bool {
		return c1.State().Err == tunnelproto.ClaimRejected
	}, 5*time.Second, 10*time.Millisecond)
	assert.False(t, c1.State().Connected)

	r.tunnel.SetServers(map[string]string{"s1": "n1", "s2": "n1"})
	c2 := client("s2", g2)
	require.Eventually(t, func() bool { return c1.State().Connected && c2.State().Connected }, 5*time.Second, 10*time.Millisecond)
	assert.NoError(t, c1.State().Err)
	assert.Equal(t, "g1:a", roundTrip(t, player(t, pub1), "a"))
	assert.Equal(t, "g2:b", roundTrip(t, player(t, pub2), "b"))

	// one relay-client goes: only its server is cut off
	c1.Close()
	assert.Equal(t, "g2:c", roundTrip(t, player(t, pub2), "c"))
	assert.True(t, r.connected("n1"))
}

func TestTunnelRelayTooOld(t *testing.T) {
	// a relay from before v2: it offers no ALPN protocol and sends the hello
	relayCert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	cfg := tunnelproto.ServerTLSConfig(relayCert, func(string) error { return nil })
	cfg.NextProtos = nil
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	require.NoError(t, err)
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			h, _ := tunnelproto.NewHello()
			_ = tunnelproto.WriteHello(c, h)
			go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
		}
	}()

	cert, err := tunnelproto.GenerateCert("node")
	require.NoError(t, err)
	c := tunnel.New(cert)
	c.Claim = []string{"s1"}
	c.MinBackoff = 20 * time.Millisecond
	defer c.Close()
	c.Apply(&agentapi.DesiredRelay{Endpoint: ln.Addr().String(), CertFingerprint: tunnelproto.Fingerprint(relayCert.Certificate[0])}, nil)
	require.Eventually(t, func() bool { return c.State().Err == tunnel.ErrRelayTooOld }, 5*time.Second, 10*time.Millisecond)
	assert.EqualError(t, c.State().Err, "relay too old for relay-client (tunnel v1)")
}
