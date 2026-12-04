package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// agentCall sends an agent API request with protocol header and optional bearer.
func agentCall(t *testing.T, srv *httptest.Server, method, path, auth string, protocol int, body, out any) int {
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req, _ := http.NewRequest(method, srv.URL+agentapi.BasePath+path, &buf)
	req.Header.Set(agentapi.ProtocolHeader, strconv.Itoa(protocol))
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

func TestNodeLifecycleOverHTTP(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	admin := newClient(t, srv)
	require.Equal(t, 200, admin.do("POST", "/api/register", &types.RegisterRequest{Name: "boss", Password: "correct horse"}, nil))
	require.Equal(t, 200, admin.do("POST", "/api/login", &types.LoginRequest{Username: "boss", Password: "correct horse"}, nil))

	// non-admins cannot manage nodes
	user := newClient(t, srv)
	require.Equal(t, 200, user.do("POST", "/api/register", &types.RegisterRequest{Name: "carol", Password: "correct horse"}, nil))
	require.Equal(t, 200, user.do("POST", "/api/login", &types.LoginRequest{Username: "carol", Password: "correct horse"}, nil))
	assert.Equal(t, 403, user.do("GET", "/api/admin/nodes", nil, nil))
	assert.Equal(t, 403, user.do("POST", "/api/admin/nodes", map[string]any{"name": "carols-node"}, nil))

	// create, behind a relay
	relay := &web.RelayInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays", map[string]any{
		"name": "relay-1", "port_range_start": 40000, "port_range_end": 40009, "tunnel_port": 7400, "acme_email": "ops@example.org",
	}, relay))
	assert.Equal(t, 400, admin.do("POST", "/api/admin/nodes", map[string]any{"name": "Bad Name", "relay_id": relay.Relay.ID}, nil))
	assert.Equal(t, 400, admin.do("POST", "/api/admin/nodes", map[string]any{"name": "no-relay"}, nil))
	install := &web.NodeInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes", map[string]any{
		"name": "node-1", "max_servers": 5, "relay_id": relay.Relay.ID,
	}, install))
	assert.Equal(t, relay.Relay.ID, install.Node.RelayID)
	assert.NotContains(t, mustJSON(t, install.Node), "registration_token_hash")
	token := regexp.MustCompile(`AGENT_TOKEN=([0-9a-f]{64})`).FindStringSubmatch(install.InstallCommand)
	require.Len(t, token, 2, install.InstallCommand)
	nodeID := install.Node.ID

	// agent: protocol check, registration, heartbeat
	reg := &agentapi.RegisterRequest{AgentID: nodeID, RegistrationToken: token[1], AgentVersion: "1.0"}
	assert.Equal(t, 426, agentCall(t, srv, "POST", "/register", "", agentapi.ProtocolVersion+1, reg, nil))
	regResp := &agentapi.RegisterResponse{}
	require.Equal(t, 200, agentCall(t, srv, "POST", "/register", "", agentapi.ProtocolVersion, reg, regResp))
	auth := agentapi.AuthorizationHeader(nodeID, regResp.AgentSecret)

	hb := &agentapi.HeartbeatResponse{}
	assert.Equal(t, 401, agentCall(t, srv, "POST", "/heartbeat", "", agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{}, nil))
	assert.Equal(t, 401, agentCall(t, srv, "POST", "/heartbeat", agentapi.AuthorizationHeader(nodeID, "wrong"), agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{}, nil))
	require.Equal(t, 200, agentCall(t, srv, "POST", "/heartbeat", auth, agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{AgentVersion: "1.0"}, hb))
	assert.Equal(t, int64(1), hb.DesiredRevision)

	// an admin session cookie does not work on agent routes
	req, _ := http.NewRequest("POST", srv.URL+agentapi.BasePath+"/heartbeat", bytes.NewBufferString("{}"))
	req.Header.Set(agentapi.ProtocolHeader, strconv.Itoa(agentapi.ProtocolVersion))
	resp, err := admin.c.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.NotEmpty(t, admin.c.Jar.Cookies(req.URL), "admin has a session cookie")
	assert.Equal(t, 401, resp.StatusCode)

	// detail shows the node online; the address came from the request
	detail := &web.NodeDetail{}
	require.Equal(t, 200, admin.do("GET", "/api/admin/nodes/"+nodeID, nil, detail))
	assert.Equal(t, types.NodeStateOnline, detail.Node.State)
	assert.Equal(t, "127.0.0.1", detail.Node.IPv4)

	// update
	updated := &types.Node{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+nodeID, map[string]any{
		"alias": "Main", "max_servers": 8,
	}, updated))
	assert.Equal(t, "Main", updated.Alias)
	assert.Equal(t, 8, updated.MaxServers)

	// disable: the agent is rejected with 403
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+nodeID+"/disable", nil, nil))
	assert.Equal(t, 403, agentCall(t, srv, "POST", "/heartbeat", auth, agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{}, nil))
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+nodeID+"/enable", nil, nil))

	// rotate: old secret stops working, new install command works
	rotated := &web.NodeInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+nodeID+"/rotate-token", nil, rotated))
	assert.Equal(t, 401, agentCall(t, srv, "POST", "/heartbeat", auth, agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{}, nil))
	assert.NotEqual(t, install.InstallCommand, rotated.InstallCommand)

	// list and delete
	nodes := []types.Node{}
	require.Equal(t, 200, admin.do("GET", "/api/admin/nodes", nil, &nodes))
	assert.Len(t, nodes, 1)
	assert.Equal(t, 204, admin.do("DELETE", "/api/admin/nodes/"+nodeID, nil, nil))
	assert.Equal(t, 404, admin.do("GET", "/api/admin/nodes/"+nodeID, nil, nil))
}

func mustJSON(t *testing.T, o any) string {
	b, err := json.Marshal(o)
	require.NoError(t, err)
	return string(b)
}
