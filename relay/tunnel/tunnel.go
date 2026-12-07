// Package tunnel is the relay's end of the node tunnels: a TLS listener that
// accepts the nodes assigned to this relay (mutual TLS, pinned by
// fingerprint), one yamux session per tunnel for HTTP streams, and the UDP
// channel on the same port for game datagrams.
//
// A node connects in one of two ways, told apart by ALPN. A v1 tunnel (an old
// agent, no ALPN) serves the whole node. A v2 tunnel (a relay-client, lht/2)
// claims servers after the hello and serves only those, so a node holds one
// tunnel per server. Traffic for a server goes to its own v2 tunnel if there
// is one, else to the node's v1 tunnel.
package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/sirupsen/logrus"
)

const (
	handshakeTimeout = 10 * time.Second
	streamTimeout    = 10 * time.Second
	maxDatagram      = 64 * 1024
)

var (
	ErrNotConnected = errors.New("the node's tunnel is not connected")
	ErrNoUDPAddress = errors.New("the node has not registered the tunnel's UDP address yet")
)

// DatagramHandler receives game traffic a node sends back to a player.
// The payload is only valid during the call.
type DatagramHandler func(nodeID, serverID string, session uint32, payload []byte)

type Server struct {
	cert       *tls.Certificate
	onDatagram DatagramHandler
	log        *logrus.Entry

	mu        sync.Mutex
	nodes     map[string]string    // node id -> pinned fingerprint
	byFP      map[string]string    // fingerprint -> node id
	servers   map[string]string    // server id -> node id, from the routes
	nodeConns map[string]*conn     // node id -> v1 connection, serving the whole node
	claims    map[string]*conn     // server id -> v2 connection that claimed it
	counters  map[string]*counters // node id -> traffic of all its connections
	byConnID  map[[tunnelproto.ConnIDSize]byte]*conn
	port      int
	tcp       net.Listener
	udp       *net.UDPConn
	closed    bool
	wg        sync.WaitGroup
}

// counters are the bytes from and to a node, TCP and UDP.
type counters struct {
	rx, tx *atomic.Int64
}

// conn is one tunnel connection of a node.
type conn struct {
	nodeID string
	claims []string // the servers a v2 connection serves; nil: v1, the whole node
	raw    net.Conn
	sess   *yamux.Session
	hello  *tunnelproto.Hello
	since  time.Time
	rx, tx *atomic.Int64 // shared per node

	udpMu   sync.Mutex
	udpAddr netip.AddrPort
	maxSeq  uint64 // highest sequence number seen from the node
	seqOut  atomic.Uint64
}

// New creates a server presenting cert. Call Listen to accept tunnels.
func New(cert *tls.Certificate, onDatagram DatagramHandler) *Server {
	return &Server{
		cert:       cert,
		onDatagram: onDatagram,
		log:        logrus.WithField("component", "tunnel"),
		nodes:      map[string]string{},
		byFP:       map[string]string{},
		servers:    map[string]string{},
		nodeConns:  map[string]*conn{},
		claims:     map[string]*conn{},
		counters:   map[string]*counters{},
		byConnID:   map[[tunnelproto.ConnIDSize]byte]*conn{},
	}
}

// Listen opens the tunnel endpoint on TCP and UDP port, on all addresses. If
// the server already listens on another port, it closes that one and every
// tunnel; the nodes redial the new endpoint once they get it.
func (s *Server) Listen(port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	if s.tcp != nil && s.port == port {
		return nil
	}
	addr := net.JoinHostPort("", strconv.Itoa(port))
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("tunnel tcp listener: %w", err)
	}
	// the UDP channel uses the same port number as the TCP listener got
	port = tcp.Addr().(*net.TCPAddr).Port
	udp, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		tcp.Close()
		return fmt.Errorf("tunnel udp listener: %w", err)
	}
	s.closeListenersLocked()
	s.tcp, s.udp, s.port = tcp, udp, port
	s.wg.Go(func() { s.acceptLoop(tcp) })
	s.wg.Go(func() { s.udpLoop(udp) })
	s.log.WithField("port", port).Info("tunnel endpoint listening")
	return nil
}

// Port is the port the server listens on, or 0.
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tcp == nil {
		return 0
	}
	return s.port
}

func (s *Server) closeListenersLocked() {
	if s.tcp != nil {
		s.tcp.Close()
		s.udp.Close()
		s.tcp, s.udp, s.port = nil, nil, 0
	}
	for _, c := range s.connsLocked() {
		s.dropLocked(c)
		c.close()
	}
}

