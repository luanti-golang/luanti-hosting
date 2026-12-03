package core_test

import (
	"context"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/dns"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type serverEnv struct {
	c     *core.Core
	repos *db.Repositories
	cfg   *types.Config
	admin *types.User
	user  *types.User
}

func setupServerCore(t *testing.T) *serverEnv {
	repos := testutil.SetupRepos(t)
	cfg := &types.Config{
		BaseURL:              "https://hosting.example",
		ServerDomainSuffix:   ".luanti.example",
		DefaultEngineVersion: "5.12.0",
		DefaultUIVersion:     "1.80",
	}
	c := core.New(repos, cfg)
	admin, err := c.CreateUser("admin", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	require.NoError(t, repos.UserRepo.Update(&types.User{ID: admin.ID, Name: admin.Name, Type: admin.Type, Role: types.UserRoleAdmin, Created: admin.Created}))
	user, err := c.CreateUser("alice", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	return &serverEnv{c: c, repos: repos, cfg: cfg, admin: admin, user: user}
}

// onlineNode creates a registered node with the given capacity.
func (e *serverEnv) onlineNode(t *testing.T, name string, maxServers, portStart, portEnd int) *types.Node {
	n, token, err := e.c.CreateNode(&core.NodeSettings{Name: name, MaxServers: maxServers, PortRangeStart: portStart, PortRangeEnd: portEnd}, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.RegisterAgent(&agentapi.RegisterRequest{AgentID: n.ID, RegistrationToken: token, IPv4: "203.0.113.1"}, "")
	require.NoError(t, err)
	n, err = e.repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	return n
}

func (e *serverEnv) revision(t *testing.T, nodeID string) int64 {
	n, err := e.repos.NodeRepo.GetByID(nodeID)
	require.NoError(t, err)
	return n.DesiredRevision
}

func TestCreateServerValidation(t *testing.T) {
	e := setupServerCore(t)
	e.onlineNode(t, "n1", 5, 30000, 30009)

	for _, req := range []*core.ServerCreate{
		{Name: "", DNSName: "ok"},
		{Name: "x", DNSName: "Bad_Name"},
		{Name: "x", DNSName: "node"},
		{Name: "x", DNSName: "ok", EngineVersion: "5.12:evil"},
		{Name: "x", DNSName: "ok", UIVersion: "../x"},
		{Name: "x", DNSName: "ok", Admin: "has space"},
		{Name: "x", DNSName: "ok", NodeID: "missing"},
	} {
		_, err := e.c.CreateServer(e.user.ID, e.user.Name, req)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", req)
	}

	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: " My server ", DNSName: "My-Server"})
	require.NoError(t, err)
	assert.Equal(t, "My server", s.Name)
	assert.Equal(t, "my-server", s.DNSName)
	assert.Equal(t, "5.12.0", s.EngineVersion, "default")
	assert.Equal(t, "1.80", s.UIVersion, "default")
	assert.Equal(t, "alice", s.Admin, "the user's name")
	assert.Len(t, s.JWTKey, 64)
	assert.NotEqual(t, s.JWTKey, s.MtuiModKey)

	_, err = e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "again", DNSName: "my-server"})
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "taken")
}

