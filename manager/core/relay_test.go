package core_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/dns"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

var (
	fpRelay = strings.Repeat("ab", 32)
	fpNode  = strings.Repeat("cd", 32)
)

func relaySettings(name string) *core.RelaySettings {
	return &core.RelaySettings{
		Name: name, PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400,
		HTTPEnabled: true, ACMEEmail: "admin@example.org",
	}
}

// onlineRelay creates a registered relay.
func (e *serverEnv) onlineRelay(t *testing.T, name string, portStart, portEnd int) *types.Relay {
	s := relaySettings(name)
	s.PortRangeStart, s.PortRangeEnd = portStart, portEnd
	r, token, err := e.c.CreateRelay(s, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.RegisterRelay(&agentapi.RelayRegisterRequest{
		RelayID: r.ID, RegistrationToken: token, RelayVersion: "1.0", PublicIPv4: "198.51.100.7", TunnelCertFingerprint: fpRelay,
	}, "")
	require.NoError(t, err)
	r, err = e.repos.RelayRepo.GetByID(r.ID)
	require.NoError(t, err)
	return r
}

func (e *serverEnv) relayRevision(t *testing.T, id string) int64 {
	r, err := e.repos.RelayRepo.GetByID(id)
	require.NoError(t, err)
	return r.DesiredRevision
}

func TestCreateRelayValidation(t *testing.T) {
	e := setupServerCore(t)

	for _, s := range []*core.RelaySettings{
		{Name: "Upper", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400},
		{Name: "ok", PortRangeStart: 80, PortRangeEnd: 90, TunnelPort: 7400},
		{Name: "ok", PortRangeStart: 40010, PortRangeEnd: 40000, TunnelPort: 7400},
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 80},
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 40005},                   // inside the range
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, HTTPEnabled: true}, // no acme email
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ACMEEmail: "not an email"},
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ACMEEmail: "a@b\"\n  evil: yes"},
	} {
		_, _, err := e.c.CreateRelay(s, e.admin.ID)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", s)
	}

	r, token, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateCreated, r.State)
	assert.Len(t, token, 64)
	assert.NotContains(t, r.RegistrationTokenHash, token)

	_, _, err = e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "duplicate name")
}