// connsLocked returns every connection, v1 and v2, once each.
func (s *Server) connsLocked() []*conn {
	seen := map[*conn]bool{}
	var list []*conn
	for _, c := range s.nodeConns {
		if !seen[c] {
			seen[c] = true
			list = append(list, c)
		}
	}
	for _, c := range s.claims {
		if !seen[c] {
			seen[c] = true
			list = append(list, c)
		}
	}
	return list
}

// dropLocked forgets a connection wherever it is registered.
func (s *Server) dropLocked(c *conn) {
	if s.nodeConns[c.nodeID] == c {
		delete(s.nodeConns, c.nodeID)
	}
	for _, id := range c.claims {
		if s.claims[id] == c {
			delete(s.claims, id)
		}
	}
	if s.byConnID[c.hello.ConnID] == c {
		delete(s.byConnID, c.hello.ConnID)
	}
}

func (s *Server) countersLocked(nodeID string) *counters {
	ctr := s.counters[nodeID]
	if ctr == nil {
		ctr = &counters{rx: &atomic.Int64{}, tx: &atomic.Int64{}}
		s.counters[nodeID] = ctr
	}
	return ctr
}

// Close stops listening and closes every tunnel.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	s.closeListenersLocked()
	s.mu.Unlock()
	s.wg.Wait()
	return nil
}

// SetNodes replaces the nodes that may connect. Tunnels of nodes that are
// gone, or whose pinned certificate changed, are closed. A node without a
// fingerprint is known but cannot connect yet.
func (s *Server) SetNodes(nodes []agentapi.RelayNode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = map[string]string{}
	s.byFP = map[string]string{}
	for _, n := range nodes {
		fp := tunnelproto.NormalizeFingerprint(n.CertFingerprint)
		s.nodes[n.NodeID] = fp
		if fp != "" {
			s.byFP[fp] = n.NodeID
		}
	}
	for _, c := range s.connsLocked() {
		if fp, ok := s.nodes[c.nodeID]; !ok || fp == "" || tunnelproto.Fingerprint(c.peerCert()) != fp {
			s.log.WithField("node", c.nodeID).Info("closing the tunnel of a node that is no longer accepted")
			s.dropLocked(c)
			c.close()
		}
	}
	for id := range s.counters {
		if _, ok := s.nodes[id]; !ok {
			delete(s.counters, id)
		}
	}
}

// SetServers replaces the servers v2 tunnels may claim, by server id the node
// it is routed to. A claim for a server that left its node is closed.
func (s *Server) SetServers(servers map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers = servers
	for id, c := range s.claims {
		if servers[id] != c.nodeID {
			s.log.WithFields(logrus.Fields{"node": c.nodeID, "server": id}).Info("closing the tunnel of a server that left the node")
			s.dropLocked(c)
			c.close()
		}
	}
}

// claimableLocked reports whether every claimed server is routed to the node.
func (s *Server) claimableLocked(nodeID string, claims []string) bool {
	for _, id := range claims {
		if s.servers[id] != nodeID {
			return false
		}
	}
	return true
}

func (s *Server) nodeForFingerprint(fp string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byFP[fp]
	return id, ok
}

func (s *Server) acceptLoop(ln net.Listener) {
	cfg := tunnelproto.ServerTLSConfig(s.cert, func(fp string) error {
		if _, ok := s.nodeForFingerprint(fp); !ok {
			return fmt.Errorf("unknown node certificate %s", fp)
		}
		return nil
	})
	for {
		raw, err := ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				s.log.WithError(err).Error("accepting tunnel connections failed")
			}
			return
		}
		s.wg.Go(func() { s.serve(raw, cfg) })
	}
}

