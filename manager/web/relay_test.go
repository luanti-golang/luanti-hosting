package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// relayCall sends a relay API request with protocol header and optional bearer.
func relayCall(t *testing.T, srv *httptest.Server, method, path, auth string, protocol int, body, out any) int {
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req, _ := http.NewRequest(method, srv.URL+agentapi.RelayBasePath+path, &buf)
	req.Header.Set(agentapi.RelayProtocolHeader, strconv.Itoa(protocol))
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

func TestRelayLifecycleOverHTTP(t *testing.T) {
	repos := testutil.SetupRepos(t)
	cfg := testConfig()
	cfg.RelayImage = "ghcr.io/x/relay:1"
	cfg.DefaultEngineVersion, cfg.DefaultUIVersion = "5.12.0", "1.80"
	api := web.NewApi(repos, cfg, "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()

	admin := newClient(t, srv)
	require.Equal(t, 200, admin.do("POST", "/api/register", &types.RegisterRequest{Name: "boss", Password: "correct horse"}, nil))
	require.Equal(t, 200, admin.do("POST", "/api/login", &types.LoginRequest{Username: "boss", Password: "correct horse"}, nil))
	user := newClient(t, srv)
	require.Equal(t, 200, user.do("POST", "/api/register", &types.RegisterRequest{Name: "carol", Password: "correct horse"}, nil))
	require.Equal(t, 200, user.do("POST", "/api/login", &types.LoginRequest{Username: "carol", Password: "correct horse"}, nil))

	// only admins touch relays
	for _, c := range []*client{user, newClient(t, srv)} {
		code := 401
		if c == user {
			code = 403
		}
		assert.Equal(t, code, c.do("GET", "/api/admin/relays", nil, nil))
		assert.Equal(t, code, c.do("POST", "/api/admin/relays", map[string]any{"name": "mine"}, nil))
		assert.Equal(t, code, c.do("POST", "/api/admin/nodes/x/relay", map[string]any{"relay_id": ""}, nil))
	}

	// create
	settings := map[string]any{
		"name": "relay-1", "port_range_start": 40000, "port_range_end": 40009, "tunnel_port": 7400,
		"acme_email": "ops@example.org",
	}
	assert.Equal(t, 400, admin.do("POST", "/api/admin/relays", map[string]any{"name": "Bad Name"}, nil))
	install := &web.RelayInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays", settings, install))
	assert.NotContains(t, mustJSON(t, install.Relay), "token")
	token := regexp.MustCompile(`RELAY_TOKEN: "([0-9a-f]{64})"`).FindStringSubmatch(install.Compose)
	require.Len(t, token, 2, install.Compose)
	assert.Contains(t, install.Compose, "ghcr.io/x/relay:1")
	relayID := install.Relay.ID

	// a node behind the relay, and its agent
	nodeInstall := &web.NodeInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes", map[string]any{
		"name": "node-1", "max_servers": 5, "relay_id": relayID,
	}, nodeInstall))
	nodeID := nodeInstall.Node.ID
	nodeToken := regexp.MustCompile(`AGENT_TOKEN=([0-9a-f]{64})`).FindStringSubmatch(nodeInstall.InstallCommand)[1]
	regResp := &agentapi.RegisterResponse{}
	require.Equal(t, 200, agentCall(t, srv, "POST", "/register", "", agentapi.ProtocolVersion,
		&agentapi.RegisterRequest{AgentID: nodeID, RegistrationToken: nodeToken}, regResp))
	agentAuth := agentapi.AuthorizationHeader(nodeID, regResp.AgentSecret)

	// moving the node: only to another relay, never back to direct access
	assert.Equal(t, 404, admin.do("POST", "/api/admin/nodes/"+nodeID+"/relay", map[string]any{"relay_id": "missing"}, nil))
	assert.Equal(t, 400, admin.do("POST", "/api/admin/nodes/"+nodeID+"/relay", map[string]any{"relay_id": ""}, nil))
	assigned := &types.Node{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/nodes/"+nodeID+"/relay", map[string]any{"relay_id": relayID}, assigned))
	assert.Equal(t, relayID, assigned.RelayID)
	assert.Equal(t, 409, admin.do("DELETE", "/api/admin/relays/"+relayID, nil, nil), "it has a node")

	// relay: protocol check, registration
	fp := strings.Repeat("ab", 32)
	reg := &agentapi.RelayRegisterRequest{RelayID: relayID, RegistrationToken: token[1], RelayVersion: "1.0", TunnelCertFingerprint: fp}
	assert.Equal(t, 426, relayCall(t, srv, "POST", "/register", "", agentapi.RelayProtocolVersion+1, reg, nil))
	bad := *reg
	bad.RegistrationToken = "wrong"
	assert.Equal(t, 401, relayCall(t, srv, "POST", "/register", "", agentapi.RelayProtocolVersion, &bad, nil))
	regRelay := &agentapi.RelayRegisterResponse{}
	require.Equal(t, 200, relayCall(t, srv, "POST", "/register", "", agentapi.RelayProtocolVersion, reg, regRelay))
	relayAuth := agentapi.RelayAuthorizationHeader(relayID, regRelay.RelaySecret)

	// separate credentials
	hb := &agentapi.RelayHeartbeatResponse{}
	assert.Equal(t, 401, relayCall(t, srv, "POST", "/heartbeat", "", agentapi.RelayProtocolVersion, &agentapi.RelayHeartbeatRequest{}, nil))
	assert.Equal(t, 401, relayCall(t, srv, "POST", "/heartbeat", agentAuth, agentapi.RelayProtocolVersion, &agentapi.RelayHeartbeatRequest{}, nil), "an agent secret is no relay secret")
	assert.Equal(t, 401, agentCall(t, srv, "POST", "/heartbeat", relayAuth, agentapi.ProtocolVersion, &agentapi.HeartbeatRequest{}, nil), "a relay secret is no agent secret")
	req, _ := http.NewRequest("GET", srv.URL+agentapi.RelayBasePath+"/desired-state", nil)
	req.Header.Set(agentapi.RelayProtocolHeader, strconv.Itoa(agentapi.RelayProtocolVersion))
	resp, err := admin.c.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 401, resp.StatusCode, "a session cookie is no relay credential")

	assert.Equal(t, 400, relayCall(t, srv, "POST", "/heartbeat", relayAuth, agentapi.RelayProtocolVersion,
		&agentapi.RelayHeartbeatRequest{TunnelCertFingerprint: "nope"}, nil))
	require.Equal(t, 200, relayCall(t, srv, "POST", "/heartbeat", relayAuth, agentapi.RelayProtocolVersion,
		&agentapi.RelayHeartbeatRequest{RelayVersion: "1.0", TunnelCertFingerprint: fp}, hb))

	// the agent reports its certificate; the relay's desired state carries it
	nodeFP := strings.Repeat("cd", 32)
	agentHB := &agentapi.HeartbeatResponse{}
	require.Equal(t, 200, agentCall(t, srv, "POST", "/heartbeat", agentAuth, agentapi.ProtocolVersion,
		&agentapi.HeartbeatRequest{TunnelCertFingerprint: nodeFP}, agentHB))
	ds := &agentapi.RelayDesiredState{}
	require.Equal(t, 200, relayCall(t, srv, "GET", "/desired-state", relayAuth, agentapi.RelayProtocolVersion, nil, ds))
	assert.Equal(t, 7400, ds.TunnelPort)
	assert.Equal(t, []agentapi.RelayNode{{NodeID: nodeID, CertFingerprint: nodeFP}}, ds.Nodes)
	assert.Greater(t, ds.Revision, hb.DesiredRevision)

	// and the agent's, the relay's endpoint and certificate
	nds := &agentapi.DesiredState{}
	require.Equal(t, 200, agentCall(t, srv, "GET", "/desired-state", agentAuth, agentapi.ProtocolVersion, nil, nds))
	require.NotNil(t, nds.Relay)
	assert.Equal(t, fp, nds.Relay.CertFingerprint)

	// a user creates a server on the node and sees the relay address
	var view web.ServerView
	require.Equal(t, 200, user.do("POST", "/api/servers", map[string]any{"name": "w", "dns_name": "world", "node_id": nodeID}, &view))
	assert.Equal(t, 40000, view.Address.Port)
	assert.Equal(t, 40000, view.Server.Port)
	assert.Equal(t, "relay-1", view.RelayName)
	assert.Equal(t, types.RelayStateOnline, view.RelayState)
	require.Equal(t, 200, relayCall(t, srv, "GET", "/desired-state", relayAuth, agentapi.RelayProtocolVersion, nil, ds))
	require.Len(t, ds.UDPRoutes, 1)
	assert.Equal(t, 40000, ds.UDPRoutes[0].PublicPort)

	// status
	assert.Equal(t, 204, relayCall(t, srv, "POST", "/status", relayAuth, agentapi.RelayProtocolVersion, &agentapi.RelayStatusReport{
		RevisionApplied: ds.Revision,
		Nodes:           []agentapi.TunnelState{{NodeID: nodeID, Connected: true, Since: 1700000000, RxBytes: 5, TxBytes: 6}},
		Routes:          []agentapi.RouteStatus{{ServerID: view.Server.ID, State: "OK"}},
	}, nil))

	// admin views
	relays := []web.RelaySummary{}
	require.Equal(t, 200, admin.do("GET", "/api/admin/relays", nil, &relays))
	require.Len(t, relays, 1)
	assert.Equal(t, 1, relays[0].NodeCount)
	assert.Equal(t, 1, relays[0].RouteCount)
	assert.Equal(t, ds.Revision, relays[0].RevisionApplied)
	detail := &web.RelayDetail{}
	require.Equal(t, 200, admin.do("GET", "/api/admin/relays/"+relayID, nil, detail))
	require.Len(t, detail.Nodes, 1)
	assert.True(t, detail.Nodes[0].TunnelConnected)
	require.Len(t, detail.Servers, 1)
	assert.Equal(t, "OK", detail.Servers[0].RelayState)
	nodeDetail := &web.NodeDetail{}
	require.Equal(t, 200, admin.do("GET", "/api/admin/nodes/"+nodeID, nil, nodeDetail))
	require.NotNil(t, nodeDetail.Relay)
	assert.Equal(t, relayID, nodeDetail.Relay.ID)

	// update, rotate, disable
	settings["alias"] = "Main relay"
	updated := &types.Relay{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID, settings, updated))
	assert.Equal(t, "Main relay", updated.Alias)
	settings["port_range_end"] = 40001
	assert.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID, settings, nil))
	settings["port_range_end"] = 39999
	assert.Equal(t, 400, admin.do("POST", "/api/admin/relays/"+relayID, settings, nil))

	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/disable", nil, nil))
	assert.Equal(t, 403, relayCall(t, srv, "POST", "/heartbeat", relayAuth, agentapi.RelayProtocolVersion, &agentapi.RelayHeartbeatRequest{}, nil))
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/enable", nil, nil))
	rotated := &web.RelayInstall{}
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/rotate-token", map[string]any{"acme_email": "ops@example.org"}, rotated))
	assert.Equal(t, 401, relayCall(t, srv, "POST", "/heartbeat", relayAuth, agentapi.RelayProtocolVersion, &agentapi.RelayHeartbeatRequest{}, nil))
	assert.NotEqual(t, install.Compose, rotated.Compose)
	// the body is optional, but without any email nothing is rotated
	assert.Equal(t, 400, admin.do("POST", "/api/admin/relays/"+relayID+"/rotate-token", nil, nil))
	cfg.ACMEEmail = "default@example.org"
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/rotate-token", nil, &rotated))
	assert.Contains(t, rotated.Compose, "acme.email=default@example.org")
	// the options are the body's top-level fields
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/rotate-token", map[string]any{
		"external_traefik": true, "traefik_dynamic_dir": "/etc/traefik/dynamic", "traefik_network": "bridge",
	}, &rotated))
	assert.NotContains(t, rotated.Compose, "traefik:v3")
	assert.Contains(t, rotated.Compose, `TRAEFIK_BACKEND_URL: "http://host.docker.internal:7480"`)
	require.Equal(t, 200, admin.do("POST", "/api/admin/relays/"+relayID+"/rotate-token", map[string]any{
		"external_traefik": true, "traefik_dynamic_dir": "/etc/traefik/dynamic", "traefik_network": "docker",
		"traefik_docker_network": "proxy", "published_udp_ports": "40000",
	}, &rotated))
	assert.Contains(t, rotated.Compose, `PUBLISHED_UDP_PORTS: "40000"`)
	assert.Contains(t, rotated.Compose, `name: "proxy"`)
}

