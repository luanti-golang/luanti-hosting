package agent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDocker records which networks the agent ensured.
type fakeDocker struct {
	mu       sync.Mutex
	networks map[string]int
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
}

func (m *fakeManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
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
		PublicIPv4:        "192.0.2.10",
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
	assert.Equal(t, "192.0.2.10", hb.IPv4)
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