// serve authenticates one tunnel connection and keeps it until it ends.
func (s *Server) serve(raw net.Conn, cfg *tls.Config) {
	log := s.log.WithField("remote", raw.RemoteAddr().String())
	stats := &countingConn{Conn: raw, rx: &atomic.Int64{}, tx: &atomic.Int64{}}
	tc := tls.Server(stats, cfg)
	_ = tc.SetDeadline(time.Now().Add(handshakeTimeout))
	if err := tc.Handshake(); err != nil {
		log.WithError(err).Debug("tunnel handshake failed")
		tc.Close()
		return
	}
	fp := tunnelproto.PeerFingerprint(tc.ConnectionState())
	nodeID, ok := s.nodeForFingerprint(fp)
	if !ok { // removed during the handshake
		tc.Close()
		return
	}
	log = log.WithField("node", nodeID)
	v2 := tc.ConnectionState().NegotiatedProtocol == tunnelproto.ALPNv2
	hello, err := tunnelproto.NewHello()
	if err == nil {
		err = tunnelproto.WriteHello(tc, hello)
	}
	if err != nil {
		log.WithError(err).Warn("sending the tunnel hello failed")
		tc.Close()
		return
	}
	var claims []string
	if v2 {
		if claims, err = tunnelproto.ReadClaim(tc); err != nil {
			log.WithError(err).Debug("reading the tunnel claim failed")
			tc.Close()
			return
		}
		s.mu.Lock()
		ok := s.claimableLocked(nodeID, claims)
		s.mu.Unlock()
		res := tunnelproto.ClaimOK
		if !ok {
			res = tunnelproto.ClaimRejected
		}
		err = tunnelproto.WriteClaimResult(tc, res)
		if !ok {
			log.WithField("servers", claims).Info("rejected a tunnel claim for servers not routed to the node")
		}
		if err != nil || !ok {
			tc.Close()
			return
		}
		log = log.WithField("servers", claims)
	}
	_ = tc.SetDeadline(time.Time{})

	// from here on the node's shared counters count; nothing else reads or
	// writes the connection before the multiplexer starts
	s.mu.Lock()
	ctr := s.countersLocked(nodeID)
	s.mu.Unlock()
	ctr.rx.Add(stats.rx.Load())
	ctr.tx.Add(stats.tx.Load())
	stats.rx, stats.tx = ctr.rx, ctr.tx

	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.KeepAliveInterval = 15 * time.Second
	sess, err := yamux.Client(tc, ycfg)
	if err != nil {
		tc.Close()
		return
	}
	c := &conn{nodeID: nodeID, claims: claims, raw: tc, sess: sess, hello: hello, since: time.Now(), rx: ctr.rx, tx: ctr.tx}

	s.mu.Lock()
	if s.closed || s.byFP[fp] != nodeID || !s.claimableLocked(nodeID, claims) {
		s.mu.Unlock()
		c.close()
		return
	}
	// a reconnect replaces the old connection before it timed out
	var old []*conn
	if v2 {
		for _, id := range claims {
			if o := s.claims[id]; o != nil {
				old = append(old, o)
			}
		}
	} else if o := s.nodeConns[nodeID]; o != nil {
		old = append(old, o)
	}
	for _, o := range old {
		s.dropLocked(o)
		o.close()
	}
	if v2 {
		for _, id := range claims {
			s.claims[id] = c
		}
	} else {
		s.nodeConns[nodeID] = c
	}
	s.byConnID[hello.ConnID] = c
	s.mu.Unlock()
	log.Info("tunnel connected")

	<-sess.CloseChan()

	s.mu.Lock()
	s.dropLocked(c)
	s.mu.Unlock()
	c.close()
	log.Info("tunnel disconnected")
}

func (c *conn) close() {
	c.sess.Close()
	c.raw.Close()
}

func (c *conn) peerCert() []byte {
	if tc, ok := c.raw.(*tls.Conn); ok {
		if certs := tc.ConnectionState().PeerCertificates; len(certs) > 0 {
			return certs[0].Raw
		}
	}
	return nil
}

// connLocked returns the tunnel that serves a server: its own v2 connection,
// else the node's v1 connection.
func (s *Server) connLocked(nodeID, serverID string) *conn {
	if c := s.claims[serverID]; c != nil && c.nodeID == nodeID {
		return c
	}
	return s.nodeConns[nodeID]
}

func (s *Server) conn(nodeID, serverID string) *conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connLocked(nodeID, serverID)
}

// OpenStream opens a TCP connection to a server's mtui port through the
// tunnel that serves it. It fails if the tunnel is down or the node refuses.
func (s *Server) OpenStream(ctx context.Context, nodeID, serverID string) (net.Conn, error) {
	c := s.conn(nodeID, serverID)
	if c == nil {
		return nil, ErrNotConnected
	}
	st, err := c.sess.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("opening a tunnel stream: %w", err)
	}
	deadline := time.Now().Add(streamTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = st.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { st.Close() })
	defer stop()
	if err = tunnelproto.WriteStreamHeader(st, tunnelproto.StreamHTTP, serverID); err == nil {
		err = tunnelproto.ReadStreamResult(st)
	}
	if err != nil {
		st.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	_ = st.SetDeadline(time.Time{})
	return st, nil
}

