package web_test

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agent/reconcile"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/luanti-hosting/luanti-hosting/relay"
	"github.com/luanti-hosting/luanti-hosting/relay/updater"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/luanti-hosting/luanti-hosting/relayclient/tunnel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRelayContract runs the real relay against the real manager router.
func TestRelayContract(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	// free ports on this machine for the tunnel and the one public game port
	ln, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	tunnelPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	uc, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	gamePort := uc.LocalAddr().(*net.UDPAddr).Port
	uc.Close()

	c := api.Core()
	rl, token, err := c.CreateRelay(&core.RelaySettings{
		Name: "contract", PortRangeStart: gamePort, PortRangeEnd: gamePort, TunnelPort: tunnelPort, ComposeOptions: core.ComposeOptions{ACMEEmail: "ops@example.org"},
	}, "admin")
	require.NoError(t, err)
	node, _, err := c.CreateNode(&core.NodeSettings{Name: "behind", MaxServers: 5, RelayID: rl.ID}, "admin")
	require.NoError(t, err)
	// as if its agent had registered
	require.NoError(t, repos.NodeRepo.UpdateColumns(node.ID, map[string]any{"state": types.NodeStateOnline}))
	u, err := c.CreateUser("carol", "", "", types.UserTypeLocal)
	require.NoError(t, err)

	cfg := &relay.Config{
		ManagerURL:        srv.URL,
		RelayID:           rl.ID,
		RelayToken:        token,
		DataDir:           t.TempDir(),
		TunnelPort:        tunnelPort,
		HTTPListen:        "127.0.0.1:0",
		TraefikListen:     "127.0.0.1:0",
		PollInterval:      20 * time.Millisecond,
		HeartbeatInterval: 20 * time.Millisecond,
	}
	run := func(cond func() bool) *relay.Relay {
		r := relay.New(cfg, "1.2.3")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error)
		go func() { done <- r.Run(ctx) }()
		assert.Eventually(t, cond, 5*time.Second, 10*time.Millisecond)
		cancel()
		require.NoError(t, <-done)
		return r
	}

	// servers need a registered relay: nobody could reach them before
	_, err = c.CreateServer(u.ID, u.Name, &core.ServerCreate{Name: "w", DNSName: "world", NodeID: node.ID})
	var ve *core.ValidationError
	require.ErrorAs(t, err, &ve)

	// registers, comes online and applies the desired state
	r := run(func() bool {
		cur, err := repos.RelayRepo.GetByID(rl.ID)
		require.NoError(t, err)
		return cur.State == types.RelayStateOnline && cur.RevisionApplied == cur.DesiredRevision
	})
	cur, err := repos.RelayRepo.GetByID(rl.ID)
	require.NoError(t, err)
	assert.Equal(t, "1.2.3", cur.RelayVersion)
	assert.Equal(t, r.Fingerprint(), cur.TunnelCertFingerprint)
	assert.Equal(t, "127.0.0.1", cur.PublicIPv4)
	n, err := repos.NodeRepo.GetByID(node.ID)
	require.NoError(t, err)
	assert.False(t, n.TunnelConnected, "no agent dialed in")

	// now a server can be created; after a restart, which reuses the stored
	// secret (the registration token is spent), the relay reports its route
	s, err := c.CreateServer(u.ID, u.Name, &core.ServerCreate{Name: "w", DNSName: "world", NodeID: node.ID, EngineVersion: "5.12.0", UIVersion: "1.80"})
	require.NoError(t, err)
	assert.Equal(t, gamePort, s.Port)
	require.NoError(t, repos.RelayRepo.UpdateColumns(rl.ID, map[string]any{"last_seen": 0}))
	run(func() bool {
		cur, err := repos.RelayRepo.GetByID(rl.ID)
		require.NoError(t, err)
		sv, err := repos.ServerRepo.GetByID(s.ID)
		require.NoError(t, err)
		return cur.LastSeen > 0 && sv.RelayState == types.RelayRouteOK
	})

	// updates: the relay passes the wanted version on to its updater and
	// reports what the updater sees; the first accepted heartbeat leaves the
	// health marker the updater waits for
	_, err = c.SetUpdateSettings(&core.UpdateSettings{RelayVersion: "1.3.0"}, "admin")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(updater.Dir(cfg.DataDir), 0o700))
	require.NoError(t, os.WriteFile(updater.StatusPath(cfg.DataDir),
		[]byte(`{"image":"ghcr.io/org/relay:1.2.3","update":{"target":"ghcr.io/org/relay:1.3.0","state":"UPDATING"}}`), 0o600))
	cfg.UpdateInterval = 20 * time.Millisecond
	run(func() bool {
		b, err := os.ReadFile(updater.DesiredPath(cfg.DataDir))
		if err != nil {
			return false
		}
		cur, err := repos.RelayRepo.GetByID(rl.ID)
		require.NoError(t, err)
		return string(b) == `{"version":"1.3.0"}` && cur.RelayImage == "ghcr.io/org/relay:1.2.3" && cur.UpdateState == "UPDATING"
	})
	assert.FileExists(t, updater.HealthPath(cfg.DataDir))
}