func TestServerPlacementAndPorts(t *testing.T) {
	e := setupServerCore(t)
	n1 := e.onlineNode(t, "n1", 3, 30000, 30009)
	n2 := e.onlineNode(t, "n2", 10, 31000, 31001) // two ports only

	create := func(name, nodeID string) (*types.Server, error) {
		return e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: name, DNSName: name, NodeID: nodeID})
	}

	// auto placement alternates towards the emptier node
	rev1 := e.revision(t, n1.ID)
	a, err := create("a", "")
	require.NoError(t, err)
	b, err := create("b", "")
	require.NoError(t, err)
	assert.NotEqual(t, a.NodeID, b.NodeID)

	// explicit placement, lowest free port
	c1, err := create("c1", n1.ID)
	require.NoError(t, err)
	c2, err := create("c2", n2.ID)
	require.NoError(t, err)
	assert.Equal(t, 31001, c2.Port)
	assert.Greater(t, e.revision(t, n1.ID), rev1)

	// n2 is out of ports, n1 has one slot left (max 3)
	_, err = create("full", n2.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity)
	d, err := create("d", "")
	require.NoError(t, err)
	assert.Equal(t, n1.ID, d.NodeID)
	_, err = create("none", "")
	assert.ErrorIs(t, err, core.ErrNoCapacity)

	// a freed port is reused once the agent confirms the removal
	victim := c1
	if a.NodeID == n1.ID {
		victim = a
	}
	_, err = e.c.DeleteServer(victim, false, e.user.ID)
	require.NoError(t, err)
	require.NoError(t, e.c.ApplyStatus(n1, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{{ID: victim.ID, State: agentapi.ServerRemoved}}}))
	again, err := create("again", n1.ID)
	require.NoError(t, err)
	assert.Equal(t, victim.Port, again.Port)

	choices, err := e.c.NodeChoices()
	require.NoError(t, err)
	assert.Empty(t, choices, "both nodes are full")
}

func TestServerLifecycleWithAgent(t *testing.T) {
	e := setupServerCore(t)
	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "World", DNSName: "world", NodeID: n.ID})
	require.NoError(t, err)

	ds, err := e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Equal(t, e.revision(t, n.ID), ds.Revision)
	require.Len(t, ds.Servers, 1)
	assert.Equal(t, agentapi.DesiredServer{
		ID: s.ID, FQDN: "world.luanti.example", Port: 30000, EngineVersion: "5.12.0", UIVersion: "1.80",
		JWTKey: s.JWTKey, MtuiModKey: s.MtuiModKey, Admin: "alice", State: agentapi.ServerPresent,
	}, ds.Servers[0])

	// status: SETUP, then RUNNING with container details
	require.NoError(t, e.c.ApplyStatus(n, &agentapi.StatusReport{RevisionApplied: ds.Revision, Servers: []agentapi.ServerStatus{
		{ID: s.ID, State: agentapi.ServerSetup, Message: "install a game in mtui", UI: &agentapi.ContainerState{State: "running", Image: "mtui:1.80"}},
		{ID: "someone-elses", State: agentapi.ServerRunning},
	}}))
	got, err := e.repos.ServerRepo.GetByID(s.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ServerStateSetup, got.State)
	assert.Equal(t, "install a game in mtui", got.StatusMessage)
	assert.Equal(t, "running", got.UIState)
	node, err := e.repos.NodeRepo.GetByID(n.ID)
	require.NoError(t, err)
	assert.Equal(t, ds.Revision, node.RevisionApplied)

	require.NoError(t, e.c.ApplyStatus(n, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{
		{ID: s.ID, State: agentapi.ServerRunning, Engine: &agentapi.ContainerState{State: "running", Restarts: 2, Image: "luanti:5.12.0"}},
	}}))
	got, err = e.repos.ServerRepo.GetByID(s.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ServerStateRunning, got.State)
	assert.Equal(t, 2, got.EngineRestarts)
	assert.Empty(t, got.StatusMessage)

	// version change bumps the revision; the owner may, others may not see it
	_, err = e.c.GetServerFor(s.ID, &types.Claims{UserID: "stranger"})
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.c.GetServerFor(s.ID, &types.Claims{UserID: e.admin.ID})
	assert.NoError(t, err, "admins see every server")
	rev := e.revision(t, n.ID)
	got, err = e.c.UpdateServer(got, &core.ServerUpdate{Name: "World 2", EngineVersion: "5.13.0", UIVersion: "1.80"}, e.user.ID)
	require.NoError(t, err)
	assert.Equal(t, "5.13.0", got.EngineVersion)
	assert.Equal(t, rev+1, e.revision(t, n.ID))
	_, err = e.c.UpdateServer(got, &core.ServerUpdate{Name: "World 3", EngineVersion: "5.13.0", UIVersion: "1.80"}, e.user.ID)
	require.NoError(t, err)
	assert.Equal(t, rev+1, e.revision(t, n.ID), "a rename does not concern the agent")

	// delete: ABSENT with purge, status reports no longer change the state
	got, err = e.c.DeleteServer(got, true, e.user.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ServerStateRemoving, got.State)
	_, err = e.c.UpdateServer(got, &core.ServerUpdate{Name: "x", EngineVersion: "1", UIVersion: "1"}, e.user.ID)
	assert.ErrorIs(t, err, core.ErrServerRemoving)
	ds, err = e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Equal(t, agentapi.ServerAbsent, ds.Servers[0].State)
	assert.True(t, ds.Servers[0].PurgeData)

	require.NoError(t, e.c.ApplyStatus(n, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{{ID: s.ID, State: agentapi.ServerRunning}}}))
	got, err = e.repos.ServerRepo.GetByID(s.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ServerStateRemoving, got.State)

	require.NoError(t, e.c.ApplyStatus(n, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{{ID: s.ID, State: agentapi.ServerRemoved}}}))
	got, err = e.repos.ServerRepo.GetByID(s.ID)
	require.NoError(t, err)
	assert.Nil(t, got, "row deleted after the agent confirmed")
}