// SendDatagram sends a player's packet over the UDP channel of the tunnel
// that serves the server.
func (s *Server) SendDatagram(nodeID, serverID string, session uint32, payload []byte) error {
	s.mu.Lock()
	c, udp := s.connLocked(nodeID, serverID), s.udp
	s.mu.Unlock()
	if c == nil || udp == nil {
		return ErrNotConnected
	}
	c.udpMu.Lock()
	addr := c.udpAddr
	c.udpMu.Unlock()
	if !addr.IsValid() {
		return ErrNoUDPAddress
	}
	d := &tunnelproto.Datagram{
		Type: tunnelproto.RelayData, ConnID: c.hello.ConnID, Seq: c.seqOut.Add(1),
		Session: session, ServerID: serverID, Payload: payload,
	}
	b, err := d.Marshal(make([]byte, 0, len(payload)+tunnelproto.MaxOverhead), &c.hello.Key)
	if err != nil {
		return err
	}
	n, err := udp.WriteToUDPAddrPort(b, addr)
	c.tx.Add(int64(n))
	return err
}

func (s *Server) udpLoop(udp *net.UDPConn) {
	buf := make([]byte, maxDatagram)
	for {
		n, from, err := udp.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.log.WithError(err).Warn("reading from the tunnel's udp channel failed")
			continue
		}
		s.handleDatagram(udp, buf[:n], from)
	}
}

// handleDatagram verifies a datagram from a node and dispatches it. Every
// datagram with a bad MAC is dropped, and so is game traffic a v2 tunnel
// sends for a server it did not claim. A valid one from a new address moves
// the tunnel's registered address only if its sequence number is new, so a
// recorded datagram replayed from elsewhere cannot redirect game traffic.
func (s *Server) handleDatagram(udp *net.UDPConn, b []byte, from netip.AddrPort) {
	connID, ok := tunnelproto.PeekConnID(b)
	if !ok {
		return
	}
	s.mu.Lock()
	c := s.byConnID[connID]
	s.mu.Unlock()
	if c == nil {
		return
	}
	d, err := tunnelproto.ParseDatagram(b, &c.hello.Key)
	if err != nil || (d.Type != tunnelproto.AgentData && d.Type != tunnelproto.AgentKeepalive) {
		return
	}
	if d.Type == tunnelproto.AgentData && c.claims != nil && !slices.Contains(c.claims, d.ServerID) {
		return
	}
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())

	c.udpMu.Lock()
	switch {
	case from == c.udpAddr:
	case d.Seq > c.maxSeq:
		if c.udpAddr.IsValid() {
			s.log.WithFields(logrus.Fields{"node": c.nodeID, "from": c.udpAddr, "to": from}).Info("tunnel's udp address changed")
		}
		c.udpAddr = from
	default:
		c.udpMu.Unlock()
		return
	}
	c.maxSeq = max(c.maxSeq, d.Seq)
	c.udpMu.Unlock()
	c.rx.Add(int64(len(b)))

	switch d.Type {
	case tunnelproto.AgentKeepalive:
		ack := &tunnelproto.Datagram{Type: tunnelproto.RelayKeepaliveAck, ConnID: c.hello.ConnID, Seq: c.seqOut.Add(1)}
		if out, err := ack.Marshal(nil, &c.hello.Key); err == nil {
			n, _ := udp.WriteToUDPAddrPort(out, from)
			c.tx.Add(int64(n))
		}
	case tunnelproto.AgentData:
		if s.onDatagram != nil {
			s.onDatagram(c.nodeID, d.ServerID, d.Session, d.Payload)
		}
	}
}

// Status reports every accepted node, connected or not. A node counts as
// connected while any of its tunnels is, since the oldest of them; the
// traffic is that of all its tunnels.
func (s *Server) Status() []agentapi.TunnelState {
	s.mu.Lock()
	defer s.mu.Unlock()
	since := map[string]time.Time{}
	for _, c := range s.connsLocked() {
		if t, ok := since[c.nodeID]; !ok || c.since.Before(t) {
			since[c.nodeID] = c.since
		}
	}
	list := make([]agentapi.TunnelState, 0, len(s.nodes))
	for id := range s.nodes {
		st := agentapi.TunnelState{NodeID: id}
		if t, ok := since[id]; ok {
			st.Connected = true
			st.Since = t.Unix()
			if ctr := s.counters[id]; ctr != nil {
				st.RxBytes = ctr.rx.Load()
				st.TxBytes = ctr.tx.Load()
			}
		}
		list = append(list, st)
	}
	slices.SortFunc(list, func(a, b agentapi.TunnelState) int { return strings.Compare(a.NodeID, b.NodeID) })
	return list
}

// countingConn counts the bytes read from and written to the node.
type countingConn struct {
	net.Conn
	rx, tx *atomic.Int64
}

func (c *countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.rx.Add(int64(n))
	return n, err
}

func (c *countingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.tx.Add(int64(n))
	return n, err
}
