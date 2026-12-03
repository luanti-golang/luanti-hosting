// Package tunnel is the agent's end of the relay tunnel, used only on nodes
// behind a relay. It dials the relay over mutual TLS (pinning the relay's
// certificate), serves the HTTP streams the relay opens by piping them to the
// servers' mtui ports, and carries game traffic over the UDP channel: one
// local UDP socket per player session, talking to the server's engine port.
// Everything is outbound, so it works behind NAT.
package tunnel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/sirupsen/logrus"
)

const (
	DefaultKeepalive  = 15 * time.Second
	DefaultSessionTTL = 120 * time.Second
	dialTimeout       = 10 * time.Second
	maxDatagram       = 64 * 1024
	// a connection that lasted this long resets the reconnect backoff
	stableAfter = 30 * time.Second
)

type Client struct {
	cert       *tls.Certificate
	targetHost string
	log        *logrus.Entry

	// Timings; tests shorten them. Set before the first Apply.
	Keepalive  time.Duration
	SessionTTL time.Duration
	MinBackoff time.Duration
	MaxBackoff time.Duration

	mu       sync.Mutex
	ports    map[string]int // server id -> port of the engine (UDP) and mtui (TCP)
	endpoint string
	relayFP  string
	cancel   context.CancelFunc
	done     chan struct{}
	since    time.Time // zero while disconnected
}

// New creates a client that presents cert and reaches the servers' ports on
// targetHost (host.docker.internal: the ports engine and mtui publish).
func New(cert *tls.Certificate, targetHost string) *Client {
	return &Client{
		cert:       cert,
		targetHost: targetHost,
		log:        logrus.WithField("component", "tunnel"),
		Keepalive:  DefaultKeepalive,
		SessionTTL: DefaultSessionTTL,
		MinBackoff: time.Second,
		MaxBackoff: time.Minute,
		ports:      map[string]int{},
	}
}

// Apply sets the relay to keep a tunnel to and the servers it may reach.
// A nil relay (the node is direct again) closes the tunnel; a new endpoint or
// relay certificate reconnects.
func (c *Client) Apply(relay *agentapi.DesiredRelay, ports map[string]int) {
	c.mu.Lock()
	c.ports = ports
	endpoint, fp := "", ""
	if relay != nil {
		endpoint, fp = relay.Endpoint, tunnelproto.NormalizeFingerprint(relay.CertFingerprint)
	}
	if c.cancel != nil && endpoint == c.endpoint && fp == c.relayFP {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	c.stop()
	if endpoint == "" || fp == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.mu.Lock()
	c.endpoint, c.relayFP, c.cancel, c.done = endpoint, fp, cancel, done
	c.mu.Unlock()
	c.log.WithField("relay", endpoint).Info("starting the relay tunnel")
	go func() {
		defer close(done)
		c.run(ctx, endpoint, fp)
	}()
}

func (c *Client) stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done, c.endpoint, c.relayFP = nil, nil, "", ""
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
		c.log.Info("relay tunnel closed")
	}
}

// Close closes the tunnel.
func (c *Client) Close() { c.stop() }

// Info is the agent's view of the tunnel for the heartbeat.
func (c *Client) Info() *agentapi.TunnelInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.since.IsZero() {
		return &agentapi.TunnelInfo{}
	}
	return &agentapi.TunnelInfo{Connected: true, Since: c.since.Unix()}
}

func (c *Client) port(serverID string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.ports[serverID]
	return p, ok
}

func (c *Client) target(port int) string {
	return net.JoinHostPort(c.targetHost, strconv.Itoa(port))
}

// run keeps the tunnel up, reconnecting with backoff, until ctx ends.
func (c *Client) run(ctx context.Context, endpoint, fp string) {
	var backoff time.Duration
	for {
		start := time.Now()
		err := c.connect(ctx, endpoint, fp)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > stableAfter {
			backoff = 0
		}
		if backoff == 0 {
			backoff = c.MinBackoff
		} else {
			backoff = min(2*backoff, c.MaxBackoff)
		}
		c.log.WithError(err).WithFields(logrus.Fields{"relay": endpoint, "retry_in": backoff}).Warn("relay tunnel down")
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// connect runs one tunnel connection until it breaks or ctx ends.
func (c *Client) connect(ctx context.Context, endpoint, fp string) error {
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second},
		Config:    tunnelproto.ClientTLSConfig(c.cert, fp),
	}
	raw, err := d.DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return err
	}
	conn := raw.(*tls.Conn)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	hello, err := tunnelproto.ReadHello(conn)
	if err != nil {
		// a relay that does not know our certificate yet closes here
		return fmt.Errorf("%w (the relay may not know this node's certificate yet)", err)
	}
	_ = conn.SetDeadline(time.Time{})

	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.KeepAliveInterval = 15 * time.Second
	sess, err := yamux.Server(conn, ycfg)
	if err != nil {
		return err
	}
	defer sess.Close()

	// the UDP channel goes to the address the TCP connection reached
	tcpAddr := conn.RemoteAddr().(*net.TCPAddr)
	udp, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: tcpAddr.IP, Port: tcpAddr.Port, Zone: tcpAddr.Zone})
	if err != nil {
		return err
	}
	l := &link{c: c, hello: hello, udp: udp, sessions: map[sessionKey]*udpSession{}}

	c.mu.Lock()
	c.since = time.Now()
	c.mu.Unlock()
	c.log.WithField("relay", endpoint).Info("relay tunnel connected")

	var wg sync.WaitGroup
	lctx, cancel := context.WithCancel(ctx)
	wg.Go(func() { c.acceptStreams(sess) })
	wg.Go(func() { l.readLoop() })
	wg.Go(func() { l.keepaliveLoop(lctx) })
	defer func() {
		// stop everything the loops block on, then wait for them
		cancel()
		sess.Close()
		l.close()
		wg.Wait()
		c.mu.Lock()
		c.since = time.Time{}
		c.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-sess.CloseChan():
		return errors.New("tunnel connection closed")
	}
}

