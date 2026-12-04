package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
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
		ComposeOptions: core.ComposeOptions{ACMEEmail: "admin@example.org"},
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
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40500, TunnelPort: 7400, ComposeOptions: core.ComposeOptions{ACMEEmail: "admin@example.org"}}, // 501 ports
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 80},
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 40005}, // inside the range
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400},  // no acme email
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ComposeOptions: core.ComposeOptions{ACMEEmail: "not an email"}},
		{Name: "ok", PortRangeStart: 40000, PortRangeEnd: 40009, TunnelPort: 7400, ComposeOptions: core.ComposeOptions{ACMEEmail: "a@b\"\n  evil: yes"}},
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

	// 500 ports are fine on create
	s := relaySettings("relay-500")
	s.PortRangeStart, s.PortRangeEnd = 41000, 41499
	_, _, err = e.c.CreateRelay(s, e.admin.ID)
	require.NoError(t, err)

	_, _, err = e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve, "duplicate name")
}

func TestRelayCompose(t *testing.T) {
	e := setupServerCore(t)
	e.cfg.RelayImage = "ghcr.io/x/relay:1"
	r, token, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)

	out, err := e.c.RelayCompose(r, token, core.ComposeOptions{ACMEEmail: "admin@example.org"})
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
	_, err = e.c.RelayCompose(r, token, core.ComposeOptions{})
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	e.cfg.ACMEEmail = "default@example.org"
	out, err = e.c.RelayCompose(r, token, core.ComposeOptions{})
	require.NoError(t, err)
	assert.Contains(t, out, "acme.email=default@example.org")
}