func TestRelayWhoami(t *testing.T) {
	repos := testutil.SetupRepos(t)
	cfg := testConfig()
	srv := httptest.NewServer(web.NewApi(repos, cfg, "test").Router(nil))
	defer srv.Close()

	who := &agentapi.RelayWhoamiResponse{}
	require.Equal(t, 200, relayCall(t, srv, "GET", "/whoami", "", agentapi.RelayProtocolVersion, nil, who), "no credentials needed")
	assert.Equal(t, "127.0.0.1", who.IP)
	assert.Equal(t, 426, relayCall(t, srv, "GET", "/whoami", "", 99, nil, nil))

	whoamiVia := func(srv *httptest.Server) string {
		req, _ := http.NewRequest("GET", srv.URL+agentapi.RelayBasePath+"/whoami", nil)
		req.Header.Set(agentapi.RelayProtocolHeader, strconv.Itoa(agentapi.RelayProtocolVersion))
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		who := &agentapi.RelayWhoamiResponse{}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(who))
		return who.IP
	}
	assert.Equal(t, "127.0.0.1", whoamiVia(srv), "X-Forwarded-For counts only with TRUST_PROXY")

	cfg = testConfig()
	cfg.TrustProxy = true
	proxied := httptest.NewServer(web.NewApi(repos, cfg, "test").Router(nil))
	defer proxied.Close()
	assert.Equal(t, "203.0.113.9", whoamiVia(proxied))
}