func TestRelayCompose(t *testing.T) {
	e := setupServerCore(t)
	e.cfg.RelayImage = "ghcr.io/x/relay:1"
	r, token, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)

	out, err := e.c.RelayCompose(r, token, "admin@example.org")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Image       string            `yaml:"image"`
			NetworkMode string            `yaml:"network_mode"`
			Environment map[string]string `yaml:"environment"`
			Command     []string          `yaml:"command"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &doc), out)
	relay := doc.Services["relay"]
	assert.Equal(t, "ghcr.io/x/relay:1", relay.Image)
	assert.Equal(t, "host", relay.NetworkMode)
	assert.Equal(t, map[string]string{
		"MANAGER_URL": "https://hosting.example", "RELAY_ID": r.ID, "RELAY_TOKEN": token, "TUNNEL_PORT": "7400",
	}, relay.Environment)
	traefik := doc.Services["traefik"]
	assert.Equal(t, "host", traefik.NetworkMode)
	assert.Contains(t, traefik.Command, "--certificatesresolvers.le.acme.email=admin@example.org")
	assert.Contains(t, traefik.Command, "--providers.http.endpoint=http://127.0.0.1:7481/traefik/config")

	// the manager's default email, and a hostile one is not accepted at all
	_, err = e.c.RelayCompose(r, token, "")
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	e.cfg.ACMEEmail = "default@example.org"
	out, err = e.c.RelayCompose(r, token, "")
	require.NoError(t, err)
	assert.Contains(t, out, "acme.email=default@example.org")

	// without HTTP there is no traefik
	r.HTTPEnabled = false
	out, err = e.c.RelayCompose(r, token, "")
	require.NoError(t, err)
	doc.Services = nil
	require.NoError(t, yaml.Unmarshal([]byte(out), &doc))
	assert.Contains(t, doc.Services, "relay")
	assert.NotContains(t, doc.Services, "traefik")
}

func TestRelayRegistrationAndHeartbeat(t *testing.T) {
	e := setupServerCore(t)
	r, token, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)
	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	_, err = e.c.AssignNodeRelay(n.ID, r.ID, e.admin.ID)
	require.NoError(t, err)

	req := &agentapi.RelayRegisterRequest{RelayID: r.ID, RegistrationToken: "wrong", RelayVersion: "1.0", TunnelCertFingerprint: fpRelay}
	_, err = e.c.RegisterRelay(req, "198.51.100.7")
	assert.ErrorIs(t, err, core.ErrRelayUnauthorized)

	req.RegistrationToken = token
	req.TunnelCertFingerprint = ""
	_, err = e.c.RegisterRelay(req, "198.51.100.7")
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "the fingerprint is required")
	req.TunnelCertFingerprint = "not-hex"
	_, err = e.c.RegisterRelay(req, "198.51.100.7")
	assert.ErrorAs(t, err, &ve)

	// before the relay registered, the agent gets no relay block
	ds, err := e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Nil(t, ds.Relay)
	nodeRev := ds.Revision

	req.TunnelCertFingerprint = strings.ToUpper(fpRelay) // accepted, stored lowercase
	secret, err := e.c.RegisterRelay(req, "198.51.100.7")
	require.NoError(t, err)
	stored, err := e.repos.RelayRepo.GetByID(r.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateOnline, stored.State)
	assert.Equal(t, "198.51.100.7", stored.PublicIPv4, "falls back to the request address")
	assert.Equal(t, fpRelay, stored.TunnelCertFingerprint)
	assert.Empty(t, stored.RegistrationTokenHash)

	_, err = e.c.RegisterRelay(req, "198.51.100.7")
	assert.ErrorIs(t, err, core.ErrRelayUnauthorized, "the registration token works once")

	// the agent behind it now learns the relay's endpoint and certificate
	ds, err = e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Greater(t, ds.Revision, nodeRev)
	assert.Equal(t, &agentapi.DesiredRelay{Endpoint: "relay-1.relay.luanti.example:7400", CertFingerprint: fpRelay}, ds.Relay)
	e.cfg.ServerDomainSuffix = ""
	ds, err = e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Equal(t, "198.51.100.7:7400", ds.Relay.Endpoint, "the address without a domain")
	e.cfg.ServerDomainSuffix = ".luanti.example"

	// authentication: separate credentials, never the node's
	_, err = e.c.AuthenticateRelay(r.ID, "wrong")
	assert.ErrorIs(t, err, core.ErrRelayUnauthorized)
	_, err = e.c.AuthenticateRelay(n.ID, secret)
	assert.ErrorIs(t, err, core.ErrRelayUnauthorized)
	_, err = e.c.AuthenticateAgent(r.ID, secret)
	assert.ErrorIs(t, err, core.ErrAgentUnauthorized, "a relay secret is no agent secret")
	rl, err := e.c.AuthenticateRelay(r.ID, secret)
	require.NoError(t, err)

	// a heartbeat with the same data changes no revision, a new fingerprint does
	revs := func() (int64, int64) { return e.relayRevision(t, r.ID), e.revision(t, n.ID) }
	relayRev, nodeRev := revs()
	hb := &agentapi.RelayHeartbeatRequest{RelayVersion: "1.1", TunnelCertFingerprint: fpRelay}
	resp, err := e.c.RelayHeartbeat(rl, hb, "198.51.100.7")
	require.NoError(t, err)
	assert.Equal(t, relayRev, resp.DesiredRevision)
	rl, _ = e.repos.RelayRepo.GetByID(r.ID)
	assert.Equal(t, "1.1", rl.RelayVersion)
	assert.Equal(t, nodeRev, e.revision(t, n.ID))

	hb.TunnelCertFingerprint = strings.Repeat("ef", 32)
	resp, err = e.c.RelayHeartbeat(rl, hb, "198.51.100.7")
	require.NoError(t, err)
	assert.Equal(t, relayRev+1, resp.DesiredRevision)
	assert.Equal(t, nodeRev+1, e.revision(t, n.ID), "agents learn the new certificate")
	ds, err = e.c.DesiredState(n.ID)
	require.NoError(t, err)
	assert.Equal(t, hb.TunnelCertFingerprint, ds.Relay.CertFingerprint)

	hb.TunnelCertFingerprint = "zz"
	rl, _ = e.repos.RelayRepo.GetByID(r.ID)
	_, err = e.c.RelayHeartbeat(rl, hb, "198.51.100.7")
	assert.ErrorAs(t, err, &ve)

	// offline detection keeps the desired state
	require.NoError(t, e.c.MarkOfflineRelays(time.Now().Add(time.Hour)))
	rl, _ = e.repos.RelayRepo.GetByID(r.ID)
	assert.Equal(t, types.RelayStateOffline, rl.State)
	assert.Equal(t, relayRev+1, e.relayRevision(t, r.ID))
	_, err = e.c.RelayHeartbeat(rl, &agentapi.RelayHeartbeatRequest{TunnelCertFingerprint: strings.Repeat("ef", 32)}, "")
	assert.NoError(t, err)
	rl, _ = e.repos.RelayRepo.GetByID(r.ID)
	assert.Equal(t, types.RelayStateOnline, rl.State)

	// disabled relays are rejected
	_, err = e.c.SetRelayDisabled(r.ID, true, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.AuthenticateRelay(r.ID, secret)
	assert.ErrorIs(t, err, core.ErrRelayDisabled)
}

func TestNodeCertificateReachesRelay(t *testing.T) {
	e := setupServerCore(t)
	r := e.onlineRelay(t, "relay-1", 40000, 40009)
	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	direct := e.onlineNode(t, "direct", 5, 30000, 30009)

	// a direct node's fingerprint is stored but concerns no relay
	relayRev := e.relayRevision(t, r.ID)
	_, err := e.c.AgentHeartbeat(direct, &agentapi.HeartbeatRequest{TunnelCertFingerprint: fpNode}, "")
	require.NoError(t, err)
	assert.Equal(t, relayRev, e.relayRevision(t, r.ID))

	n, err = e.c.AssignNodeRelay(n.ID, r.ID, e.admin.ID)
	require.NoError(t, err)
	relayRev = e.relayRevision(t, r.ID)

	// first the relay sees the node without a certificate
	rds, err := e.c.RelayDesiredState(r.ID)
	require.NoError(t, err)
	assert.Equal(t, []agentapi.RelayNode{{NodeID: n.ID, CertFingerprint: ""}}, rds.Nodes)

	resp, err := e.c.AgentHeartbeat(n, &agentapi.HeartbeatRequest{TunnelCertFingerprint: fpNode}, "")
	require.NoError(t, err)
	assert.Equal(t, e.revision(t, n.ID), resp.DesiredRevision)
	assert.Equal(t, relayRev+1, e.relayRevision(t, r.ID))
	rds, err = e.c.RelayDesiredState(r.ID)
	require.NoError(t, err)
	assert.Equal(t, []agentapi.RelayNode{{NodeID: n.ID, CertFingerprint: fpNode}}, rds.Nodes)

	// the same fingerprint again changes nothing
	n, _ = e.repos.NodeRepo.GetByID(n.ID)
	_, err = e.c.AgentHeartbeat(n, &agentapi.HeartbeatRequest{TunnelCertFingerprint: fpNode}, "")
	require.NoError(t, err)
	assert.Equal(t, relayRev+1, e.relayRevision(t, r.ID))

	_, err = e.c.AgentHeartbeat(n, &agentapi.HeartbeatRequest{TunnelCertFingerprint: "nope"}, "")
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)

	// a disabled node is no longer accepted by the relay
	relayRev = e.relayRevision(t, r.ID)
	_, err = e.c.SetNodeDisabled(n.ID, true, e.admin.ID)
	require.NoError(t, err)
	assert.Greater(t, e.relayRevision(t, r.ID), relayRev)
	rds, err = e.c.RelayDesiredState(r.ID)
	require.NoError(t, err)
	assert.Empty(t, rds.Nodes)
}

func TestRelayPortsAndAssignment(t *testing.T) {
	e := setupServerCore(t)
	r1 := e.onlineRelay(t, "relay-1", 40000, 40002) // three ports
	r2 := e.onlineRelay(t, "relay-2", 41000, 41009)
	n1 := e.onlineNode(t, "n1", 10, 30000, 30009)
	n2 := e.onlineNode(t, "n2", 10, 30000, 30009) // same node ports as n1
	create := func(name, nodeID string) (*types.Server, error) {
		return e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: name, DNSName: name, NodeID: nodeID})
	}

	// servers made before the assignment get relay ports with it
	a, err := create("a", n1.ID)
	require.NoError(t, err)
	b, err := create("b", n1.ID)
	require.NoError(t, err)
	assert.Nil(t, a.RelayID)

	nodeRev, relayRev := e.revision(t, n1.ID), e.relayRevision(t, r1.ID)
	n1, err = e.c.AssignNodeRelay(n1.ID, r1.ID, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, &r1.ID, n1.RelayID)
	assert.Greater(t, e.revision(t, n1.ID), nodeRev)
	assert.Greater(t, e.relayRevision(t, r1.ID), relayRev)
	a, _ = e.repos.ServerRepo.GetByID(a.ID)
	b, _ = e.repos.ServerRepo.GetByID(b.ID)
	require.NotNil(t, a.RelayPort)
	require.NotNil(t, b.RelayPort)
	assert.Equal(t, 40000, *a.RelayPort)
	assert.Equal(t, 40001, *b.RelayPort)
	assert.Equal(t, &r1.ID, a.RelayID)

	// n2's servers share node ports with n1's, but relay ports are unique per relay
	c1, err := create("c1", n2.ID)
	require.NoError(t, err)
	assert.Equal(t, a.Port, c1.Port, "same node port on another node")
	_, err = e.c.AssignNodeRelay(n2.ID, r1.ID, e.admin.ID)
	require.NoError(t, err)
	c1, _ = e.repos.ServerRepo.GetByID(c1.ID)
	assert.Equal(t, 40002, *c1.RelayPort)

	// the relay is full now: creating a server there fails, auto placement skips the nodes
	_, err = create("full", n1.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity)
	n3 := e.onlineNode(t, "n3", 10, 30000, 30009)
	choices, err := e.c.NodeChoices()
	require.NoError(t, err)
	require.Len(t, choices, 1)
	assert.Equal(t, n3.ID, choices[0].ID)
	_, err = create("full-too", "")
	require.NoError(t, err, "placed on the direct node")
	_, err = e.c.AssignNodeRelay(n3.ID, r1.ID, e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity, "one server, no free relay port")
	n3, _ = e.repos.NodeRepo.GetByID(n3.ID)
	assert.Nil(t, n3.RelayID, "nothing changed")

	// the relay's desired state
	rds, err := e.c.RelayDesiredState(r1.ID)
	require.NoError(t, err)
	assert.Equal(t, 7400, rds.TunnelPort)
	assert.Len(t, rds.Nodes, 2)
	assert.ElementsMatch(t, []agentapi.UDPRoute{
		{ServerID: a.ID, PublicPort: 40000, NodeID: n1.ID, TargetPort: a.Port},
		{ServerID: b.ID, PublicPort: 40001, NodeID: n1.ID, TargetPort: b.Port},
		{ServerID: c1.ID, PublicPort: 40002, NodeID: n2.ID, TargetPort: c1.Port},
	}, rds.UDPRoutes)
	assert.ElementsMatch(t, []agentapi.HTTPRoute{
		{ServerID: a.ID, FQDN: "a.luanti.example", NodeID: n1.ID, TargetPort: a.Port},
		{ServerID: b.ID, FQDN: "b.luanti.example", NodeID: n1.ID, TargetPort: b.Port},
		{ServerID: c1.ID, FQDN: "c1.luanti.example", NodeID: n2.ID, TargetPort: c1.Port},
	}, rds.HTTPRoutes)

	// deleting a server announces the change to the relay and drops its route
	relayRev = e.relayRevision(t, r1.ID)
	_, err = e.c.DeleteServer(b, false, e.user.ID)
	require.NoError(t, err)
	assert.Greater(t, e.relayRevision(t, r1.ID), relayRev)
	rds, err = e.c.RelayDesiredState(r1.ID)
	require.NoError(t, err)
	assert.Len(t, rds.UDPRoutes, 2)
	assert.Len(t, rds.HTTPRoutes, 2)
	// ...but the port stays taken until the agent confirms
	_, err = create("later", n1.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity)
	n1, _ = e.repos.NodeRepo.GetByID(n1.ID)
	require.NoError(t, e.c.ApplyStatus(n1, &agentapi.StatusReport{Servers: []agentapi.ServerStatus{{ID: b.ID, State: agentapi.ServerRemoved}}}))
	later, err := create("later", n1.ID)
	require.NoError(t, err)
	assert.Equal(t, 40001, *later.RelayPort)

	// the relay port range cannot shrink below ports in use, nor swallow the tunnel
	s := relaySettings("relay-1")
	s.PortRangeEnd = 40001
	_, err = e.c.UpdateRelay(r1.ID, s, e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	s.PortRangeEnd = 40005
	updated, err := e.c.UpdateRelay(r1.ID, s, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, 40005, updated.PortRangeEnd)

	// moving to another relay and back to direct frees the old ports
	_, err = e.c.AssignNodeRelay(n1.ID, r2.ID, e.admin.ID)
	require.NoError(t, err)
	a, _ = e.repos.ServerRepo.GetByID(a.ID)
	assert.Equal(t, &r2.ID, a.RelayID)
	assert.Equal(t, 41000, *a.RelayPort)
	_, err = e.c.AssignNodeRelay(n1.ID, "", e.admin.ID)
	require.NoError(t, err)
	a, _ = e.repos.ServerRepo.GetByID(a.ID)
	assert.Nil(t, a.RelayID)
	assert.Nil(t, a.RelayPort)
	rds, err = e.c.RelayDesiredState(r2.ID)
	require.NoError(t, err)
	assert.Empty(t, rds.UDPRoutes)

	// unknown or disabled relays, unknown nodes
	_, err = e.c.AssignNodeRelay(n1.ID, "missing", e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.c.AssignNodeRelay("missing", r1.ID, e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.c.SetRelayDisabled(r2.ID, true, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.AssignNodeRelay(n1.ID, r2.ID, e.admin.ID)
	assert.ErrorAs(t, err, &ve)

	// a relay with nodes cannot be deleted
	assert.ErrorIs(t, e.c.DeleteRelay(r1.ID, e.admin.ID), core.ErrRelayHasNodes)
	require.NoError(t, e.c.DeleteRelay(r2.ID, e.admin.ID))
	assert.ErrorIs(t, e.c.DeleteRelay(r2.ID, e.admin.ID), core.ErrNotFound)
}

func TestRelayStatus(t *testing.T) {
	e := setupServerCore(t)
	r := e.onlineRelay(t, "relay-1", 40000, 40009)
	other := e.onlineRelay(t, "relay-2", 41000, 41009)
	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	foreign := e.onlineNode(t, "n2", 5, 30000, 30009)
	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "a", DNSName: "a", NodeID: n.ID})
	require.NoError(t, err)
	_, err = e.c.AssignNodeRelay(n.ID, r.ID, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.AssignNodeRelay(foreign.ID, other.ID, e.admin.ID)
	require.NoError(t, err)

	since := time.Now().Unix()
	require.NoError(t, e.c.ApplyRelayStatus(r, &agentapi.RelayStatusReport{
		RevisionApplied: 7,
		Nodes: []agentapi.TunnelState{
			{NodeID: n.ID, Connected: true, Since: since, RxBytes: 100, TxBytes: 200},
			{NodeID: foreign.ID, Connected: true, Since: since}, // another relay's node
		},
		Routes: []agentapi.RouteStatus{
			{ServerID: s.ID, State: "ERROR", Message: "port 40000 already in use"},
			{ServerID: "unknown", State: "OK"},
		},
	}))
	got, _ := e.repos.RelayRepo.GetByID(r.ID)
	assert.Equal(t, int64(7), got.RevisionApplied)
	gn, _ := e.repos.NodeRepo.GetByID(n.ID)
	assert.True(t, gn.TunnelConnected)
	assert.Equal(t, since, gn.TunnelSince)
	assert.Equal(t, int64(100), gn.TunnelRxBytes)
	assert.Equal(t, int64(200), gn.TunnelTxBytes)
	gf, _ := e.repos.NodeRepo.GetByID(foreign.ID)
	assert.False(t, gf.TunnelConnected, "reports about other relays' nodes are ignored")
	gs, _ := e.repos.ServerRepo.GetByID(s.ID)
	assert.Equal(t, types.RelayRouteError, gs.RelayState)
	assert.Equal(t, "port 40000 already in use", gs.RelayMessage)

	require.NoError(t, e.c.ApplyRelayStatus(r, &agentapi.RelayStatusReport{
		Nodes:  []agentapi.TunnelState{{NodeID: n.ID, Connected: false, Since: since}},
		Routes: []agentapi.RouteStatus{{ServerID: s.ID, State: "OK"}},
	}))
	gn, _ = e.repos.NodeRepo.GetByID(n.ID)
	assert.False(t, gn.TunnelConnected)
	assert.Zero(t, gn.TunnelSince)
	gs, _ = e.repos.ServerRepo.GetByID(s.ID)
	assert.Equal(t, types.RelayRouteOK, gs.RelayState)

	// unassigning clears the tunnel and route status
	_, err = e.c.AssignNodeRelay(n.ID, "", e.admin.ID)
	require.NoError(t, err)
	gs, _ = e.repos.ServerRepo.GetByID(s.ID)
	assert.Empty(t, gs.RelayState)
}

func TestRelayedServerAddressAndDNS(t *testing.T) {
	e := setupServerCore(t)
	mem := &dns.Memory{}
	e.c.SetDNSProvider(mem)
	ctx := context.Background()

	r := e.onlineRelay(t, "relay-1", 40000, 40009)
	require.NoError(t, e.repos.RelayRepo.UpdateColumns(r.ID, map[string]any{"public_ipv6": "2001:db8::7"}))
	r, _ = e.repos.RelayRepo.GetByID(r.ID)
	n := e.onlineNode(t, "n1", 5, 30000, 30009)
	direct := e.onlineNode(t, "n2", 5, 30000, 30009)
	_, err := e.c.AssignNodeRelay(n.ID, r.ID, e.admin.ID)
	require.NoError(t, err)
	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "w", DNSName: "world", NodeID: n.ID})
	require.NoError(t, err)
	ds, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "d", DNSName: "direct", NodeID: direct.ID})
	require.NoError(t, err)

	a := e.c.ServerAddress(s, n, r)
	assert.True(t, a.Relayed)
	assert.Equal(t, 40000, a.Port)
	assert.Equal(t, "world.luanti.example:40000", a.GameAddress)
	assert.Equal(t, "https://world.luanti.example/", a.UIURL)
	assert.False(t, e.c.ServerAddress(ds, direct, nil).Relayed)

	r.HTTPEnabled = false
	assert.Empty(t, e.c.ServerAddress(s, n, r).UIURL, "no mtui without HTTP routing")
	r.HTTPEnabled = true
	e.cfg.ServerDomainSuffix = ""
	a = e.c.ServerAddress(s, n, r)
	assert.Equal(t, "198.51.100.7:40000", a.GameAddress, "the relay's address, not the node's")
	assert.Empty(t, a.UIURL, "https needs a name")
	e.cfg.ServerDomainSuffix = ".luanti.example"

	// relayed servers resolve to the relay
	require.NoError(t, e.c.ReconcileDNS(ctx))
	records, err := mem.List(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []dns.Record{
		{Name: "n1.node.luanti.example", Type: dns.TypeA, Value: "203.0.113.1"},
		{Name: "n2.node.luanti.example", Type: dns.TypeA, Value: "203.0.113.1"},
		{Name: "relay-1.relay.luanti.example", Type: dns.TypeA, Value: "198.51.100.7"},
		{Name: "relay-1.relay.luanti.example", Type: dns.TypeAAAA, Value: "2001:db8::7"},
		{Name: "world.luanti.example", Type: dns.TypeCNAME, Value: "relay-1.relay.luanti.example"},
		{Name: "direct.luanti.example", Type: dns.TypeCNAME, Value: "n2.node.luanti.example"},
	}, records)

	// back to direct: the CNAME follows the node again
	_, err = e.c.AssignNodeRelay(n.ID, "", e.admin.ID)
	require.NoError(t, err)
	require.NoError(t, e.c.ReconcileDNS(ctx))
	records, err = mem.List(ctx)
	require.NoError(t, err)
	assert.Contains(t, records, dns.Record{Name: "world.luanti.example", Type: dns.TypeCNAME, Value: "n1.node.luanti.example"})
}

func TestRelayTokenRotation(t *testing.T) {
	e := setupServerCore(t)
	r := e.onlineRelay(t, "relay-1", 40000, 40009)

	// without an email the rotation is refused and changes nothing
	_, _, err := e.c.RotateRelayToken(r.ID, "", e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	got, err := e.repos.RelayRepo.GetByID(r.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateOnline, got.State)
	assert.NotEmpty(t, got.TokenHash, "the secret still works")

	rotated, token, err := e.c.RotateRelayToken(r.ID, "admin@example.org", e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateCreated, rotated.State)
	assert.Empty(t, rotated.TokenHash, "the old secret is gone")
	_, err = e.c.RegisterRelay(&agentapi.RelayRegisterRequest{
		RelayID: r.ID, RegistrationToken: token, TunnelCertFingerprint: fpRelay,
	}, "198.51.100.8")
	require.NoError(t, err)
	_, _, err = e.c.RotateRelayToken("missing", "", e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)

}
