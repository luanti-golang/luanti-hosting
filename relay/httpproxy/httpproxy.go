// Package httpproxy is the relay's plain HTTP listener behind Traefik. It
// routes each request by Host to the server's mtui through the node's tunnel.
package httpproxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/sirupsen/logrus"
)

// Dialer opens a stream to a server's mtui port through a node's tunnel.
type Dialer interface {
	OpenStream(ctx context.Context, nodeID, serverID string) (net.Conn, error)
}

type Proxy struct {
	dial      Dialer
	transport *http.Transport
	rp        *httputil.ReverseProxy

	mu       sync.RWMutex
	byHost   map[string]agentapi.HTTPRoute
	byServer map[string]agentapi.HTTPRoute
}

func New(d Dialer) *Proxy {
	p := &Proxy{dial: d, byHost: map[string]agentapi.HTTPRoute{}, byServer: map[string]agentapi.HTTPRoute{}}
	p.transport = &http.Transport{
		// the URL's host is the server id; see rewrite
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			serverID, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			p.mu.RLock()
			r, ok := p.byServer[serverID]
			p.mu.RUnlock()
			if !ok {
				return nil, errUnknownServer
			}
			return p.dial.OpenStream(ctx, r.NodeID, r.ServerID)
		},
		Proxy:                 nil, // never through the relay host's proxy
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	p.rp = &httputil.ReverseProxy{
		Rewrite:   p.rewrite,
		Transport: p.transport,
		// mtui streams logs and events; pass them on without buffering
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logrus.WithError(err).WithField("host", r.Host).Debug("relay proxy request failed")
			http.Error(w, "server unreachable: "+err.Error(), http.StatusBadGateway)
		},
	}
	return p
}

var errUnknownServer = errors.New("unknown server")

// SetRoutes replaces the routing table.
func (p *Proxy) SetRoutes(routes []agentapi.HTTPRoute) {
	byHost := make(map[string]agentapi.HTTPRoute, len(routes))
	byServer := make(map[string]agentapi.HTTPRoute, len(routes))
	for _, r := range routes {
		byHost[strings.ToLower(r.FQDN)] = r
		byServer[r.ServerID] = r
	}
	p.mu.Lock()
	changed := len(byServer) != len(p.byServer)
	for id, r := range byServer {
		if p.byServer[id] != r {
			changed = true
		}
	}
	p.byHost, p.byServer = byHost, byServer
	p.mu.Unlock()
	if changed {
		// pooled connections may lead to a node the server is no longer on
		p.transport.CloseIdleConnections()
	}
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.RLock()
	_, ok := p.byHost[hostOnly(r.Host)]
	p.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown host", http.StatusBadGateway)
		return
	}
	p.rp.ServeHTTP(w, r)
}

// rewrite targets the server by id and keeps the Host and the X-Forwarded
// headers Traefik set, so mtui sees the player's address and the https scheme.
func (p *Proxy) rewrite(pr *httputil.ProxyRequest) {
	p.mu.RLock()
	route := p.byHost[hostOnly(pr.In.Host)]
	p.mu.RUnlock()
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = route.ServerID + ":80"
	pr.Out.Host = pr.In.Host
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"} {
		if v, ok := pr.In.Header[h]; ok {
			pr.Out.Header[h] = v
		}
	}
}

// Close drops pooled connections.
func (p *Proxy) Close() {
	p.transport.CloseIdleConnections()
}