func (c *Client) acceptStreams(sess *yamux.Session) {
	for {
		st, err := sess.Accept()
		if err != nil {
			return
		}
		go c.serveStream(st)
	}
}

// serveStream connects one relay stream to a server's mtui port.
func (c *Client) serveStream(st net.Conn) {
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(dialTimeout))
	kind, serverID, err := tunnelproto.ReadStreamHeader(st)
	if err != nil {
		return
	}
	if kind != tunnelproto.StreamHTTP {
		_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamBadRequest)
		return
	}
	port, ok := c.port(serverID)
	if !ok {
		_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamUnknownServer)
		return
	}
	up, err := net.DialTimeout("tcp", c.target(port), dialTimeout)
	if err != nil {
		c.log.WithError(err).WithField("server", serverID).Debug("mtui unreachable")
		_ = tunnelproto.WriteStreamResult(st, tunnelproto.StreamDialFailed)
		return
	}
	defer up.Close()
	if tunnelproto.WriteStreamResult(st, tunnelproto.StreamOK) != nil {
		return
	}
	_ = st.SetDeadline(time.Time{})

	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(up, st)
		if tc, ok := up.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		close(done)
	}()
	_, _ = io.Copy(st, up)
	st.Close() // ends the other copy if the relay side is still open
	<-done
}

type sessionKey struct {
	server string
	id     uint32
}

// link is the UDP side of one tunnel connection.
type link struct {
	c     *Client
	hello *tunnelproto.Hello
	udp   *net.UDPConn
	seq   atomic.Uint64

	mu       sync.Mutex
	sessions map[sessionKey]*udpSession
	closed   bool
}

// udpSession is one player's traffic to one server's engine.
type udpSession struct {
	key  sessionKey
	conn *net.UDPConn
	last atomic.Int64
}

func (l *link) send(d *tunnelproto.Datagram) {
	d.ConnID = l.hello.ConnID
	d.Seq = l.seq.Add(1)
	b, err := d.Marshal(make([]byte, 0, len(d.Payload)+tunnelproto.MaxOverhead), &l.hello.Key)
	if err == nil {
		_, _ = l.udp.Write(b)
	}
}

func (l *link) keepaliveLoop(ctx context.Context) {
	tick := time.NewTicker(l.c.Keepalive)
	defer tick.Stop()
	// expire sessions at a fraction of their lifetime
	expire := time.NewTicker(max(l.c.SessionTTL/4, 10*time.Millisecond))
	defer expire.Stop()
	l.send(&tunnelproto.Datagram{Type: tunnelproto.AgentKeepalive})
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			l.send(&tunnelproto.Datagram{Type: tunnelproto.AgentKeepalive})
		case now := <-expire.C:
			l.expire(now)
		}
	}
}

func (l *link) readLoop() {
	buf := make([]byte, maxDatagram)
	for {
		n, err := l.udp.Read(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // e.g. ICMP port unreachable while the relay restarts
		}
		d, err := tunnelproto.ParseDatagram(buf[:n], &l.hello.Key)
		if err != nil || d.ConnID != l.hello.ConnID || d.Type != tunnelproto.RelayData {
			continue // keepalive acks need no handling
		}
		s := l.session(sessionKey{d.ServerID, d.Session})
		if s != nil {
			s.last.Store(time.Now().UnixNano())
			_, _ = s.conn.Write(d.Payload)
		}
	}
}

// session returns the player's session, opening a socket to the server's
// engine for a new one. Nil for a server the agent does not run.
func (l *link) session(key sessionKey) *udpSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	if s := l.sessions[key]; s != nil {
		return s
	}
	port, ok := l.c.port(key.server)
	if !ok {
		return nil
	}
	addr, err := net.ResolveUDPAddr("udp", l.c.target(port))
	if err != nil {
		l.c.log.WithError(err).Warn("resolving the engine address failed")
		return nil
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		l.c.log.WithError(err).Warn("opening a udp session failed")
		return nil
	}
	s := &udpSession{key: key, conn: conn}
	s.last.Store(time.Now().UnixNano())
	l.sessions[key] = s
	go l.replies(s)
	return s
}

// replies sends what the engine answers back to the player's session.
func (l *link) replies(s *udpSession) {
	buf := make([]byte, maxDatagram)
	for {
		n, err := s.conn.Read(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // the engine is not listening (yet)
		}
		s.last.Store(time.Now().UnixNano())
		l.send(&tunnelproto.Datagram{
			Type: tunnelproto.AgentData, Session: s.key.id, ServerID: s.key.server, Payload: buf[:n],
		})
	}
}

func (l *link) expire(now time.Time) {
	cutoff := now.Add(-l.c.SessionTTL).UnixNano()
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, s := range l.sessions {
		if s.last.Load() < cutoff {
			s.conn.Close()
			delete(l.sessions, k)
		}
	}
}

func (l *link) close() {
	l.mu.Lock()
	l.closed = true
	for k, s := range l.sessions {
		s.conn.Close()
		delete(l.sessions, k)
	}
	l.mu.Unlock()
	l.udp.Close()
}
