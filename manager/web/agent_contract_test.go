package web_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type contractDocker struct {
	mu      sync.Mutex
	network bool
}

func (d *contractDocker) Version(context.Context) (string, error) { return "29.0.0", nil }

func (d *contractDocker) EnsureImage(context.Context, string) error { return nil }

func (d *contractDocker) Inspect(context.Context, string) (*docker.ContainerInfo, error) {
	return nil, nil
}

func (d *contractDocker) Run(context.Context, *docker.ContainerSpec) error { return nil }

func (d *contractDocker) Start(context.Context, string) error { return nil }

func (d *contractDocker) Remove(context.Context, string) error { return nil }

func (d *contractDocker) EnsureNetwork(_ context.Context, name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.network = d.network || name == "luanti"
	return nil
}

func (d *contractDocker) ConnectContainer(context.Context, string, string) error { return nil }

func (d *contractDocker) hasNetwork() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.network
}

func (d *contractDocker) ListManaged(context.Context) ([]agentapi.ManagedContainer, error) {
	return nil, nil
}

// TestAgentContract runs the real agent against the real manager router.
func TestAgentContract(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	rl, _, err := api.Core().CreateRelay(&core.RelaySettings{
		Name: "relay", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ComposeOptions: core.ComposeOptions{ACMEEmail: "ops@example.org"},
	}, "admin")
	require.NoError(t, err)
	node, token, err := api.Core().CreateNode(&core.NodeSettings{Name: "contract", RelayID: rl.ID}, "admin")
	require.NoError(t, err)

	cfg := &agent.Config{
		ManagerURL:        srv.URL,
		AgentID:           node.ID,
		AgentToken:        token,
		DataDir:           t.TempDir(),
		PollInterval:      20 * time.Millisecond,
		HeartbeatInterval: 20 * time.Millisecond,
	}
	run := func(cond func() bool) {
		d := &contractDocker{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error)
		go func() { done <- agent.New(cfg, "1.2.3", d).Run(ctx) }()
		assert.Eventually(t, func() bool { return d.hasNetwork() && cond() }, 5*time.Second, 10*time.Millisecond)
		cancel()
		require.NoError(t, <-done)
	}

	// first start registers and comes online
	run(func() bool {
		n, err := repos.NodeRepo.GetByID(node.ID)
		require.NoError(t, err)
		return n.State == types.NodeStateOnline && n.LastSeen > 0
	})
	n, err := repos.NodeRepo.GetByID(node.ID)
	require.NoError(t, err)
	assert.Equal(t, "1.2.3", n.AgentVersion)
	assert.Equal(t, "29.0.0", n.DockerVersion)
	assert.Equal(t, "127.0.0.1", n.IPv4)

	// a restart reuses the stored secret: the registration token is spent, so
	// registering again would fail and the heartbeat would never arrive
	require.NoError(t, repos.NodeRepo.UpdateColumns(node.ID, map[string]any{"last_seen": 0}))
	run(func() bool {
		n, err := repos.NodeRepo.GetByID(node.ID)
		require.NoError(t, err)
		return n.LastSeen > 0
	})
}
