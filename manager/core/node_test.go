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

// relayID is the relay every node of the node tests is behind.
var relayID string

func nodeSettings(name string) *core.NodeSettings {
	return &core.NodeSettings{Name: name, MaxServers: 5, RelayID: relayID}
}

func setupNodeCore(t *testing.T) (*core.Core, *db.Repositories, *types.User) {
	repos := testutil.SetupRepos(t)
	c := core.New(repos, &types.Config{BaseURL: "https://hosting.example", AgentImage: "ghcr.io/x/agent:1"})
	admin, err := c.CreateUser("admin", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	r, _, err := c.CreateRelay(relaySettings("relay-1"), admin.ID)
	require.NoError(t, err)
	relayID = r.ID
	return c, repos, admin
}

func TestCreateNodeValidation(t *testing.T) {
	c, repos, admin := setupNodeCore(t)
	disabled, _, err := c.CreateRelay(relaySettings("relay-off"), admin.ID)
	require.NoError(t, err)
	_, err = c.SetRelayDisabled(disabled.ID, true, admin.ID)
	require.NoError(t, err)

	for _, s := range []*core.NodeSettings{
		{Name: "Upper", RelayID: relayID},
		{Name: "-dash", RelayID: relayID},
		{Name: "ok", MaxServers: -1, RelayID: relayID},
		{Name: "ok"},                       // no relay
		{Name: "ok", RelayID: "missing"},   // unknown relay
		{Name: "ok", RelayID: disabled.ID}, // disabled relay
	} {
		_, _, err := c.CreateNode(s, admin.ID)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", s)
	}

	relayRev := func() int64 {
		r, err := repos.RelayRepo.GetByID(relayID)
		require.NoError(t, err)
		return r.DesiredRevision
	}
	rev := relayRev()
	n, token, err := c.CreateNode(nodeSettings("node-1"), admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.NodeStateCreated, n.State)
	assert.Len(t, token, 64)
	assert.NotContains(t, n.RegistrationTokenHash, token)
	assert.Equal(t, relayID, n.RelayID)
	assert.Greater(t, relayRev(), rev, "the relay learns the node")

	_, _, err = c.CreateNode(nodeSettings("node-1"), admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "duplicate name")

	cmd := c.InstallCommand(n, token)
	assert.Contains(t, cmd, "-e AGENT_ID="+n.ID)
	assert.Contains(t, cmd, "-e AGENT_TOKEN="+token)
	assert.Contains(t, cmd, "MANAGER_URL=https://hosting.example")
	assert.NotContains(t, cmd, "--add-host", "the agent reaches nothing on the host")
	assert.NotContains(t, cmd, " -p ", "and publishes nothing")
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
	secret, err := c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token}, "198.51.100.1")
	require.NoError(t, err)

	// goes offline without heartbeat
	require.NoError(t, c.MarkOfflineNodes(time.Now().Add(2*core.NodeOfflineAfter)))
	stored, _ := repos.NodeRepo.GetByID(n.ID)
	assert.Equal(t, types.NodeStateOffline, stored.State)

	// a heartbeat brings it back and returns the revision
	auth, err := c.AuthenticateAgent(n.ID, secret)
	require.NoError(t, err)
	resp, err := c.AgentHeartbeat(auth, &agentapi.HeartbeatRequest{AgentVersion: "1.1"}, "2001:db8::1")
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

	require.NoError(t, repos.ServerRepo.Insert(&types.Server{UserID: admin.ID, NodeID: n.ID, RelayID: n.RelayID, Name: "s", DNSName: "s", Port: 40005,
		EngineVersion: "x", UIVersion: "x", JWTKey: "x", MtuiModKey: "x"}))

	// the name and the relay are fixed here
	other, _, err := c.CreateRelay(relaySettings("relay-2"), admin.ID)
	require.NoError(t, err)
	s := nodeSettings("renamed")
	s.Alias = "Main node"
	s.MaxServers = 8
	s.RelayID = other.ID
	_, err = c.UpdateNode(n.ID, &core.NodeSettings{Name: "x", MaxServers: -1}, admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	updated, err := c.UpdateNode(n.ID, s, admin.ID)
	require.NoError(t, err)
	assert.Equal(t, "node-1", updated.Name)
	assert.Equal(t, "Main node", updated.Alias)
	assert.Equal(t, 8, updated.MaxServers)
	assert.Equal(t, relayID, updated.RelayID, "moving goes through AssignNodeRelay")

	assert.ErrorIs(t, c.DeleteNode(n.ID, admin.ID), core.ErrNodeHasServers)
	servers, _ := repos.ServerRepo.GetByNodeID(n.ID)
	require.NoError(t, repos.ServerRepo.Delete(servers[0].ID))
	assert.NoError(t, c.DeleteNode(n.ID, admin.ID))
	assert.ErrorIs(t, c.DeleteNode(n.ID, admin.ID), core.ErrNotFound)
}