// TestRelayedNodeContract runs the manager, a real relay, a real agent and a
// real relay-client: the agent's certificate reaches the relay through the
// manager, the server's route reaches the relay, the relay-client's tunnel
// comes up and the relay's report marks the node connected.
func TestRelayedNodeContract(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	ln, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	tunnelPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	uc, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	gamePort := uc.LocalAddr().(*net.UDPAddr).Port
	uc.Close()

	c := api.Core()
	rl, relayToken, err := c.CreateRelay(&core.RelaySettings{
		Name: "r", PortRangeStart: gamePort, PortRangeEnd: gamePort, TunnelPort: tunnelPort, ComposeOptions: core.ComposeOptions{ACMEEmail: "ops@example.org"},
	}, "admin")
	require.NoError(t, err)
	node, agentToken, err := c.CreateNode(&core.NodeSettings{Name: "behind", MaxServers: 5, RelayID: rl.ID}, "admin")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		assert.NoError(t, relay.New(&relay.Config{
			ManagerURL: srv.URL, RelayID: rl.ID, RelayToken: relayToken, DataDir: t.TempDir(),
			TunnelPort: tunnelPort, HTTPListen: "127.0.0.1:0", TraefikListen: "127.0.0.1:0",
			PollInterval: 20 * time.Millisecond, HeartbeatInterval: 20 * time.Millisecond,
		}, "1.0").Run(ctx))
	})
	agentDir := t.TempDir()
	wg.Go(func() {
		assert.NoError(t, agent.New(&agent.Config{
			ManagerURL: srv.URL, AgentID: node.ID, AgentToken: agentToken, DataDir: agentDir,
			RelayClientImage: "sha256:agent",
			PollInterval:     20 * time.Millisecond, HeartbeatInterval: 20 * time.Millisecond,
		}, "1.0", &contractDocker{}).Run(ctx))
	})
	defer func() { cancel(); wg.Wait() }()

	// a server on the node: the agent configures its relay-client, which
	// runs here instead of in a container
	require.Eventually(t, func() bool {
		n, err := repos.NodeRepo.GetByID(node.ID)
		require.NoError(t, err)
		return n.State == types.NodeStateOnline
	}, 10*time.Second, 20*time.Millisecond)
	admin, err := c.CreateUser("boss", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	s, err := c.CreateServer(admin.ID, admin.Name, &core.ServerCreate{Name: "world", DNSName: "world", NodeID: node.ID, EngineVersion: "5.12.0", UIVersion: "1.80"})
	require.NoError(t, err)
	rc := &relayclient.Runner{
		Dir:          reconcile.New(&reconcile.Config{DataDir: agentDir}, nil).RelayClientDir(s.ID),
		KeyFile:      agent.TunnelKeyPath(agentDir),
		PollInterval: 20 * time.Millisecond, StatusInterval: 100 * time.Millisecond,
		Timings: func(tc *tunnel.Client) {
			tc.MinBackoff = 20 * time.Millisecond
			tc.MaxBackoff = 50 * time.Millisecond
		},
	}
	wg.Go(func() { rc.Run(ctx) })

	assert.Eventually(t, func() bool {
		n, err := repos.NodeRepo.GetByID(node.ID)
		require.NoError(t, err)
		return n.TunnelConnected && n.TunnelSince > 0 && n.TunnelCertFingerprint != ""
	}, 10*time.Second, 20*time.Millisecond)
}
