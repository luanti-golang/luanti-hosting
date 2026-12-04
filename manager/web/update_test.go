package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// updateCall asks an update endpoint, with any protocol header.
func updateCall(t *testing.T, srv *httptest.Server, path, header, auth string, protocol int, out any) int {
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	req.Header.Set(header, strconv.Itoa(protocol))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == 200 {
		require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp.StatusCode
}

func TestUpdatesOverHTTP(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	admin := newClient(t, srv)
	require.Equal(t, 200, admin.do("POST", "/api/register", &types.RegisterRequest{Name: "boss", Password: "correct horse"}, nil))
	require.Equal(t, 200, admin.do("POST", "/api/login", &types.LoginRequest{Username: "boss", Password: "correct horse"}, nil))
	user := newClient(t, srv)
	require.Equal(t, 200, user.do("POST", "/api/register", &types.RegisterRequest{Name: "carol", Password: "correct horse"}, nil))
	require.Equal(t, 200, user.do("POST", "/api/login", &types.LoginRequest{Username: "carol", Password: "correct horse"}, nil))

	// settings are admin only
	assert.Equal(t, 403, user.do("GET", "/api/admin/updates", nil, nil))
	assert.Equal(t, 400, admin.do("POST", "/api/admin/updates", map[string]any{"agent_version": "no spaces"}, nil))
	s := &core.UpdateSettings{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/updates", map[string]any{"agent_version": "1.2.0", "relay_version": "1.1.0"}, s))
	assert.Equal(t, "1.2.0", s.AgentVersion)

	relay := &web.RelayInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays", map[string]any{
		"name": "relay-1", "port_range_start": 40000, "port_range_end": 40009, "tunnel_port": 7400, "acme_email": "ops@example.org",
	}, relay))
	install := &web.NodeInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes", map[string]any{"name": "node-1", "max_servers": 5, "relay_id": relay.Relay.ID}, install))
	token := regexp.MustCompile(`AGENT_TOKEN=([0-9a-f]{64})`).FindStringSubmatch(install.InstallCommand)
	require.Len(t, token, 2)
	regResp := &agentapi.RegisterResponse{}
	require.Equal(t, 200, agentCall(t, srv, "POST", "/register", "", agentapi.ProtocolVersion,
		&agentapi.RegisterRequest{AgentID: install.Node.ID, RegistrationToken: token[1]}, regResp))
	auth := agentapi.AuthorizationHeader(install.Node.ID, regResp.AgentSecret)

	// an agent outside the protocol range is rejected on the API, but still
	// learns its update
	tooOld := agentapi.MinProtocolVersion - 1
	assert.Equal(t, 426, agentCall(t, srv, "POST", "/heartbeat", auth, tooOld, &agentapi.HeartbeatRequest{}, nil))
	assert.Equal(t, 200, agentCall(t, srv, "POST", "/heartbeat", auth, agentapi.MinProtocolVersion, &agentapi.HeartbeatRequest{}, nil))
	info := &agentapi.UpdateInfo{}
	require.Equal(t, 200, updateCall(t, srv, agentapi.UpdatePath, agentapi.ProtocolHeader, auth, tooOld, info))
	assert.Equal(t, "1.2.0", info.Version)
	assert.Equal(t, 401, updateCall(t, srv, agentapi.UpdatePath, agentapi.ProtocolHeader, "", tooOld, nil))
	// a relay secret is no agent secret
	assert.Equal(t, 401, updateCall(t, srv, agentapi.RelayUpdatePath, agentapi.RelayProtocolHeader, auth, 1, nil))

	// a canary override on the node
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+install.Node.ID, map[string]any{
		"max_servers": 5, "agent_version_override": "1.3.0",
	}, nil))
	require.Equal(t, 200, updateCall(t, srv, agentapi.UpdatePath, agentapi.ProtocolHeader, auth, agentapi.ProtocolVersion, info))
	assert.Equal(t, "1.3.0", info.Version)
}
