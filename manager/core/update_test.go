package core_test

import (
	"strings"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettings(t *testing.T) {
	e := setupServerCore(t)
	e.cfg.AgentImage = "ghcr.io/org/luanti-hosting-agent:latest"
	e.cfg.RelayImage = "ghcr.io/org/luanti-hosting-relay:latest"
	n := e.onlineNode(t, "n1", 5, 40000, 40009)
	r, err := e.repos.RelayRepo.GetByID(n.RelayID)
	require.NoError(t, err)

	// off by default
	s, err := e.c.GetUpdateSettings()
	require.NoError(t, err)
	assert.Equal(t, "", s.AgentVersion)
	assert.Equal(t, "ghcr.io/org/luanti-hosting-agent", s.AgentRepository)
	info, err := e.c.AgentUpdate(n)
	require.NoError(t, err)
	assert.Equal(t, "", info.Version)
	// new installs use the configured image
	assert.Contains(t, e.c.InstallCommand(n, "token"), "ghcr.io/org/luanti-hosting-agent:latest")

	_, err = e.c.SetUpdateSettings(&core.UpdateSettings{AgentVersion: "1.0/../../x"}, e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)

	s, err = e.c.SetUpdateSettings(&core.UpdateSettings{AgentVersion: "1.2.0", RelayVersion: "1.1.0"}, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", s.AgentVersion)
	info, err = e.c.AgentUpdate(n)
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", info.Version)
	info, err = e.c.RelayUpdate(r)
	require.NoError(t, err)
	assert.Equal(t, "1.1.0", info.Version)
	// new installs start at the wanted version
	assert.Contains(t, e.c.InstallCommand(n, "token"), "ghcr.io/org/luanti-hosting-agent:1.2.0")
	compose, err := e.c.RelayCompose(r, "token", core.ComposeOptions{ACMEEmail: "ops@example.org"})
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(compose, `"ghcr.io/org/luanti-hosting-relay:1.1.0"`), compose)

	// a node override wins, e.g. a canary
	_, err = e.c.UpdateNode(n.ID, &core.NodeSettings{MaxServers: 5, AgentVersionOverride: "bad version"}, e.admin.ID)
	assert.ErrorAs(t, err, &ve)
	n, err = e.c.UpdateNode(n.ID, &core.NodeSettings{MaxServers: 5, AgentVersionOverride: "1.3.0-rc1"}, e.admin.ID)
	require.NoError(t, err)
	info, err = e.c.AgentUpdate(n)
	require.NoError(t, err)
	assert.Equal(t, "1.3.0-rc1", info.Version)

	s2 := relaySettings(r.Name)
	s2.RelayVersionOverride = "1.0.9"
	r, err = e.c.UpdateRelay(r.ID, s2, e.admin.ID)
	require.NoError(t, err)
	info, err = e.c.RelayUpdate(r)
	require.NoError(t, err)
	assert.Equal(t, "1.0.9", info.Version)
}

func TestHeartbeatRecordsUpdates(t *testing.T) {
	e := setupServerCore(t)
	n := e.onlineNode(t, "n1", 5, 40000, 40009)

	_, err := e.c.AgentHeartbeat(n, &agentapi.HeartbeatRequest{
		AgentVersion: "1.0", AgentImage: "ghcr.io/org/agent:1.0",
		Update: &agentapi.UpdateStatus{Target: "ghcr.io/org/agent:1.2", State: agentapi.UpdateFailed, Message: "did not become healthy"},
	}, "")
	require.NoError(t, err)
	n, err = e.repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/org/agent:1.0", n.AgentImage)
	assert.Equal(t, "FAILED", n.UpdateState)
	assert.Equal(t, "ghcr.io/org/agent:1.2: did not become healthy", n.UpdateMessage)

	// a heartbeat without an update clears it
	_, err = e.c.AgentHeartbeat(n, &agentapi.HeartbeatRequest{AgentVersion: "1.2", AgentImage: "ghcr.io/org/agent:1.2"}, "")
	require.NoError(t, err)
	n, err = e.repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, "", n.UpdateState)
	assert.Equal(t, "", n.UpdateMessage)

	r, err := e.repos.RelayRepo.GetByID(n.RelayID)
	require.NoError(t, err)
	_, err = e.c.RelayHeartbeat(r, &agentapi.RelayHeartbeatRequest{
		RelayVersion: "1.0", RelayImage: "ghcr.io/org/relay:1.0", TunnelCertFingerprint: fpRelay, PublicIPv4: r.PublicIPv4,
		Update: &agentapi.UpdateStatus{Target: "ghcr.io/org/relay:1.1", State: agentapi.UpdateInProgress},
	}, "")
	require.NoError(t, err)
	r, err = e.repos.RelayRepo.GetByID(r.ID)
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/org/relay:1.0", r.RelayImage)
	assert.Equal(t, "UPDATING", r.UpdateState)
}

func TestUpdateSettingsLatestVersion(t *testing.T) {
	e := setupServerCore(t)
	for version, want := range map[string]string{
		"":            "",
		"dev":         "",
		"1.2.0":       "1.2.0",
		"sha-ab3c4d7": "sha-ab3c4d7",
		"not a tag":   "",
	} {
		e.c.SetVersion(version)
		s, err := e.c.GetUpdateSettings()
		require.NoError(t, err)
		assert.Equal(t, want, s.LatestVersion, version)
	}
}
