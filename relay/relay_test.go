package relay_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay"
	"github.com/luanti-hosting/luanti-hosting/relay/traefik"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeManager serves the relay API with a fixed desired state.
type fakeManager struct {
	mu         sync.Mutex
	registered []agentapi.RelayRegisterRequest
	heartbeats []agentapi.RelayHeartbeatRequest
	reports    []agentapi.RelayStatusReport
	desired    agentapi.RelayDesiredState
	rejectAuth bool
	// whoami answers /whoami: "" as a manager without it, "remote" with the
	// request's address, anything else verbatim
	whoami   string
	whoamiBy []string // the addresses /whoami was asked from
}

func (m *fakeManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.Header.Get(agentapi.RelayProtocolHeader) != strconv.Itoa(agentapi.RelayProtocolVersion) {
		w.WriteHeader(http.StatusUpgradeRequired)
		return
	}
	if r.URL.Path == agentapi.RelayBasePath+"/whoami" && m.whoami != "" {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		m.whoamiBy = append(m.whoamiBy, host)
		ip := m.whoami
		if ip == "remote" {
			ip = host
		}
		_ = json.NewEncoder(w).Encode(&agentapi.RelayWhoamiResponse{IP: ip})
		return
	}
	if r.URL.Path != agentapi.RelayBasePath+"/register" && r.URL.Path != agentapi.RelayBasePath+"/whoami" &&
		(m.rejectAuth || r.Header.Get("Authorization") != agentapi.RelayAuthorizationHeader("relay-1", "s3cret")) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case agentapi.RelayBasePath + "/register":
		req := agentapi.RelayRegisterRequest{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.RegistrationToken != "reg-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.registered = append(m.registered, req)
		_ = json.NewEncoder(w).Encode(&agentapi.RelayRegisterResponse{RelaySecret: "s3cret"})
	case agentapi.RelayBasePath + "/heartbeat":
		req := agentapi.RelayHeartbeatRequest{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.heartbeats = append(m.heartbeats, req)
		_ = json.NewEncoder(w).Encode(&agentapi.RelayHeartbeatResponse{DesiredRevision: m.desired.Revision})
	case agentapi.RelayBasePath + "/desired-state":
		_ = json.NewEncoder(w).Encode(&m.desired)
	case agentapi.RelayBasePath + "/status":
		rep := agentapi.RelayStatusReport{}
		_ = json.NewDecoder(r.Body).Decode(&rep)
		m.reports = append(m.reports, rep)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *fakeManager) lastReport() *agentapi.RelayStatusReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.reports) == 0 {
		return nil
	}
	r := m.reports[len(m.reports)-1]
	return &r
}