func TestServerAddress(t *testing.T) {
	s := &types.Server{DNSName: "world", Port: 30001}
	n := &types.Node{IPv4: "203.0.113.1", IPv6: "2001:db8::1"}

	c := core.New(nil, &types.Config{ServerDomainSuffix: ".luanti.example"})
	a := c.ServerAddress(s, n, nil)
	assert.Equal(t, "world.luanti.example:30001", a.GameAddress)
	assert.Equal(t, "http://world.luanti.example:30001/", a.UIURL)

	c = core.New(nil, &types.Config{})
	assert.Equal(t, "203.0.113.1:30001", c.ServerAddress(s, n, nil).GameAddress)
	assert.Equal(t, "http://[2001:db8::1]:30001/", c.ServerAddress(s, &types.Node{IPv6: "2001:db8::1"}, nil).UIURL)
	assert.Empty(t, c.ServerAddress(s, &types.Node{}, nil).GameAddress, "address unknown until the agent registers")
}

func TestReconcileDNS(t *testing.T) {
	e := setupServerCore(t)
	mem := &dns.Memory{}
	e.c.SetDNSProvider(mem)
	ctx := context.Background()

	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	require.NoError(t, e.repos.NodeRepo.UpdateColumns(n.ID, map[string]any{"ipv6": "2001:db8::1"}))
	e.onlineNode(t, "n2", 5, 30000, 30009)
	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "w", DNSName: "world", NodeID: n.ID})
	require.NoError(t, err)
	// a stale record from before a restart
	require.NoError(t, mem.Ensure(ctx, dns.Record{Name: "gone.luanti.example", Type: dns.TypeCNAME, Value: "n1.node.luanti.example"}))

	require.NoError(t, e.c.ReconcileDNS(ctx))
	records, err := mem.List(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []dns.Record{
		{Name: "n1.node.luanti.example", Type: dns.TypeA, Value: "203.0.113.1"},
		{Name: "n1.node.luanti.example", Type: dns.TypeAAAA, Value: "2001:db8::1"},
		{Name: "n2.node.luanti.example", Type: dns.TypeA, Value: "203.0.113.1"},
		{Name: "world.luanti.example", Type: dns.TypeCNAME, Value: "n1.node.luanti.example"},
	}, records)

	// removing the server removes its record right away
	_, err = e.c.DeleteServer(s, false, e.user.ID)
	require.NoError(t, err)
	require.NoError(t, e.c.ReconcileDNS(ctx))
	records, err = mem.List(ctx)
	require.NoError(t, err)
	assert.Len(t, records, 3)

	// without a domain suffix nothing is touched
	e.cfg.ServerDomainSuffix = ""
	require.NoError(t, mem.Ensure(ctx, dns.Record{Name: "x.y", Type: dns.TypeA, Value: "1.1.1.1"}))
	require.NoError(t, e.c.ReconcileDNS(ctx))
	records, err = mem.List(ctx)
	require.NoError(t, err)
	assert.Len(t, records, 4)
}