func TestRelayComposeExternalTraefik(t *testing.T) {
	e := setupServerCore(t)
	// no ACME email anywhere: the existing Traefik has its own resolver
	s := relaySettings("relay-1")
	s.ComposeOptions = core.ComposeOptions{ExternalTraefik: true, TraefikDynamicDir: "/etc/traefik/dynamic/"}
	r, token, err := e.c.CreateRelay(s, e.admin.ID)
	require.NoError(t, err)

	type service struct {
		Volumes     []string          `yaml:"volumes"`
		Environment map[string]string `yaml:"environment"`
	}
	parse := func(opts core.ComposeOptions) map[string]service {
		out, err := e.c.RelayCompose(r, token, opts)
		require.NoError(t, err)
		var doc struct {
			Services map[string]service `yaml:"services"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(out), &doc), out)
		return doc.Services
	}

	// Traefik on the host network reaches the relay on loopback
	services := parse(s.ComposeOptions)
	assert.NotContains(t, services, "traefik")
	assert.Contains(t, services, "updater")
	relay := services["relay"]
	assert.Equal(t, []string{"/data/relay:/data/relay", "/etc/traefik/dynamic:/traefik-dynamic"}, relay.Volumes)
	assert.Equal(t, map[string]string{
		"MANAGER_URL": "https://hosting.example", "RELAY_ID": r.ID, "RELAY_TOKEN": token, "TUNNEL_PORT": "7400",
		"TRAEFIK_FILE":         "/traefik-dynamic/luanti-relay-relay-1.yml",
		"TRAEFIK_ENTRYPOINT":   "websecure",
		"TRAEFIK_CERTRESOLVER": "",
	}, relay.Environment)

	// on a docker bridge network, through the docker0 gateway
	relay = parse(core.ComposeOptions{
		ExternalTraefik: true, TraefikDynamicDir: "/srv/traefik/conf.d", TraefikEntrypoint: "https",
		TraefikCertResolver: "letsencrypt", TraefikNetwork: core.TraefikNetworkBridge,
	})["relay"]
	assert.Equal(t, "https", relay.Environment["TRAEFIK_ENTRYPOINT"])
	assert.Equal(t, "letsencrypt", relay.Environment["TRAEFIK_CERTRESOLVER"])
	assert.Equal(t, "172.17.0.1:7480", relay.Environment["HTTP_LISTEN"])
	assert.Equal(t, "http://host.docker.internal:7480", relay.Environment["TRAEFIK_BACKEND_URL"])

	for _, opts := range []core.ComposeOptions{
		{ExternalTraefik: true},
		{ExternalTraefik: true, TraefikDynamicDir: "relative/dir"},
		{ExternalTraefik: true, TraefikDynamicDir: "/etc/../root"},
		{ExternalTraefik: true, TraefikDynamicDir: "/etc/traefik:/x"},
		{ExternalTraefik: true, TraefikDynamicDir: "/d", TraefikEntrypoint: "a`b"},
		{ExternalTraefik: true, TraefikDynamicDir: "/d", TraefikCertResolver: "le\n"},
		{ExternalTraefik: true, TraefikDynamicDir: "/d", TraefikNetwork: "overlay"},
		{ExternalTraefik: true, TraefikDynamicDir: "/d", TraefikNetwork: core.TraefikNetworkDocker},
		{ExternalTraefik: true, TraefikDynamicDir: "/d", ACMEEmail: "not an email"},
	} {
		_, err := e.c.RelayCompose(r, token, opts)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", opts)
	}

	// a rotation needs no email either
	_, _, err = e.c.RotateRelayToken(r.ID, core.ComposeOptions{ExternalTraefik: true, TraefikDynamicDir: "/d"}, e.admin.ID)
	require.NoError(t, err)
}

func TestRelayComposeDockerNetwork(t *testing.T) {
	e := setupServerCore(t)
	s := relaySettings("relay-1") // ports 40000-40009, tunnel 7400
	s.ComposeOptions = core.ComposeOptions{
		ExternalTraefik: true, TraefikDynamicDir: "/etc/traefik/dynamic",
		TraefikNetwork: core.TraefikNetworkDocker, TraefikDockerNetwork: "proxy",
	}
	r, token, err := e.c.CreateRelay(s, e.admin.ID)
	require.NoError(t, err)

	type service struct {
		NetworkMode string `yaml:"network_mode"`
		Networks    map[string]struct {
			Aliases []string `yaml:"aliases"`
		} `yaml:"networks"`
		Ports       []string          `yaml:"ports"`
		Environment map[string]string `yaml:"environment"`
	}
	var doc struct {
		Services map[string]service `yaml:"services"`
		Networks map[string]struct {
			External bool   `yaml:"external"`
			Name     string `yaml:"name"`
		} `yaml:"networks"`
	}
	parse := func(opts core.ComposeOptions) {
		out, err := e.c.RelayCompose(r, token, opts)
		require.NoError(t, err)
		doc.Services, doc.Networks = nil, nil
		require.NoError(t, yaml.Unmarshal([]byte(out), &doc), out)
	}

	// the whole port range by default
	parse(s.ComposeOptions)
	assert.NotContains(t, doc.Services, "traefik")
	relay := doc.Services["relay"]
	assert.Empty(t, relay.NetworkMode)
	assert.Equal(t, []string{"luanti-relay-relay-1"}, relay.Networks["traefik"].Aliases)
	assert.Equal(t, []string{"7400:7400/tcp", "7400:7400/udp", "40000-40009:40000-40009/udp"}, relay.Ports)
	assert.True(t, doc.Networks["traefik"].External)
	assert.Equal(t, "proxy", doc.Networks["traefik"].Name)
	assert.Equal(t, map[string]string{
		"MANAGER_URL": "https://hosting.example", "RELAY_ID": r.ID, "RELAY_TOKEN": token, "TUNNEL_PORT": "7400",
		"TRAEFIK_FILE":          "/traefik-dynamic/luanti-relay-relay-1.yml",
		"TRAEFIK_ENTRYPOINT":    "websecure",
		"TRAEFIK_CERTRESOLVER":  "",
		"HTTP_LISTEN":           ":7480",
		"TRAEFIK_BACKEND_URL":   "http://luanti-relay-relay-1:7480",
		"PUBLISHED_UDP_PORTS":   "40000-40009",
		"PUBLISHED_TUNNEL_PORT": "7400",
	}, relay.Environment)
	assert.Equal(t, "none", doc.Services["updater"].NetworkMode)

	// a list, merged into ranges
	opts := s.ComposeOptions
	opts.PublishedUDPPorts = "40005, 40000-40001,40002,40009"
	parse(opts)
	relay = doc.Services["relay"]
	assert.Equal(t, []string{"7400:7400/tcp", "7400:7400/udp", "40000-40002:40000-40002/udp",
		"40005:40005/udp", "40009:40009/udp"}, relay.Ports)
	assert.Equal(t, "40000-40002,40005,40009", relay.Environment["PUBLISHED_UDP_PORTS"])

	for _, bad := range []core.ComposeOptions{
		{TraefikDockerNetwork: ""},
		{TraefikDockerNetwork: "-proxy"},
		{TraefikDockerNetwork: "proxy\n  evil: yes"},
		{TraefikDockerNetwork: "proxy", PublishedUDPPorts: "39999"},
		{TraefikDockerNetwork: "proxy", PublishedUDPPorts: "40000-40010"},
		{TraefikDockerNetwork: "proxy", PublishedUDPPorts: "40000:40001"},
		{TraefikDockerNetwork: "proxy", PublishedUDPPorts: " , "},
	} {
		bad.ExternalTraefik, bad.TraefikDynamicDir, bad.TraefikNetwork = true, "/d", core.TraefikNetworkDocker
		_, err := e.c.RelayCompose(r, token, bad)
		var ve *core.ValidationError
		assert.ErrorAs(t, err, &ve, "%+v", bad)
	}

	// the whole range by default, up to the 500 ports a range may have
	wide := relaySettings("relay-2")
	wide.PortRangeStart, wide.PortRangeEnd = 30000, 30499
	wide.ComposeOptions = s.ComposeOptions
	r2, token2, err := e.c.CreateRelay(wide, e.admin.ID)
	require.NoError(t, err)
	out, err := e.c.RelayCompose(r2, token2, wide.ComposeOptions)
	require.NoError(t, err)
	assert.Contains(t, out, `"30000-30499:30000-30499/udp"`)

	// a relay from before the cap, with a wider range, publishes at most 500 ports
	require.NoError(t, e.repos.RelayRepo.UpdateColumns(r2.ID, map[string]any{"port_range_end": 30999}))
	r2.PortRangeEnd = 30999
	_, err = e.c.RelayCompose(r2, token2, wide.ComposeOptions)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	wide.PublishedUDPPorts = "30500-30999"
	out, err = e.c.RelayCompose(r2, token2, wide.ComposeOptions)
	require.NoError(t, err)
	assert.Contains(t, out, `"30500-30999:30500-30999/udp"`)
	wide.PublishedUDPPorts = "30499-30999"
	_, err = e.c.RelayCompose(r2, token2, wide.ComposeOptions)
	assert.ErrorAs(t, err, &ve)

	// rotation checks against the stored range
	_, _, err = e.c.RotateRelayToken(r.ID, core.ComposeOptions{ExternalTraefik: true, TraefikDynamicDir: "/d",
		TraefikNetwork: core.TraefikNetworkDocker, TraefikDockerNetwork: "proxy", PublishedUDPPorts: "40010"}, e.admin.ID)
	assert.ErrorAs(t, err, &ve)
}

func TestUpdateRelayPortCap(t *testing.T) {
	e := setupServerCore(t)
	r, _, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)
	update := func(start, end int) error {
		s := relaySettings("relay-1")
		s.PortRangeStart, s.PortRangeEnd = start, end
		_, err := e.c.UpdateRelay(r.ID, s, e.admin.ID)
		return err
	}
	var ve *core.ValidationError
	require.NoError(t, update(40000, 40499))
	assert.ErrorAs(t, update(40000, 40500), &ve)

	// a relay from before the cap keeps its wider range and may shrink it
	require.NoError(t, e.repos.RelayRepo.UpdateColumns(r.ID, map[string]any{"port_range_start": 30000, "port_range_end": 30999}))
	require.NoError(t, update(30000, 30999))
	require.NoError(t, update(30000, 30899))
	assert.ErrorAs(t, update(30000, 30950), &ve, "grows")
	assert.ErrorAs(t, update(29999, 30800), &ve, "moves")
	require.NoError(t, update(30000, 30499))
	assert.ErrorAs(t, update(30000, 30501), &ve, "back above the cap")
}