func freeTCP(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func freeUDP(t *testing.T) int {
	c, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestRelay(t *testing.T) {
	takenUDP, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	defer takenUDP.Close()
	freePort, takenPort := freeUDP(t), takenUDP.LocalAddr().(*net.UDPAddr).Port
	tunnelPort := freeTCP(t)

	m := &fakeManager{desired: agentapi.RelayDesiredState{
		Revision:   3,
		TunnelPort: tunnelPort,
		Nodes:      []agentapi.RelayNode{{NodeID: "n1"}},
		UDPRoutes: []agentapi.UDPRoute{
			{ServerID: "s1", PublicPort: freePort, NodeID: "n1"},
			{ServerID: "s2", PublicPort: takenPort, NodeID: "n1"},
		},
		HTTPRoutes: []agentapi.HTTPRoute{{ServerID: "s1", FQDN: "world.luanti.example", NodeID: "n1"}},
	}}
	mgr := httptest.NewServer(m)
	defer mgr.Close()

	traefikAddr := "127.0.0.1:" + strconv.Itoa(freeTCP(t))
	cfg := &relay.Config{
		ManagerURL:        mgr.URL,
		RelayID:           "relay-1",
		RelayToken:        "reg-token",
		DataDir:           t.TempDir(),
		PublicIPv4:        "198.51.100.1",
		TunnelPort:        freeTCP(t),
		HTTPListen:        "127.0.0.1:" + strconv.Itoa(freeTCP(t)),
		TraefikListen:     traefikAddr,
		TraefikFile:       filepath.Join(t.TempDir(), "luanti-relay.yml"),
		PollInterval:      20 * time.Millisecond,
		HeartbeatInterval: 20 * time.Millisecond,
	}

	run := func(check func(r *relay.Relay)) {
		r := relay.New(cfg, "1.2.3")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error)
		go func() { done <- r.Run(ctx) }()
		check(r)
		cancel()
		require.NoError(t, <-done)
	}

	var fp string
	run(func(r *relay.Relay) {
		require.Eventually(t, func() bool { return m.lastReport() != nil }, 5*time.Second, 10*time.Millisecond)
		fp = r.Fingerprint()

		rep := m.lastReport()
		assert.Equal(t, int64(3), rep.RevisionApplied)
		assert.Equal(t, []agentapi.TunnelState{{NodeID: "n1"}}, rep.Nodes)
		require.Len(t, rep.Routes, 2)
		assert.Equal(t, agentapi.RouteStatus{ServerID: "s1", State: "OK"}, rep.Routes[0])
		assert.Equal(t, "s2", rep.Routes[1].ServerID)
		assert.Equal(t, "ERROR", rep.Routes[1].State)
		assert.Contains(t, rep.Routes[1].Message, "address already in use")

		// the desired tunnel port took over from TUNNEL_PORT
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(tunnelPort))
		require.NoError(t, err)
		c.Close()

		// Traefik's provider endpoint has the route
		resp, err := http.Get("http://" + traefikAddr + traefik.Path)
		require.NoError(t, err)
		defer resp.Body.Close()
		tc := &traefik.Config{}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(tc))
		assert.Equal(t, "Host(`world.luanti.example`)", tc.HTTP.Routers["server-s1"].Rule)

		// ... and so has the file for an existing Traefik's file provider
		b, err := os.ReadFile(cfg.TraefikFile)
		require.NoError(t, err)
		fc := &traefik.Config{}
		require.NoError(t, json.Unmarshal(b, fc))
		assert.Equal(t, tc, fc)

		// the proxy answers 502 while the node is not connected
		req, _ := http.NewRequest("GET", "http://"+cfg.HTTPListen+"/", nil)
		req.Host = "world.luanti.example"
		resp2, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp2.Body.Close()
		assert.Equal(t, 502, resp2.StatusCode)
	})

	m.mu.Lock()
	require.Len(t, m.registered, 1)
	assert.Equal(t, agentapi.RelayRegisterRequest{
		RelayID: "relay-1", RegistrationToken: "reg-token", RelayVersion: "1.2.3",
		PublicIPv4: "198.51.100.1", TunnelCertFingerprint: fp,
	}, m.registered[0])
	require.NotEmpty(t, m.heartbeats)
	assert.Equal(t, fp, m.heartbeats[0].TunnelCertFingerprint)
	m.reports = nil
	m.mu.Unlock()
	st, err := os.Stat(cfg.DataDir + "/relay/credentials.json")
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	// a restart keeps the secret and the certificate; the port is free now
	takenUDP.Close()
	run(func(r *relay.Relay) {
		require.Eventually(t, func() bool {
			rep := m.lastReport()
			return rep != nil && len(rep.Routes) == 2 && rep.Routes[1].State == "OK"
		}, 5*time.Second, 10*time.Millisecond)
		assert.Equal(t, fp, r.Fingerprint())
	})
	m.mu.Lock()
	assert.Len(t, m.registered, 1, "no second registration")
	m.mu.Unlock()
}

// A relay whose container publishes only some ports reports routes on other
// ports, and a desired tunnel port it does not publish, as errors.
func TestRelayPublishedPorts(t *testing.T) {
	published, unpublished := freeUDP(t), freeUDP(t)
	tunnelPort := freeTCP(t)
	m := &fakeManager{desired: agentapi.RelayDesiredState{
		Revision:   1,
		TunnelPort: tunnelPort,
		Nodes:      []agentapi.RelayNode{{NodeID: "n1"}},
		UDPRoutes: []agentapi.UDPRoute{
			{ServerID: "s1", PublicPort: published, NodeID: "n1"},
			{ServerID: "s2", PublicPort: unpublished, NodeID: "n1"},
		},
	}}
	mgr := httptest.NewServer(m)
	defer mgr.Close()
	cfg := &relay.Config{
		ManagerURL: mgr.URL, RelayID: "relay-1", RelayToken: "reg-token", DataDir: t.TempDir(),
		TunnelPort:          tunnelPort,
		PublishedTunnelPort: tunnelPort,
		PublishedUDPPorts:   []int{published},
		HTTPListen:          "127.0.0.1:" + strconv.Itoa(freeTCP(t)),
		TraefikListen:       "127.0.0.1:" + strconv.Itoa(freeTCP(t)),
		PollInterval:        20 * time.Millisecond,
		HeartbeatInterval:   20 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- relay.New(cfg, "1").Run(ctx) }()
	defer func() {
		cancel()
		require.NoError(t, <-done)
	}()

	require.Eventually(t, func() bool { return m.lastReport() != nil }, 5*time.Second, 10*time.Millisecond)
	rep := m.lastReport()
	require.Len(t, rep.Routes, 2)
	assert.Equal(t, agentapi.RouteStatus{ServerID: "s1", State: "OK"}, rep.Routes[0])
	assert.Equal(t, "ERROR", rep.Routes[1].State)
	assert.Contains(t, rep.Routes[1].Message, "not published")
	// no listener on the unpublished port
	c, err := net.ListenUDP("udp", &net.UDPAddr{Port: unpublished})
	require.NoError(t, err)
	c.Close()

	// the manager moves the tunnel port: the published one stays open
	m.mu.Lock()
	m.desired.Revision, m.desired.TunnelPort = 2, freeTCP(t)
	m.mu.Unlock()
	require.Eventually(t, func() bool {
		rep := m.lastReport()
		return rep.RevisionApplied == 2
	}, 5*time.Second, 10*time.Millisecond)
	rep = m.lastReport()
	assert.Equal(t, "ERROR", rep.Routes[0].State)
	assert.Contains(t, rep.Routes[0].Message, "tunnel port")
	tc, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(tunnelPort))
	require.NoError(t, err)
	tc.Close()
}

