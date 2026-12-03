package core_test

import (
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodeSettings(name string) *core.NodeSettings {
	return &core.NodeSettings{Name: name, MaxServers: 5, PortRangeStart: 30000, PortRangeEnd: 30099}
}

func setupNodeCore(t *testing.T) (*core.Core, *db.Repositories, *types.User) {
	repos := testutil.SetupRepos(t)
	c := core.New(repos, &types.Config{BaseURL: "https://hosting.example", AgentImage: "ghcr.io/x/agent:1"})
	admin, err := c.CreateUser("admin", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	return c, repos, admin
}

func TestCreateNodeValidation(t *testing.T) {
	c, _, admin := setupNodeCore(t)

	for _, s := range []*core.NodeSettings{
		{Name: "Upper", PortRangeStart: 30000, PortRangeEnd: 30001},
		{Name: "-dash", PortRangeStart: 30000, PortRangeEnd: 30001},
		{Name: "ok", PortRangeStart: 80, PortRangeEnd: 90},
		{Name: "ok", PortRangeStart: 30010, PortRangeEnd: 30000},
		{Name: "ok", MaxServers: -1, PortRangeStart: 30000, PortRangeEnd: 30001},
	} {
		_, _, err := c.CreateNode(s, admin.ID)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", s)
	}

	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.NodeStateCreated, n.State)
	assert.Len(t, token, 64)
	assert.NotContains(t, n.RegistrationTokenHash, token)

	_, _, err = c.CreateNode(nodeSettings("node-1"), admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "duplicate name")

	cmd := c.InstallCommand(n, token)
	assert.Contains(t, cmd, "-e AGENT_ID="+n.ID)
	assert.Contains(t, cmd, "-e AGENT_TOKEN="+token)
	assert.Contains(t, cmd, "MANAGER_URL=https://hosting.example")
	assert.Contains(t, cmd, "--add-host host.docker.internal:host-gateway")
}

func TestAgentRegistration(t *testing.T) {
	c, repos, admin := setupNodeCore(t)
	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)

	req := &agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: "wrong", AgentVersion: "1.0", DockerVersion: "29"}
	_, err = c.RegisterAgent(req, "203.0.113.5")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)

	req.RegistrationToken = token
	secret, err := c.RegisterAgent(req, "203.0.113.5")
	require.NoError(t, err)

	stored, err := repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, types.NodeStateOnline, stored.State)
	assert.Equal(t, "203.0.113.5", stored.IPv4, "falls back to the request address")
	assert.Equal(t, "29", stored.DockerVersion)
	assert.Empty(t, stored.RegistrationTokenHash)

	// the registration token works only once
	_, err = c.RegisterAgent(req, "203.0.113.5")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)

	// the secret authenticates
	auth, err := c.AuthenticateAgent(n.ID, secret)
	require.NoError(t, err)
	assert.Equal(t, n.ID, auth.ID)
	_, err = c.AuthenticateAgent(n.ID, "nope")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)
	_, err = c.AuthenticateAgent("unknown", secret)
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)
}

func TestRegistrationTokenExpiry(t *testing.T) {
	c, repos, admin := setupNodeCore(t)
	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)
	require.NoError(t, repos.NodeRepo.UpdateColumns(n.ID, map[string]any{"registration_expires": time.Now().Add(-time.Minute).Unix()}))

	_, err = c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token}, "")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)
}

func TestHeartbeatAndOffline(t *testing.T) {
	c, repos, admin := setupNodeCore(t)
	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)
	secret, err := c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token, IPv4: "198.51.100.1"}, "")
	require.NoError(t, err)

	// goes offline without heartbeat
	require.NoError(t, c.MarkOfflineNodes(time.Now().Add(2*core.NodeOfflineAfter)))
	stored, _ := repos.NodeRepo.GetByID(n.ID)
	assert.Equal(t, types.NodeStateOffline, stored.State)

	// a heartbeat brings it back and returns the revision
	auth, err := c.AuthenticateAgent(n.ID, secret)
	require.NoError(t, err)
	resp, err := c.AgentHeartbeat(auth, &agentapi.HeartbeatRequest{AgentVersion: "1.1", IPv6: "2001:db8::1"}, "")
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.DesiredRevision)
	stored, _ = repos.NodeRepo.GetByID(n.ID)
	assert.Equal(t, types.NodeStateOnline, stored.State)
	assert.Equal(t, "1.1", stored.AgentVersion)
	assert.Equal(t, "2001:db8::1", stored.IPv6)

	// a heartbeat that races with "disable" does not re-enable the node
	_, err = c.SetNodeDisabled(n.ID, true, admin.ID)
	require.NoError(t, err)
	_, err = c.AgentHeartbeat(auth, &agentapi.HeartbeatRequest{}, "")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized)
	stored, _ = repos.NodeRepo.GetByID(n.ID)
	assert.Equal(t, types.NodeStateDisabled, stored.State)

	// disabled nodes are rejected; enabling makes them OFFLINE until the next heartbeat
	_, err = c.AuthenticateAgent(n.ID, secret)
	assert.ErrorIs(t, err, core.ErrNodeDisabled)
	enabled, err := c.SetNodeDisabled(n.ID, false, admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.NodeStateOffline, enabled.State)
}

func TestRotateNodeToken(t *testing.T) {
	c, _, admin := setupNodeCore(t)
	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)
	secret, err := c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token}, "")
	require.NoError(t, err)

	rotated, newToken, err := c.RotateNodeToken(n.ID, admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.NodeStateCreated, rotated.State)

	_, err = c.AuthenticateAgent(n.ID, secret)
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized, "old secret is revoked")
	_, err = c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token}, "")
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized, "old registration token is useless")
	_, err = c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: newToken}, "")
	assert.NoError(t, err)
}

func TestUpdateAndDeleteNode(t *testing.T) {
	c, repos, admin := setupNodeCore(t)
	n, _, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)

	require.NoError(t, repos.ServerRepo.Insert(&types.Server{UserID: admin.ID, NodeID: n.ID, Name: "s", DNSName: "s", Port: 30050,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))

	// the name is fixed, the range must keep port 30050
	s := nodeSettings("renamed")
	s.Alias = "Main node"
	s.PortRangeStart, s.PortRangeEnd = 30000, 30040
	_, err = c.UpdateNode(n.ID, s)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)

	s.PortRangeEnd = 30060
	updated, err := c.UpdateNode(n.ID, s)
	require.NoError(t, err)
	assert.Equal(t, "node-1", updated.Name)
	assert.Equal(t, "Main node", updated.Alias)
	assert.Equal(t, 30060, updated.PortRangeEnd)

	assert.ErrorIs(t, c.DeleteNode(n.ID, admin.ID), core.ErrNodeHasServers)
	servers, _ := repos.ServerRepo.GetByNodeID(n.ID)
	require.NoError(t, repos.ServerRepo.Delete(servers[0].ID))
	assert.NoError(t, c.DeleteNode(n.ID, admin.ID))
	assert.ErrorIs(t, c.DeleteNode(n.ID, admin.ID), core.ErrNotFound)
}