func TestRelayRegistrationAndHeartbeat(t *testing.T) {
	e := setupServerCore(t)
	r, token, err := e.c.CreateRelay(relaySettings("relay-1"), e.admin.ID)
	require.NoError(t, err)
	n := e.onlineNodeBehind(t, "n1", 5, r)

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
	assert.Equal(t, &agentapi.DesiredRelay{Endpoint: "198.51.100.7:7400", CertFingerprint: fpRelay}, ds.Relay, "the address over the DNS name")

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
	n := e.onlineNodeBehind(t, "n1", 5, r)
	elsewhere := e.onlineNode(t, "elsewhere", 5, 41000, 41009)

	// another relay's node concerns only that relay
	relayRev := e.relayRevision(t, r.ID)
	_, err := e.c.AgentHeartbeat(elsewhere, &agentapi.HeartbeatRequest{TunnelCertFingerprint: fpNode}, "")
	require.NoError(t, err)
	assert.Equal(t, relayRev, e.relayRevision(t, r.ID))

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
	n1 := e.onlineNodeBehind(t, "n1", 10, r1)
	n2 := e.onlineNodeBehind(t, "n2", 10, r1)
	create := func(name, nodeID string) (*types.Server, error) {
		return e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: name, DNSName: name, NodeID: nodeID})
	}

	// a server's port is the lowest free one on its node's relay, across all its nodes
	nodeRev, relayRev := e.revision(t, n1.ID), e.relayRevision(t, r1.ID)
	a, err := create("a", n1.ID)
	require.NoError(t, err)
	assert.Equal(t, r1.ID, a.RelayID)
	assert.Equal(t, 40000, a.Port)
	assert.Greater(t, e.revision(t, n1.ID), nodeRev)
	assert.Greater(t, e.relayRevision(t, r1.ID), relayRev)
	b, err := create("b", n1.ID)
	require.NoError(t, err)
	assert.Equal(t, 40001, b.Port)
	c1, err := create("c1", n2.ID)
	require.NoError(t, err)
	assert.Equal(t, 40002, c1.Port)

	// the relay is full now: creating a server there fails, auto placement skips its nodes
	_, err = create("full", n1.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity)
	n3 := e.onlineNodeBehind(t, "n3", 10, r2)
	choices, err := e.c.NodeChoices()
	require.NoError(t, err)
	require.Len(t, choices, 1)
	assert.Equal(t, n3.ID, choices[0].ID)
	other, err := create("other", "")
	require.NoError(t, err, "placed behind the other relay")
	assert.Equal(t, 41000, other.Port)
	_, err = e.c.AssignNodeRelay(n3.ID, r1.ID, e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNoCapacity, "one server, no free port on relay-1")
	n3, _ = e.repos.NodeRepo.GetByID(n3.ID)
	assert.Equal(t, r2.ID, n3.RelayID, "nothing changed")

	// the relay's desired state
	rds, err := e.c.RelayDesiredState(r1.ID)
	require.NoError(t, err)
	assert.Equal(t, 7400, rds.TunnelPort)
	assert.Len(t, rds.Nodes, 2)
	assert.ElementsMatch(t, []agentapi.UDPRoute{
		{ServerID: a.ID, PublicPort: 40000, NodeID: n1.ID},
		{ServerID: b.ID, PublicPort: 40001, NodeID: n1.ID},
		{ServerID: c1.ID, PublicPort: 40002, NodeID: n2.ID},
	}, rds.UDPRoutes)
	assert.ElementsMatch(t, []agentapi.HTTPRoute{
		{ServerID: a.ID, FQDN: "a.luanti.example", NodeID: n1.ID},
		{ServerID: b.ID, FQDN: "b.luanti.example", NodeID: n1.ID},
		{ServerID: c1.ID, FQDN: "c1.luanti.example", NodeID: n2.ID},
	}, rds.HTTPRoutes)
	e.cfg.ServerDomainSuffix = ""
	rds, err = e.c.RelayDesiredState(r1.ID)
	require.NoError(t, err)
	assert.Len(t, rds.UDPRoutes, 3)
	assert.Empty(t, rds.HTTPRoutes, "routing by Host needs a name")
	e.cfg.ServerDomainSuffix = ".luanti.example"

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
	assert.Equal(t, 40001, later.Port)

	// the port range cannot shrink below ports in use, nor swallow the tunnel
	s := relaySettings("relay-1")
	s.PortRangeEnd = 40001
	_, err = e.c.UpdateRelay(r1.ID, s, e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	s.PortRangeEnd = 40005
	updated, err := e.c.UpdateRelay(r1.ID, s, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, 40005, updated.PortRangeEnd)

	// moving a node to another relay gives its servers new ports there and
	// frees the old ones; the engines restart on them
	nodeRev, relayRev = e.revision(t, n1.ID), e.relayRevision(t, r1.ID)
	relay2Rev := e.relayRevision(t, r2.ID)
	n1, err = e.c.AssignNodeRelay(n1.ID, r2.ID, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, r2.ID, n1.RelayID)
	assert.Greater(t, e.revision(t, n1.ID), nodeRev)
	assert.Greater(t, e.relayRevision(t, r1.ID), relayRev)
	assert.Greater(t, e.relayRevision(t, r2.ID), relay2Rev)
	a, _ = e.repos.ServerRepo.GetByID(a.ID)
	later, _ = e.repos.ServerRepo.GetByID(later.ID)
	assert.Equal(t, r2.ID, a.RelayID)
	assert.ElementsMatch(t, []int{41001, 41002}, []int{a.Port, later.Port})
	ds, err := e.c.DesiredState(n1.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []int{41001, 41002}, []int{ds.Servers[0].Port, ds.Servers[1].Port}, "the agent learns the new ports")
	rds, err = e.c.RelayDesiredState(r1.ID)
	require.NoError(t, err)
	assert.Equal(t, []agentapi.UDPRoute{{ServerID: c1.ID, PublicPort: 40002, NodeID: n2.ID}}, rds.UDPRoutes)

	// there is no going back to direct access
	_, err = e.c.AssignNodeRelay(n1.ID, "", e.admin.ID)
	assert.ErrorAs(t, err, &ve)

	// unknown or disabled relays, unknown nodes
	_, err = e.c.AssignNodeRelay(n1.ID, "missing", e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.c.AssignNodeRelay("missing", r1.ID, e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.c.SetRelayDisabled(r1.ID, true, e.admin.ID)
	require.NoError(t, err)
	_, err = e.c.AssignNodeRelay(n1.ID, r1.ID, e.admin.ID)
	assert.ErrorAs(t, err, &ve)

	// a relay with nodes cannot be deleted
	assert.ErrorIs(t, e.c.DeleteRelay(r2.ID, e.admin.ID), core.ErrRelayHasNodes)
	empty := e.onlineRelay(t, "relay-3", 42000, 42009)
	require.NoError(t, e.c.DeleteRelay(empty.ID, e.admin.ID))
	assert.ErrorIs(t, e.c.DeleteRelay(empty.ID, e.admin.ID), core.ErrNotFound)
}

func TestRelayStatus(t *testing.T) {
	e := setupServerCore(t)
	r := e.onlineRelay(t, "relay-1", 40000, 40009)
	other := e.onlineRelay(t, "relay-2", 41000, 41009)
	n := e.onlineNodeBehind(t, "n1", 5, r)
	foreign := e.onlineNodeBehind(t, "n2", 5, other)
	s, err := e.c.CreateServer(e.user.ID, e.user.Name, &core.ServerCreate{Name: "a", DNSName: "a", NodeID: n.ID})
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

	// moving to another relay clears the tunnel and route status
	require.NoError(t, e.c.ApplyRelayStatus(r, &agentapi.RelayStatusReport{
		Nodes: []agentapi.TunnelState{{NodeID: n.ID, Connected: true, Since: since}},
	}))
	_, err = e.c.AssignNodeRelay(n.ID, other.ID, e.admin.ID)
	require.NoError(t, err)
	gs, _ = e.repos.ServerRepo.GetByID(s.ID)
	assert.Empty(t, gs.RelayState)
	gn, _ = e.repos.NodeRepo.GetByID(n.ID)
	assert.False(t, gn.TunnelConnected)
}

func TestRelayTokenRotation(t *testing.T) {
	e := setupServerCore(t)
	r := e.onlineRelay(t, "relay-1", 40000, 40009)

	// without an email the rotation is refused and changes nothing
	_, _, err := e.c.RotateRelayToken(r.ID, core.ComposeOptions{}, e.admin.ID)
	var ve *core.ValidationError
	assert.ErrorAs(t, err, &ve)
	got, err := e.repos.RelayRepo.GetByID(r.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateOnline, got.State)
	assert.NotEmpty(t, got.TokenHash, "the secret still works")

	rotated, token, err := e.c.RotateRelayToken(r.ID, core.ComposeOptions{ACMEEmail: "admin@example.org"}, e.admin.ID)
	require.NoError(t, err)
	assert.Equal(t, types.RelayStateCreated, rotated.State)
	assert.Empty(t, rotated.TokenHash, "the old secret is gone")
	_, err = e.c.RegisterRelay(&agentapi.RelayRegisterRequest{
		RelayID: r.ID, RegistrationToken: token, TunnelCertFingerprint: fpRelay,
	}, "198.51.100.8")
	require.NoError(t, err)
	_, _, err = e.c.RotateRelayToken("missing", core.ComposeOptions{}, e.admin.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)

}
