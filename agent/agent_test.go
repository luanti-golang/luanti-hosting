package agent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agent/reconcile"
	"github.com/luanti-hosting/luanti-hosting/agent/tunnel"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	relaytunnel "github.com/luanti-hosting/luanti-hosting/relay/tunnel"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDocker records which networks the agent ensured and runs containers in memory.
type fakeDocker struct {
	mu         sync.Mutex
	networks   map[string]int
	attached   map[string]string // network -> container
	containers map[string]*docker.ContainerInfo
}

func (f *fakeDocker) ConnectContainer(_ context.Context, network, container string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.attached == nil {
		f.attached = map[string]string{}
	}
	f.attached[network] = container
	return nil
}

func (f *fakeDocker) connected(network string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attached[network]
}

func (f *fakeDocker) EnsureImage(context.Context, string) error { return nil }

func (f *fakeDocker) Inspect(_ context.Context, name string) (*docker.ContainerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.containers[name]; c != nil {
		cp := *c
		return &cp, nil
	}
	return nil, nil
}

func (f *fakeDocker) Run(_ context.Context, spec *docker.ContainerSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.containers == nil {
		f.containers = map[string]*docker.ContainerInfo{}
	}
	f.containers[spec.Name] = &docker.ContainerInfo{Image: spec.Image, State: "running", Labels: spec.Labels}
	return nil
}

func (f *fakeDocker) Start(context.Context, string) error { return nil }

func (f *fakeDocker) Remove(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, name)
	return nil
}

func (f *fakeDocker) running(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.containers[name] != nil
}

func (f *fakeDocker) Version(context.Context) (string, error) { return "29.0.0", nil }

func (f *fakeDocker) EnsureNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.networks == nil {
		f.networks = map[string]int{}
	}
	f.networks[name]++
	return nil
}

func (f *fakeDocker) ensured(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.networks[name]
}

func (f *fakeDocker) ListManaged(context.Context) ([]agentapi.ManagedContainer, error) {
	return nil, nil
}

// fakeManager hands out one secret per registration token.
type fakeManager struct {
	registers, heartbeats atomic.Int32
	lastHeartbeat         atomic.Pointer[agentapi.HeartbeatRequest]
	desired               atomic.Pointer[agentapi.DesiredState]
	lastStatus            atomic.Pointer[agentapi.StatusReport]
	down                  atomic.Bool
}