// runUntilHeartbeat runs a relay against m until its first heartbeat and
// returns the registration and that heartbeat.
func runUntilHeartbeat(t *testing.T, m *fakeManager, cfg *relay.Config) (agentapi.RelayRegisterRequest, agentapi.RelayHeartbeatRequest) {
	mgr := httptest.NewServer(m)
	defer mgr.Close()
	cfg.ManagerURL, cfg.RelayID, cfg.RelayToken = mgr.URL, "relay-1", "reg-token"
	cfg.DataDir = t.TempDir()
	cfg.TunnelPort = freeTCP(t)
	cfg.HTTPListen = "127.0.0.1:" + strconv.Itoa(freeTCP(t))
	cfg.TraefikListen = "127.0.0.1:" + strconv.Itoa(freeTCP(t))
	cfg.PollInterval, cfg.HeartbeatInterval = 20*time.Millisecond, 20*time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- relay.New(cfg, "1").Run(ctx) }()
	require.Eventually(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.heartbeats) > 0
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
	m.mu.Lock()
	defer m.mu.Unlock()
	require.Len(t, m.registered, 1)
	return m.registered[0], m.heartbeats[0]
}

func TestRelayDiscoversAddresses(t *testing.T) {
	t.Run("both families", func(t *testing.T) {
		m := &fakeManager{whoami: "remote"}
		reg, hb := runUntilHeartbeat(t, m, &relay.Config{IPDiscovery: true, IPDiscoveryInterval: time.Hour})
		// the test manager listens on 127.0.0.1 only: IPv6 finds nothing
		assert.Equal(t, "127.0.0.1", reg.PublicIPv4)
		assert.Empty(t, reg.PublicIPv6)
		assert.Equal(t, "127.0.0.1", hb.PublicIPv4)
		m.mu.Lock()
		assert.Equal(t, []string{"127.0.0.1"}, m.whoamiBy, "asked once, until the interval passes")
		m.mu.Unlock()
	})
	t.Run("a configured address wins", func(t *testing.T) {
		m := &fakeManager{whoami: "remote"}
		reg, _ := runUntilHeartbeat(t, m, &relay.Config{IPDiscovery: true, PublicIPv4: "198.51.100.1"})
		assert.Equal(t, "198.51.100.1", reg.PublicIPv4)
		assert.Empty(t, reg.PublicIPv6)
	})
	t.Run("both configured: no discovery", func(t *testing.T) {
		m := &fakeManager{whoami: "remote"}
		reg, _ := runUntilHeartbeat(t, m, &relay.Config{IPDiscovery: true, PublicIPv4: "198.51.100.1", PublicIPv6: "2001:db8::1"})
		assert.Equal(t, "2001:db8::1", reg.PublicIPv6)
		assert.Empty(t, m.whoamiBy)
	})
	t.Run("disabled", func(t *testing.T) {
		m := &fakeManager{whoami: "remote"}
		reg, _ := runUntilHeartbeat(t, m, &relay.Config{})
		assert.Empty(t, reg.PublicIPv4)
		assert.Empty(t, m.whoamiBy)
	})
	t.Run("manager without the endpoint", func(t *testing.T) {
		reg, hb := runUntilHeartbeat(t, &fakeManager{}, &relay.Config{IPDiscovery: true})
		assert.Empty(t, reg.PublicIPv4)
		assert.Empty(t, hb.PublicIPv4)
	})
	t.Run("an answer of the wrong family is ignored", func(t *testing.T) {
		m := &fakeManager{whoami: "2001:db8::1"}
		reg, _ := runUntilHeartbeat(t, m, &relay.Config{IPDiscovery: true})
		assert.Empty(t, reg.PublicIPv4)
		assert.Empty(t, reg.PublicIPv6)
	})
}

