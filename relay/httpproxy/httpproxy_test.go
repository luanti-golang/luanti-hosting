package httpproxy_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/httpproxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDialer stands in for the tunnel: node/server -> a local address.
type fakeDialer struct {
	mu      sync.Mutex
	targets map[string]string // node/server -> addr
	dials   []string
}

func (d *fakeDialer) OpenStream(ctx context.Context, node, server string) (net.Conn, error) {
	d.mu.Lock()
	addr, ok := d.targets[node+"/"+server]
	d.dials = append(d.dials, node+"/"+server)
	d.mu.Unlock()
	if !ok {
		return nil, errors.New("the node's tunnel is not connected")
	}
	var nd net.Dialer
	return nd.DialContext(ctx, "tcp", addr)
}

func backend(t *testing.T, name string) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			conn, rw, err := w.(http.Hijacker).Hijack()
			require.NoError(t, err)
			defer conn.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			rw.Flush()
			// echo
			buf := make([]byte, 64)
			n, _ := rw.Read(buf)
			rw.Write(append([]byte(name+" echo "), buf[:n]...))
			rw.Flush()
			return
		}
		w.Header().Set("X-Backend", name)
		io.WriteString(w, strings.Join([]string{
			r.Host, r.URL.Path, r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Forwarded-Proto"),
		}, "|"))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestProxy(t *testing.T) {
	a, b := backend(t, "a"), backend(t, "b")
	d := &fakeDialer{targets: map[string]string{
		"n1/s1": a.Listener.Addr().String(),
		"n2/s2": b.Listener.Addr().String(),
	}}
	p := httpproxy.New(d)
	defer p.Close()
	p.SetRoutes([]agentapi.HTTPRoute{
		{ServerID: "s1", FQDN: "World.example.org", NodeID: "n1", TargetPort: 30000},
		{ServerID: "s2", FQDN: "other.example.org", NodeID: "n2", TargetPort: 30001},
		{ServerID: "s3", FQDN: "down.example.org", NodeID: "n3", TargetPort: 30002},
	})
	front := httptest.NewServer(p)
	defer front.Close()

	get := func(host, path string, hdr map[string]string) (int, string, http.Header) {
		req, _ := http.NewRequest("GET", front.URL+path, nil)
		req.Host = host
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), resp.Header
	}

	// routed by Host (case and port ignored), Traefik's headers kept as they are
	code, body, hdr := get("world.example.org:443", "/api/status", map[string]string{
		"X-Forwarded-For": "203.0.113.7", "X-Forwarded-Proto": "https",
	})
	assert.Equal(t, 200, code)
	assert.Equal(t, "a", hdr.Get("X-Backend"))
	assert.Equal(t, "world.example.org:443|/api/status|203.0.113.7|https", body)

	code, _, hdr = get("other.example.org", "/", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, "b", hdr.Get("X-Backend"))

	// an unknown host and a node without a tunnel answer 502
	code, body, _ = get("nope.example.org", "/", nil)
	assert.Equal(t, 502, code)
	assert.Contains(t, body, "unknown host")
	code, body, _ = get("down.example.org", "/", nil)
	assert.Equal(t, 502, code)
	assert.Contains(t, body, "not connected")

	// the server moved to another node
	d.mu.Lock()
	d.targets["n9/s1"] = b.Listener.Addr().String()
	d.mu.Unlock()
	p.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "world.example.org", NodeID: "n9", TargetPort: 30000}})
	_, _, hdr = get("world.example.org", "/", nil)
	assert.Equal(t, "b", hdr.Get("X-Backend"))
	code, _, _ = get("other.example.org", "/", nil)
	assert.Equal(t, 502, code, "route removed")
}

func TestProxyWebSocket(t *testing.T) {
	a := backend(t, "a")
	p := httpproxy.New(&fakeDialer{targets: map[string]string{"n1/s1": a.Listener.Addr().String()}})
	defer p.Close()
	p.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "world.example.org", NodeID: "n1"}})
	front := httptest.NewServer(p)
	defer front.Close()

	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, err = io.WriteString(conn, "GET /api/ws HTTP/1.1\r\nHost: world.example.org\r\n"+
		"Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	require.NoError(t, err)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	require.NoError(t, err)
	assert.Equal(t, 101, resp.StatusCode)

	_, err = io.WriteString(conn, "ping")
	require.NoError(t, err)
	buf := make([]byte, 64)
	n, err := br.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "a echo ping", string(buf[:n]))
}
