// Package udp holds the relay's public game ports: one UDP listener per
// relayed server and one session per player address, forwarded through the
// node's tunnel.
package udp

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/sirupsen/logrus"
)

// SessionTTL is how long a player session lives without traffic.
const SessionTTL = 120 * time.Second

const maxPacket = 64 * 1024

// Sender passes a player's packet to the agent of a node.
type Sender interface {
	SendDatagram(nodeID, serverID string, session uint32, payload []byte) error
}

type Forwarder struct {
	send Sender
	ttl  time.Duration
	log  *logrus.Entry

	mu        sync.Mutex
	listeners map[int]*listener // by public port
	published map[int]bool      // nil: every port is reachable
	sessions  map[uint32]*session
	nextID    uint32
	closed    bool

	stop chan struct{}
	wg   sync.WaitGroup
}

type listener struct {
	port  int
	route atomic.Pointer[agentapi.UDPRoute]
	conn  *net.UDPConn // nil while the port cannot be bound
	err   error
	// owned by the forwarder's lock
	byAddr map[netip.AddrPort]*session
}

type session struct {
	id   uint32
	l    *listener
	addr netip.AddrPort
	last atomic.Int64 // unix nanos of the last packet in either direction
}

// New creates a forwarder. It expires idle sessions until Close.
func New(send Sender) *Forwarder {
	f := &Forwarder{
		send:      send,
		ttl:       SessionTTL,
		log:       logrus.WithField("component", "udp"),
		listeners: map[int]*listener{},
		sessions:  map[uint32]*session{},
		stop:      make(chan struct{}),
	}
	f.wg.Go(f.expireLoop)
	return f
}

// SetSessionTTL changes the session lifetime; for tests.
func (f *Forwarder) SetSessionTTL(d time.Duration) {
	f.mu.Lock()
	f.ttl = d
	f.mu.Unlock()
}

// SetPublished limits the ports that are reachable from outside, for a relay
// whose container publishes only these: a route on another port is an error
// and gets no listener. nil lifts the limit.
func (f *Forwarder) SetPublished(ports []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ports == nil {
		f.published = nil
		return
	}
	f.published = make(map[int]bool, len(ports))
	for _, p := range ports {
		f.published[p] = true
	}
}

// Apply opens a listener for every route and closes those of routes that are
// gone. A port that could not be bound is tried again on the next Apply.
// It returns the state of every route.
func (f *Forwarder) Apply(routes []agentapi.UDPRoute) []agentapi.RouteStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}

	want := map[int]agentapi.UDPRoute{}
	for _, r := range routes {
		want[r.PublicPort] = r
	}
	for port, l := range f.listeners {
		r, ok := want[port]
		if ok && l.route.Load().ServerID == r.ServerID && f.isPublished(port) {
			continue
		}
		// gone, or the port now belongs to another server
		f.closeListenerLocked(l)
		delete(f.listeners, port)
	}

	status := make([]agentapi.RouteStatus, 0, len(routes))
	for _, r := range routes {
		if !f.isPublished(r.PublicPort) {
			status = append(status, agentapi.RouteStatus{ServerID: r.ServerID, State: "ERROR",
				Message: "udp port " + strconv.Itoa(r.PublicPort) + " is not published by the relay's compose file"})
			continue
		}
		l := f.listeners[r.PublicPort]
		if l == nil {
			l = &listener{port: r.PublicPort, byAddr: map[netip.AddrPort]*session{}}
			f.listeners[r.PublicPort] = l
		}
		rc := r
		l.route.Store(&rc) // node or target port may have changed
		if l.conn == nil {
			conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: r.PublicPort})
			l.err = err
			if err == nil {
				l.conn = conn
				f.wg.Go(func() { f.readLoop(l, conn) })
				f.log.WithFields(logrus.Fields{"port": r.PublicPort, "server": r.ServerID}).Info("udp listener opened")
			} else {
				f.log.WithError(err).WithField("port", r.PublicPort).Warn("opening udp listener failed")
			}
		}
		st := agentapi.RouteStatus{ServerID: r.ServerID, State: "OK"}
		if l.err != nil {
			st.State = "ERROR"
			st.Message = "udp port " + strconv.Itoa(r.PublicPort) + ": " + l.err.Error()
		}
		status = append(status, st)
	}
	slices.SortFunc(status, func(a, b agentapi.RouteStatus) int { return strings.Compare(a.ServerID, b.ServerID) })
	return status
}

func (f *Forwarder) isPublished(port int) bool {
	return f.published == nil || f.published[port]
}

func (f *Forwarder) closeListenerLocked(l *listener) {
	if l.conn != nil {
		l.conn.Close()
		f.log.WithField("port", l.port).Info("udp listener closed")
	}
	for _, s := range l.byAddr {
		delete(f.sessions, s.id)
	}
	l.byAddr = map[netip.AddrPort]*session{}
}

// Port returns the local port of a route's listener, or 0; for tests that
// bind port 0.
func (f *Forwarder) Port(publicPort int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.listeners[publicPort]; l != nil && l.conn != nil {
		return l.conn.LocalAddr().(*net.UDPAddr).Port
	}
	return 0
}

func (f *Forwarder) readLoop(l *listener, conn *net.UDPConn) {
	buf := make([]byte, maxPacket)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		s := f.session(l, from)
		if s == nil {
			return // listener closed
		}
		r := l.route.Load()
		if err = f.send.SendDatagram(r.NodeID, r.ServerID, s.id, buf[:n]); err != nil {
			f.log.WithError(err).WithFields(logrus.Fields{"node": r.NodeID, "port": l.port}).Trace("dropping player packet")
		}
	}
}

// session returns the player's session on l, creating it if needed.
func (f *Forwarder) session(l *listener, addr netip.AddrPort) *session {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listeners[l.port] != l {
		return nil
	}
	s := l.byAddr[addr]
	if s == nil {
		s = &session{id: f.newIDLocked(), l: l, addr: addr}
		l.byAddr[addr] = s
		f.sessions[s.id] = s
	}
	s.last.Store(time.Now().UnixNano())
	return s
}

func (f *Forwarder) newIDLocked() uint32 {
	for {
		f.nextID++
		if f.nextID != 0 && f.sessions[f.nextID] == nil {
			return f.nextID
		}
	}
}

// FromAgent sends a server's packet back to the player of the session, from
// the server's public port. Packets for unknown sessions, or for a session
// of another server, are dropped.
func (f *Forwarder) FromAgent(nodeID, serverID string, sessionID uint32, payload []byte) {
	f.mu.Lock()
	s := f.sessions[sessionID]
	f.mu.Unlock()
	if s == nil {
		return
	}
	r := s.l.route.Load()
	if r.ServerID != serverID || r.NodeID != nodeID || s.l.conn == nil {
		return
	}
	s.last.Store(time.Now().UnixNano())
	_, _ = s.l.conn.WriteToUDPAddrPort(payload, s.addr)
}

// Sessions is the number of live player sessions.
func (f *Forwarder) Sessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

func (f *Forwarder) expireLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-f.stop:
			return
		case now := <-t.C:
			f.expire(now)
		}
	}
}

func (f *Forwarder) expire(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := now.Add(-f.ttl).UnixNano()
	for id, s := range f.sessions {
		if s.last.Load() < cutoff {
			delete(f.sessions, id)
			delete(s.l.byAddr, s.addr)
		}
	}
}

// Close closes every listener.
func (f *Forwarder) Close() {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		for port, l := range f.listeners {
			f.closeListenerLocked(l)
			delete(f.listeners, port)
		}
		close(f.stop)
	}
	f.mu.Unlock()
	f.wg.Wait()
}