func TestRelayNeedsToken(t *testing.T) {
	cfg := &relay.Config{ManagerURL: "http://127.0.0.1:1", RelayID: "r", DataDir: t.TempDir()}
	err := relay.New(cfg, "1").Run(t.Context())
	assert.ErrorContains(t, err, "RELAY_TOKEN is empty")
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("MANAGER_URL", "https://hosting.example")
	t.Setenv("RELAY_ID", "r1")
	t.Setenv("TUNNEL_PORT", "7500")
	cfg, err := relay.ConfigFromEnv()
	require.NoError(t, err)
	assert.Equal(t, 7500, cfg.TunnelPort)
	assert.Equal(t, "/data", cfg.DataDir)
	assert.Equal(t, relay.DefaultHTTPListen, cfg.HTTPListen)
	assert.Equal(t, relay.DefaultTraefikListen, cfg.TraefikListen)
	assert.Equal(t, traefik.Options{
		EntryPoint: "websecure", CertResolver: "le", BackendURL: "http://" + relay.DefaultHTTPListen,
	}, cfg.Traefik)
	assert.Empty(t, cfg.TraefikFile)
	assert.True(t, cfg.IPDiscovery)
	assert.Equal(t, relay.DefaultIPDiscoveryInterval, cfg.IPDiscoveryInterval)

	// an existing Traefik, reached over the docker bridge, with a wildcard certificate
	t.Setenv("HTTP_LISTEN", "172.17.0.1:7480")
	t.Setenv("TRAEFIK_ENTRYPOINT", "https")
	t.Setenv("TRAEFIK_CERTRESOLVER", "")
	t.Setenv("TRAEFIK_BACKEND_URL", "http://host.docker.internal:7480")
	t.Setenv("TRAEFIK_FILE", "/traefik-dynamic/luanti-relay.yml")
	cfg, err = relay.ConfigFromEnv()
	require.NoError(t, err)
	assert.Equal(t, traefik.Options{
		EntryPoint: "https", CertResolver: "", BackendURL: "http://host.docker.internal:7480",
	}, cfg.Traefik)
	assert.Equal(t, "/traefik-dynamic/luanti-relay.yml", cfg.TraefikFile)

	t.Setenv("TRAEFIK_ENTRYPOINT", "a b")
	t.Setenv("TRAEFIK_CERTRESOLVER", "le`")
	t.Setenv("TRAEFIK_BACKEND_URL", "host:7480")
	t.Setenv("TRAEFIK_FILE", "/traefik-dynamic/luanti-relay.json")
	_, err = relay.ConfigFromEnv()
	assert.ErrorContains(t, err, "TRAEFIK_ENTRYPOINT")
	assert.ErrorContains(t, err, "TRAEFIK_CERTRESOLVER")
	assert.ErrorContains(t, err, "TRAEFIK_BACKEND_URL")
	assert.ErrorContains(t, err, "TRAEFIK_FILE")
	for _, k := range []string{"HTTP_LISTEN", "TRAEFIK_ENTRYPOINT", "TRAEFIK_BACKEND_URL", "TRAEFIK_FILE"} {
		t.Setenv(k, "")
	}
	os.Unsetenv("TRAEFIK_CERTRESOLVER")

	assert.Nil(t, cfg.PublishedUDPPorts)
	assert.Zero(t, cfg.PublishedTunnelPort)
	t.Setenv("PUBLISHED_UDP_PORTS", "30000-30002,30010")
	t.Setenv("PUBLISHED_TUNNEL_PORT", "7400")
	cfg, err = relay.ConfigFromEnv()
	require.NoError(t, err)
	assert.Equal(t, []int{30000, 30001, 30002, 30010}, cfg.PublishedUDPPorts)
	assert.Equal(t, 7400, cfg.PublishedTunnelPort)
	t.Setenv("PUBLISHED_UDP_PORTS", "30000-")
	t.Setenv("PUBLISHED_TUNNEL_PORT", "x")
	_, err = relay.ConfigFromEnv()
	assert.ErrorContains(t, err, "PUBLISHED_UDP_PORTS")
	assert.ErrorContains(t, err, "PUBLISHED_TUNNEL_PORT")
	os.Unsetenv("PUBLISHED_UDP_PORTS")
	t.Setenv("PUBLISHED_TUNNEL_PORT", "")

	t.Setenv("IP_DISCOVERY", "false")
	cfg, err = relay.ConfigFromEnv()
	require.NoError(t, err)
	assert.False(t, cfg.IPDiscovery)
	t.Setenv("IP_DISCOVERY", "maybe")
	_, err = relay.ConfigFromEnv()
	assert.ErrorContains(t, err, "IP_DISCOVERY")
	t.Setenv("IP_DISCOVERY", "")

	t.Setenv("TUNNEL_PORT", "nope")
	t.Setenv("RELAY_ID", "")
	_, err = relay.ConfigFromEnv()
	assert.ErrorContains(t, err, "TUNNEL_PORT")
	assert.ErrorContains(t, err, "RELAY_ID is required")
}