func (m *fakeManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m.down.Load() {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	switch r.URL.Path {
	case agentapi.BasePath + "/desired-state":
		ds := m.desired.Load()
		if ds == nil {
			ds = &agentapi.DesiredState{Revision: 1, Servers: []agentapi.DesiredServer{}}
		}
		json.NewEncoder(w).Encode(ds)
	case agentapi.BasePath + "/status":
		req := &agentapi.StatusReport{}
		json.NewDecoder(r.Body).Decode(req)
		m.lastStatus.Store(req)
		w.WriteHeader(http.StatusNoContent)
	case agentapi.BasePath + "/register":
		req := &agentapi.RegisterRequest{}
		json.NewDecoder(r.Body).Decode(req)
		if req.RegistrationToken == "" || req.DockerVersion != "29.0.0" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.registers.Add(1)
		json.NewEncoder(w).Encode(&agentapi.RegisterResponse{AgentSecret: "secret-for-" + req.RegistrationToken})
	case agentapi.BasePath + "/heartbeat":
		req := &agentapi.HeartbeatRequest{}
		json.NewDecoder(r.Body).Decode(req)
		m.lastHeartbeat.Store(req)
		m.heartbeats.Add(1)
		json.NewEncoder(w).Encode(&agentapi.HeartbeatResponse{DesiredRevision: 1})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func testConfig(url, dataDir, token string) *agent.Config {
	return &agent.Config{
		ManagerURL:        url,
		AgentID:           "node-1",
		AgentToken:        token,
		DataDir:           dataDir,
		PollInterval:      20 * time.Millisecond,
		HeartbeatInterval: 20 * time.Millisecond,
	}
}

// runUntil runs the agent until cond holds, then stops it.
func runUntil(t *testing.T, a *agent.Agent, cond func() bool) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- a.Run(ctx) }()
	assert.Eventually(t, cond, 5*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
}

func TestAgentRegistersOnceAndHeartbeats(t *testing.T) {
	m := &fakeManager{}
	srv := httptest.NewServer(m)
	defer srv.Close()
	dir := t.TempDir()
	d := &fakeDocker{}

	// first start: register, heartbeat, bootstrap the network
	runUntil(t, agent.New(testConfig(srv.URL, dir, "tok1"), "1.0", d), func() bool {
		return m.heartbeats.Load() >= 2 && d.ensured("luanti") >= 1
	})
	assert.Equal(t, int32(1), m.registers.Load())
	hb := m.lastHeartbeat.Load()
	assert.Equal(t, "1.0", hb.AgentVersion)
	assert.NotEmpty(t, hb.TunnelCertFingerprint, "reported from the start")
	assert.NotNil(t, hb.Containers, "sent as [] rather than null")
	assert.Positive(t, hb.DiskFree)

	fi, err := os.Stat(filepath.Join(dir, "agent", "credentials.json"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	creds, err := agent.LoadCredentials(dir)
	require.NoError(t, err)
	assert.Equal(t, "secret-for-tok1", creds.Secret)

	// restart with the same command: no new registration
	before := m.heartbeats.Load()
	runUntil(t, agent.New(testConfig(srv.URL, dir, "tok1"), "1.0", d), func() bool {
		return m.heartbeats.Load() > before
	})
	assert.Equal(t, int32(1), m.registers.Load())

	// restart without AGENT_TOKEN (e.g. edited command): stored credentials still work
	before = m.heartbeats.Load()
	runUntil(t, agent.New(testConfig(srv.URL, dir, ""), "1.0", d), func() bool {
		return m.heartbeats.Load() > before
	})
	assert.Equal(t, int32(1), m.registers.Load())

	// a new install command after a token rotation: register again
	runUntil(t, agent.New(testConfig(srv.URL, dir, "tok2"), "1.0", d), func() bool {
		return m.registers.Load() == 2
	})
	creds, err = agent.LoadCredentials(dir)
	require.NoError(t, err)
	assert.Equal(t, "secret-for-tok2", creds.Secret)
}

func TestAgentNeedsTokenToRegister(t *testing.T) {
	err := agent.New(testConfig("http://127.0.0.1:1", t.TempDir(), ""), "1.0", &fakeDocker{}).Run(context.Background())
	assert.ErrorContains(t, err, "AGENT_TOKEN")
}

func TestAgentRetriesRegistration(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	m := &fakeManager{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		m.ServeHTTP(w, r)
	}))
	defer srv.Close()

	go func() {
		time.Sleep(100 * time.Millisecond)
		fail.Store(false)
	}()
	runUntil(t, agent.New(testConfig(srv.URL, t.TempDir(), "tok"), "1.0", &fakeDocker{}), func() bool {
		return m.heartbeats.Load() >= 1
	})
	assert.Equal(t, int32(1), m.registers.Load())
}

func TestAgentReconcilesAndReports(t *testing.T) {
	m := &fakeManager{}
	id := "0b1e8a3c-5f2d-4c1e-9a7b-123456789abc"
	m.desired.Store(&agentapi.DesiredState{Revision: 5, Servers: []agentapi.DesiredServer{{
		ID: id, Port: 30000, EngineVersion: "5.12.0", UIVersion: "1.80", Admin: "alice", State: agentapi.ServerPresent,
	}}})
	srv := httptest.NewServer(m)
	defer srv.Close()
	d := &fakeDocker{}
	a := agent.New(testConfig(srv.URL, t.TempDir(), "tok"), "1.0", d)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- a.Run(ctx) }()
	defer func() { cancel(); <-done }()

	// mtui runs, the server waits for a game
	assert.Eventually(t, func() bool {
		st := m.lastStatus.Load()
		return st != nil && st.RevisionApplied == 5 && len(st.Servers) == 1 && st.Servers[0].State == agentapi.ServerSetup
	}, 5*time.Second, 10*time.Millisecond)
	assert.True(t, d.running(reconcile.UIName(id)))

	// with the manager down the agent keeps the last state: the server is
	// still there, and a container that disappears comes back
	m.down.Store(true)
	require.NoError(t, d.Remove(context.Background(), reconcile.UIName(id)))
	assert.Eventually(t, func() bool { return d.running(reconcile.UIName(id)) }, 5*time.Second, 10*time.Millisecond)

	// back up, server deleted: containers go, REMOVED is reported
	m.down.Store(false)
	m.desired.Store(&agentapi.DesiredState{Revision: 6, Servers: []agentapi.DesiredServer{{ID: id, State: agentapi.ServerAbsent}}})
	assert.Eventually(t, func() bool {
		st := m.lastStatus.Load()
		return st.RevisionApplied == 6 && st.Servers[0].State == agentapi.ServerRemoved
	}, 5*time.Second, 10*time.Millisecond)
	assert.False(t, d.running(reconcile.UIName(id)))
}

func TestAgentTunnel(t *testing.T) {
	m := &fakeManager{}
	srv := httptest.NewServer(m)
	defer srv.Close()
	dir := t.TempDir()
	cfg := testConfig(srv.URL, dir, "tok")
	cfg.TunnelTimings = func(c *tunnel.Client) {
		c.MinBackoff = 20 * time.Millisecond
		c.MaxBackoff = 50 * time.Millisecond
	}
	keyPath := agent.TunnelKeyPath(dir)

	// a relay whose tunnel endpoint runs, but does not know the node yet
	relayCert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	rs := relaytunnel.New(relayCert, nil)
	require.NoError(t, rs.Listen(0))
	defer rs.Close()
	relay := &agentapi.DesiredRelay{
		Endpoint:        "127.0.0.1:" + strconv.Itoa(rs.Port()),
		CertFingerprint: tunnelproto.Fingerprint(relayCert.Certificate[0]),
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- agent.New(cfg, "1.0", &fakeDocker{}).Run(ctx) }()

	// the relay is not known yet: the agent still creates its certificate
	// right away and reports it, so the relay can learn it
	var fp string
	require.Eventually(t, func() bool {
		hb := m.lastHeartbeat.Load()
		if hb == nil {
			return false
		}
		fp = hb.TunnelCertFingerprint
		return fp != "" && hb.Tunnel != nil
	}, 5*time.Second, 10*time.Millisecond)
	assert.FileExists(t, keyPath)
	assert.False(t, m.lastHeartbeat.Load().Tunnel.Connected)

	// the relay becomes known, but rejects the node until it gets the fingerprint
	m.desired.Store(&agentapi.DesiredState{Revision: 2, Servers: []agentapi.DesiredServer{}, Relay: relay})
	time.Sleep(100 * time.Millisecond)
	assert.False(t, m.lastHeartbeat.Load().Tunnel.Connected)

	// the manager passes the fingerprint on to the relay: the tunnel comes up
	rs.SetNodes([]agentapi.RelayNode{{NodeID: "node-1", CertFingerprint: fp}})
	require.Eventually(t, func() bool {
		hb := m.lastHeartbeat.Load()
		return hb.Tunnel != nil && hb.Tunnel.Connected && hb.Tunnel.Since > 0
	}, 5*time.Second, 10*time.Millisecond)
	assert.True(t, rs.Status()[0].Connected)

	// the relay disappears from the desired state: the tunnel closes
	m.desired.Store(&agentapi.DesiredState{Revision: 3, Servers: []agentapi.DesiredServer{}})
	require.Eventually(t, func() bool { return !rs.Status()[0].Connected }, 5*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	// after a restart the same fingerprint is reported
	m.lastHeartbeat.Store(&agentapi.HeartbeatRequest{})
	runUntil(t, agent.New(cfg, "1.0", &fakeDocker{}), func() bool {
		hb := m.lastHeartbeat.Load()
		return hb.TunnelCertFingerprint == fp
	})
}

func TestAgentJoinsTheNetwork(t *testing.T) {
	m := &fakeManager{}
	srv := httptest.NewServer(m)
	defer srv.Close()
	cfg := testConfig(srv.URL, t.TempDir(), "tok")
	cfg.Container = "abc123"
	d := &fakeDocker{}
	runUntil(t, agent.New(cfg, "1.0", d), func() bool { return d.connected("luanti") == "abc123" })
}
