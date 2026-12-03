// Package tunnel is the relay's end of the agent tunnels: a TLS listener that
// accepts the agents of the nodes assigned to this relay (mutual TLS, pinned
// by fingerprint), one yamux session per agent for HTTP streams, and the UDP
// channel on the same port for game datagrams.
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
	ErrNoUDPAddress = errors.New("the node's agent has not registered its UDP address yet")
)

// DatagramHandler receives game traffic an agent sends back to a player.
// The payload is only valid during the call.
type DatagramHandler func(nodeID, serverID string, session uint32, payload []byte)

type Server struct {
	cert       *tls.Certificate
	onDatagram DatagramHandler
	log        *logrus.Entry

	mu       sync.Mutex
	nodes    map[string]string // node id -> pinned fingerprint
	byFP     map[string]string // fingerprint -> node id
	conns    map[string]*conn  // node id -> active connection
	byConnID map[[tunnelproto.ConnIDSize]byte]*conn
	port     int
	tcp      net.Listener
	udp      *net.UDPConn
	closed   bool
	wg       sync.WaitGroup
}

// conn is one agent's tunnel.
type conn struct {
	nodeID string
	raw    net.Conn
	sess   *yamux.Session
	hello  *tunnelproto.Hello
	since  time.Time
	rx, tx *atomic.Int64 // bytes from and to the agent, TCP and UDP; shared per node

	udpMu   sync.Mutex
	udpAddr netip.AddrPort
	maxSeq  uint64 // highest sequence number seen from the agent
	seqOut  atomic.Uint64
}

// New creates a server presenting cert. Call Listen to accept agents.
func New(cert *tls.Certificate, onDatagram DatagramHandler) *Server {
	return &Server{
		cert:       cert,
		onDatagram: onDatagram,
		log:        logrus.WithField("component", "tunnel"),
		nodes:      map[string]string{},
		byFP:       map[string]string{},
		conns:      map[string]*conn{},
		byConnID:   map[[tunnelproto.ConnIDSize]byte]*conn{},
	}
}

// Listen opens the tunnel endpoint on TCP and UDP port, on all addresses. If
// the server already listens on another port, it closes that one and every
// tunnel; the agents redial the new endpoint once they get it.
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
	for _, c := range s.conns {
		c.close()
	}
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

// SetNodes replaces the agents that may connect. Tunnels of nodes that are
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
	for id, c := range s.conns {
		if fp, ok := s.nodes[id]; !ok || fp == "" || tunnelproto.Fingerprint(c.peerCert()) != fp {
			s.log.WithField("node", id).Info("closing the tunnel of a node that is no longer accepted")
			c.close()
		}
	}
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
			return fmt.Errorf("unknown agent certificate %s", fp)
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

// serve authenticates one agent connection and keeps it until it ends.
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
	hello, err := tunnelproto.NewHello()
	if err == nil {
		err = tunnelproto.WriteHello(tc, hello)
	}
	if err != nil {
		log.WithError(err).Warn("sending the tunnel hello failed")
		tc.Close()
		return
	}
	_ = tc.SetDeadline(time.Time{})

	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.KeepAliveInterval = 15 * time.Second
	sess, err := yamux.Client(tc, ycfg)
	if err != nil {
		tc.Close()
		return
	}
	c := &conn{nodeID: nodeID, raw: tc, sess: sess, hello: hello, since: time.Now(), rx: stats.rx, tx: stats.tx}

	s.mu.Lock()
	if s.closed || s.byFP[fp] != nodeID {
		s.mu.Unlock()
		c.close()
		return
	}
	if old := s.conns[nodeID]; old != nil {
		// the agent reconnected before the old connection timed out; carry the counters over
		old.close()
		delete(s.byConnID, old.hello.ConnID)
		c.rx.Add(old.rx.Load())
		c.tx.Add(old.tx.Load())
	}
	s.conns[nodeID] = c
	s.byConnID[hello.ConnID] = c
	s.mu.Unlock()
	log.WithField("node", nodeID).Info("tunnel connected")

	<-sess.CloseChan()

	s.mu.Lock()
	if s.conns[nodeID] == c {
		delete(s.conns, nodeID)
	}
	if s.byConnID[hello.ConnID] == c {
		delete(s.byConnID, hello.ConnID)
	}
	s.mu.Unlock()
	c.close()
	log.WithField("node", nodeID).Info("tunnel disconnected")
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

func (s *Server) conn(nodeID string) *conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[nodeID]
}

// OpenStream opens a TCP connection to a server's mtui port through the
// node's tunnel. It fails if the tunnel is down or the agent refuses.
func (s *Server) OpenStream(ctx context.Context, nodeID, serverID string) (net.Conn, error) {
	c := s.conn(nodeID)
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

// SendDatagram sends a player's packet to the node's agent over the UDP channel.
func (s *Server) SendDatagram(nodeID, serverID string, session uint32, payload []byte) error {
	s.mu.Lock()
	c, udp := s.conns[nodeID], s.udp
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

// handleDatagram verifies a datagram from an agent and dispatches it. Every
// datagram with a bad MAC is dropped. A valid one from a new address moves the
// agent's registered address only if its sequence number is new, so a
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
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())

	c.udpMu.Lock()
	switch {
	case from == c.udpAddr:
	case d.Seq > c.maxSeq:
		if c.udpAddr.IsValid() {
			s.log.WithFields(logrus.Fields{"node": c.nodeID, "from": c.udpAddr, "to": from}).Info("agent's udp address changed")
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

// Status reports every accepted node, connected or not.
func (s *Server) Status() []agentapi.TunnelState {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]agentapi.TunnelState, 0, len(s.nodes))
	for id := range s.nodes {
		st := agentapi.TunnelState{NodeID: id}
		if c := s.conns[id]; c != nil {
			st.Connected = true
			st.Since = c.since.Unix()
			st.RxBytes = c.rx.Load()
			st.TxBytes = c.tx.Load()
		}
		list = append(list, st)
	}
	slices.SortFunc(list, func(a, b agentapi.TunnelState) int { return strings.Compare(a.NodeID, b.NodeID) })
	return list
}

// countingConn counts the bytes read from and written to the agent.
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
