package web_test

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	agentclient "github.com/luanti-hosting/luanti-hosting/agent/client"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// registeredRelay creates a relay with ports 40000-40009 and registers it, so
// nodes behind it accept servers.
func registeredRelay(t *testing.T, c *core.Core, name string) *types.Relay {
	r, token, err := c.CreateRelay(&core.RelaySettings{
		Name: name, PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ComposeOptions: core.ComposeOptions{ACMEEmail: "ops@example.org"},
	}, "admin")
	require.NoError(t, err)
	_, err = c.RegisterRelay(&agentapi.RelayRegisterRequest{
		RelayID: r.ID, RegistrationToken: token, TunnelCertFingerprint: strings.Repeat("ab", 32),
	}, "198.51.100.7")
	require.NoError(t, err)
	return r
}

func loggedIn(t *testing.T, srv *httptest.Server, name string) *client {
	c := newClient(t, srv)
	require.Equal(t, 200, c.do("POST", "/api/register", &types.RegisterRequest{Name: name, Password: "correct horse"}, nil))
	require.Equal(t, 200, c.do("POST", "/api/login", &types.LoginRequest{Username: name, Password: "correct horse"}, nil))
	return c
}

func TestServerLifecycleOverHTTP(t *testing.T) {
	repos := testutil.SetupRepos(t)
	cfg := testConfig()
	cfg.ServerDomainSuffix = ".luanti.example"
	cfg.DefaultEngineVersion = "5.12.0"
	cfg.DefaultUIVersion = "1.80"
	api := web.NewApi(repos, cfg, "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()
	ctx := context.Background()

	admin := loggedIn(t, srv, "boss") // in ADMIN_USERS
	alice := loggedIn(t, srv, "alice")
	bob := loggedIn(t, srv, "bob")

	// a registered node, with the real agent client
	r := registeredRelay(t, api.Core(), "relay-1")
	node, token, err := api.Core().CreateNode(&core.NodeSettings{Name: "n1", MaxServers: 5, RelayID: r.ID}, "admin")
	require.NoError(t, err)
	agent := agentclient.New(srv.URL)
	reg, err := agent.Register(ctx, &agentapi.RegisterRequest{AgentID: node.ID, RegistrationToken: token})
	require.NoError(t, err)
	agent.SetCredentials(node.ID, reg.AgentSecret)

	info := &types.Info{}
	require.Equal(t, 200, alice.do("GET", "/api/info", nil, info))
	assert.Equal(t, "5.12.0", info.DefaultEngineVersion)

	choices := []core.NodeChoice{}
	require.Equal(t, 200, alice.do("GET", "/api/nodes", nil, &choices))
	require.Len(t, choices, 1)
	assert.Equal(t, 5, choices[0].Free)

	// create
	assert.Equal(t, 400, alice.do("POST", "/api/servers", map[string]any{"name": "x", "dns_name": "NOT OK"}, nil))
	view := &web.ServerView{}
	require.Equal(t, 200, alice.do("POST", "/api/servers", map[string]any{"name": "World", "dns_name": "world"}, view))
	id := view.Server.ID
	assert.Equal(t, "world.luanti.example:40000", view.Address.GameAddress)
	assert.Equal(t, "https://world.luanti.example/", view.Address.UIURL)
	assert.Equal(t, "n1", view.NodeName)
	assert.Equal(t, "relay-1", view.RelayName)
	stored, err := repos.ServerRepo.GetByID(id)
	require.NoError(t, err)
	require.NotEmpty(t, stored.JWTKey)
	assert.NotContains(t, mustJSON(t, view), stored.JWTKey, "secrets stay with the agent")
	assert.NotContains(t, mustJSON(t, view), stored.MtuiModKey)
	assert.Equal(t, 400, bob.do("POST", "/api/servers", map[string]any{"name": "x", "dns_name": "y", "node_id": "missing"}, nil), "unknown node")

	// access: owner and admin yes, others no
	assert.Equal(t, 200, alice.do("GET", "/api/servers/"+id, nil, nil))
	assert.Equal(t, 200, admin.do("GET", "/api/servers/"+id, nil, nil))
	assert.Equal(t, 404, bob.do("GET", "/api/servers/"+id, nil, nil))
	assert.Equal(t, 404, bob.do("DELETE", "/api/servers/"+id, nil, nil))
	list := []*web.ServerView{}
	require.Equal(t, 200, bob.do("GET", "/api/servers", nil, &list))
	assert.Empty(t, list)
	require.Equal(t, 200, alice.do("GET", "/api/servers", nil, &list))
	assert.Len(t, list, 1)
	assert.Equal(t, 403, alice.do("GET", "/api/admin/servers", nil, nil))
	require.Equal(t, 200, admin.do("GET", "/api/admin/servers", nil, &list))
	assert.Len(t, list, 1)

	// mtui admin login: a single-use token signed with the jwt key, never the key itself
	login := &web.MtuiLoginResponse{}
	assert.Equal(t, 404, bob.do("POST", "/api/servers/"+id+"/mtui-login", nil, nil))
	require.Equal(t, 200, alice.do("POST", "/api/servers/"+id+"/mtui-login", nil, login))
	assert.NotContains(t, login.URL, stored.JWTKey)
	u, err := url.Parse(login.URL)
	require.NoError(t, err)
	assert.Equal(t, "https://world.luanti.example/api/loginadmin/alice", u.Scheme+"://"+u.Host+u.Path)
	claims := jwt.MapClaims{}
	_, err = jwt.ParseWithClaims(u.Query().Get("token"), claims, func(*jwt.Token) (any, error) { return []byte(stored.JWTKey), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject("alice"))
	require.NoError(t, err)
	assert.Equal(t, "loginadmin", claims["purpose"])
	assert.NotEmpty(t, claims["jti"])
	assert.Equal(t, core.MtuiLoginLifetime.Seconds(), claims["exp"].(float64)-claims["iat"].(float64))
	login2 := &web.MtuiLoginResponse{}
	require.Equal(t, 200, admin.do("POST", "/api/servers/"+id+"/mtui-login", nil, login2))
	assert.NotEqual(t, login.URL, login2.URL, "a new token every time")

	// the agent sees it and reports on it
	ds, err := agent.DesiredState(ctx)
	require.NoError(t, err)
	require.Len(t, ds.Servers, 1)
	assert.Equal(t, "world.luanti.example", ds.Servers[0].FQDN)
	assert.Len(t, ds.Servers[0].JWTKey, 64)
	require.NoError(t, agent.Status(ctx, &agentapi.StatusReport{RevisionApplied: ds.Revision, Servers: []agentapi.ServerStatus{
		{ID: id, State: agentapi.ServerRunning, Engine: &agentapi.ContainerState{State: "running", Restarts: 1}},
	}}))
	require.Equal(t, 200, alice.do("GET", "/api/servers/"+id, nil, view))
	assert.Equal(t, types.ServerStateRunning, view.Server.State)
	assert.Equal(t, 1, view.Server.EngineRestarts)

	// update
	require.Equal(t, 200, alice.do("POST", "/api/servers/"+id, map[string]any{"name": "World", "engine_version": "5.13.0", "ui_version": "1.80"}, view))
	assert.Equal(t, "5.13.0", view.Server.EngineVersion)

	// delete with purge, the agent confirms, the row is gone
	require.Equal(t, 200, alice.do("DELETE", "/api/servers/"+id+"?purge=true", nil, view))
	assert.Equal(t, types.ServerStateRemoving, view.Server.State)
	ds, err = agent.DesiredState(ctx)
	require.NoError(t, err)
	assert.Equal(t, agentapi.ServerAbsent, ds.Servers[0].State)
	assert.True(t, ds.Servers[0].PurgeData)
	require.NoError(t, agent.Status(ctx, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{{ID: id, State: agentapi.ServerRemoved}}}))
	assert.Equal(t, 404, alice.do("GET", "/api/servers/"+id, nil, nil))

	// admins can forget a server whose node is gone
	require.Equal(t, 200, alice.do("POST", "/api/servers", map[string]any{"name": "Two", "dns_name": "two"}, view))
	assert.Equal(t, 403, alice.do("DELETE", "/api/admin/servers/"+view.Server.ID, nil, nil))
	assert.Equal(t, 204, admin.do("DELETE", "/api/admin/servers/"+view.Server.ID, nil, nil))
	assert.Equal(t, 404, alice.do("GET", "/api/servers/"+view.Server.ID, nil, nil))
}
