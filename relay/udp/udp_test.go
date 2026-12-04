package udp_test

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/udp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type packet struct {
	node, server string
	session      uint32
	payload      string
}

type fakeSender struct {
	mu      sync.Mutex
	packets []packet
}

func (f *fakeSender) SendDatagram(node, server string, session uint32, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.packets = append(f.packets, packet{node, server, session, string(payload)})
	return nil
}

func (f *fakeSender) all() []packet {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]packet(nil), f.packets...)
}

// freePort returns a UDP port that was free a moment ago.
func freePort(t *testing.T) int {
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func player(t *testing.T, port int) *net.UDPConn {
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func read(t *testing.T, c *net.UDPConn) string {
	buf := make([]byte, 1500)
	require.NoError(t, c.SetReadDeadline(time.Now().Add(2*time.Second)))
	n, err := c.Read(buf)
	require.NoError(t, err)
	return string(buf[:n])
}

func TestForwarder(t *testing.T) {
	send := &fakeSender{}
	f := udp.New(send)
	defer f.Close()

	p1, p2 := freePort(t), freePort(t)
	routes := []agentapi.UDPRoute{
		{ServerID: "s1", PublicPort: p1, NodeID: "n1"},
		{ServerID: "s2", PublicPort: p2, NodeID: "n2"},
	}
	st := f.Apply(routes)
	assert.Equal(t, []agentapi.RouteStatus{{ServerID: "s1", State: "OK"}, {ServerID: "s2", State: "OK"}}, st)

	// two players on s1, one on s2: one session each
	a, b, c := player(t, p1), player(t, p1), player(t, p2)
	for _, x := range []struct {
		conn *net.UDPConn
		msg  string
	}{{a, "a1"}, {b, "b1"}, {a, "a2"}, {c, "c1"}} {
		_, err := x.conn.Write([]byte(x.msg))
		require.NoError(t, err)
		// keep the order deterministic
		require.Eventually(t, func() bool {
			all := send.all()
			return len(all) > 0 && all[len(all)-1].payload == x.msg
		}, 2*time.Second, 5*time.Millisecond)
	}
	got := send.all()
	require.Len(t, got, 4)
	assert.Equal(t, packet{"n1", "s1", got[0].session, "a1"}, got[0])
	assert.Equal(t, "s1", got[1].server)
	assert.NotEqual(t, got[0].session, got[1].session)
	assert.Equal(t, got[0].session, got[2].session)
	assert.Equal(t, packet{"n2", "s2", got[3].session, "c1"}, got[3])
	assert.Equal(t, 3, f.Sessions())

	// replies go to the right player, from the public port
	f.FromAgent("n1", "s1", got[1].session, []byte("to b"))
	assert.Equal(t, "to b", read(t, b))
	f.FromAgent("n1", "s1", got[0].session, []byte("to a"))
	assert.Equal(t, "to a", read(t, a))

	// a reply naming another server or node, or an unknown session, is dropped
	f.FromAgent("n2", "s2", got[0].session, []byte("wrong server"))
	f.FromAgent("n1", "s2", got[0].session, []byte("wrong server"))
	f.FromAgent("n2", "s1", got[0].session, []byte("wrong node"))
	f.FromAgent("n1", "s1", 99999, []byte("unknown"))
	f.FromAgent("n1", "s1", got[0].session, []byte("right"))
	assert.Equal(t, "right", read(t, a))

	// the node changes (the node was moved): same listener, same sessions
	routes[0].NodeID = "n3"
	f.Apply(routes)
	_, err := a.Write([]byte("a3"))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(send.all()) == 5 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, packet{"n3", "s1", got[0].session, "a3"}, send.all()[4])

	// removing s2 closes its port and drops its session
	f.Apply(routes[:1])
	assert.Equal(t, 2, f.Sessions())
	l, err := net.ListenUDP("udp", &net.UDPAddr{Port: p2})
	require.NoError(t, err, "the port is free again")
	l.Close()
}

func TestForwarderPortTaken(t *testing.T) {
	taken, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	require.NoError(t, err)
	port := taken.LocalAddr().(*net.UDPAddr).Port

	f := udp.New(&fakeSender{})
	defer f.Close()
	routes := []agentapi.UDPRoute{{ServerID: "s1", PublicPort: port, NodeID: "n1"}}
	st := f.Apply(routes)
	require.Len(t, st, 1)
	assert.Equal(t, "ERROR", st[0].State)
	assert.Contains(t, st[0].Message, "address already in use")

	// retried on the next apply
	taken.Close()
	st = f.Apply(routes)
	assert.Equal(t, "OK", st[0].State)
}

func TestForwarderPublished(t *testing.T) {
	c1, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	p1 := c1.LocalAddr().(*net.UDPAddr).Port
	c1.Close()

	f := udp.New(&fakeSender{})
	defer f.Close()
	f.SetPublished([]int{p1 + 1})
	routes := []agentapi.UDPRoute{{ServerID: "s1", PublicPort: p1, NodeID: "n1"}}
	st := f.Apply(routes)
	require.Len(t, st, 1)
	assert.Equal(t, "ERROR", st[0].State)
	assert.Contains(t, st[0].Message, "not published")
	// no listener took the port
	c, err := net.ListenUDP("udp", &net.UDPAddr{Port: p1})
	require.NoError(t, err)
	c.Close()

	f.SetPublished([]int{p1})
	assert.Equal(t, "OK", f.Apply(routes)[0].State)
	// a port that stops being published loses its listener
	f.SetPublished([]int{})
	assert.Equal(t, "ERROR", f.Apply(routes)[0].State)
	c, err = net.ListenUDP("udp", &net.UDPAddr{Port: p1})
	require.NoError(t, err)
	c.Close()
}

func TestSessionExpiry(t *testing.T) {
	send := &fakeSender{}
	f := udp.New(send)
	defer f.Close()
	f.SetSessionTTL(50 * time.Millisecond)
	port := freePort(t)
	f.Apply([]agentapi.UDPRoute{{ServerID: "s1", PublicPort: port, NodeID: "n1"}})

	p := player(t, port)
	_, err := p.Write([]byte("x"))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return f.Sessions() == 1 }, 2*time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool { return f.Sessions() == 0 }, 3*time.Second, 10*time.Millisecond)

	// the old session id is dead; the player gets a new one
	old := send.all()[0].session
	f.FromAgent("n1", "s1", old, []byte("late"))
	_, err = p.Write([]byte("y"))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(send.all()) == 2 }, 2*time.Second, 5*time.Millisecond)
	assert.NotEqual(t, old, send.all()[1].session)
}
