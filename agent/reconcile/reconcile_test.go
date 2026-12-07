package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agent/reconcile"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDocker keeps containers in memory and logs every change.
type fakeDocker struct {
	containers map[string]*docker.ContainerInfo
	specs      map[string]*docker.ContainerSpec
	images     map[string]bool
	badImages  map[string]bool
	log        []string
}

func newFake() *fakeDocker {
	return &fakeDocker{
		containers: map[string]*docker.ContainerInfo{},
		specs:      map[string]*docker.ContainerSpec{},
		images:     map[string]bool{},
		badImages:  map[string]bool{},
	}
}

func (f *fakeDocker) EnsureImage(_ context.Context, ref string) error {
	if f.badImages[ref] {
		return errors.New("manifest unknown: " + ref)
	}
	if !f.images[ref] {
		f.images[ref] = true
		f.log = append(f.log, "pull "+ref)
	}
	return nil
}

func (f *fakeDocker) Inspect(_ context.Context, name string) (*docker.ContainerInfo, error) {
	c := f.containers[name]
	if c == nil {
		return nil, nil
	}
	cp := *c
	return &cp, nil
}

func (f *fakeDocker) Run(_ context.Context, spec *docker.ContainerSpec) error {
	if f.containers[spec.Name] != nil {
		return errors.New("name taken: " + spec.Name)
	}
	f.containers[spec.Name] = &docker.ContainerInfo{ID: spec.Name, Image: spec.Image, State: "running", Labels: spec.Labels}
	f.specs[spec.Name] = spec
	f.log = append(f.log, "run "+spec.Name+" "+spec.Image)
	return nil
}

func (f *fakeDocker) Start(_ context.Context, name string) error {
	f.containers[name].State = "running"
	f.log = append(f.log, "start "+name)
	return nil
}

func (f *fakeDocker) Remove(_ context.Context, name string) error {
	if f.containers[name] != nil {
		delete(f.containers, name)
		f.log = append(f.log, "remove "+name)
	}
	return nil
}

func (f *fakeDocker) takeLog() []string {
	l := f.log
	f.log = nil
	return l
}

const serverID = "0b1e8a3c-5f2d-4c1e-9a7b-123456789abc"

var (
	engineName      = reconcile.EngineName(serverID)
	uiName          = reconcile.UIName(serverID)
	relayClientName = reconcile.RelayClientName(serverID)
)

func desired(engine string) *agentapi.DesiredState {
	return &agentapi.DesiredState{Revision: 3, Servers: []agentapi.DesiredServer{{
		ID: serverID, FQDN: "world.luanti.example", Port: 30001, EngineVersion: engine, UIVersion: "1.80",
		JWTKey: "jwt", MtuiModKey: "modkey", Admin: "alice", State: agentapi.ServerPresent,
	}}}
}

// relayClientImage is what the agent's own container would run.
const relayClientImage = "sha256:agent1"

// tunnelKey creates the node's tunnel key file in dir, as the agent does at start.
func tunnelKey(t *testing.T, dir string) string {
	key := filepath.Join(dir, "agent", "tunnel.key")
	require.NoError(t, os.MkdirAll(filepath.Dir(key), 0o700))
	require.NoError(t, os.WriteFile(key, []byte("key"), 0o600))
	return key
}

func setup(t *testing.T) (*reconcile.Reconciler, *fakeDocker, string) {
	dir := t.TempDir()
	f := newFake()
	r := reconcile.New(&reconcile.Config{
		DataDir: dir, EngineImage: "luanti", UIImage: "mtui", MtuiFeatures: "api,modmanagement",
		ProvisionGame: "https://example.com/game", RelayClientImage: relayClientImage, TunnelKey: tunnelKey(t, dir),
	}, f)
	r.SetTunnelFingerprint("fp1")
	return r, f, dir
}

func installGame(t *testing.T, dir string) {
	game := filepath.Join(dir, "servers", serverID, "world", "game")
	require.NoError(t, os.MkdirAll(game, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(game, "game.conf"), []byte("title = Test\n"), 0o644))
}

func TestFreshServerWaitsForGame(t *testing.T) {
	r, f, dir := setup(t)
	ctx := context.Background()

	report := r.Apply(ctx, desired("5.12.0"))
	assert.Equal(t, int64(3), report.RevisionApplied)
	require.Len(t, report.Servers, 1)
	st := report.Servers[0]
	assert.Equal(t, agentapi.ServerSetup, st.State)
	assert.Equal(t, "install a game in mtui", st.Message)
	assert.Nil(t, st.Engine)
	assert.Equal(t, "running", st.UI.State)
	assert.Equal(t, []string{
		"pull mtui:1.80", "run " + uiName + " mtui:1.80",
		"pull " + relayClientImage, "run " + relayClientName + " " + relayClientImage,
	}, f.takeLog(), "the relay-client runs before the engine exists: mtui is reachable during SETUP")

	// mtui: env, hostname for its mod url, no docker socket, served over https by the relay
	ui := f.specs[uiName]
	assert.Equal(t, uiName, ui.Hostname)
	assert.Equal(t, "30000:30000", ui.User)
	assert.Contains(t, ui.Env, "COOKIE_SECURE=true")
	assert.Contains(t, ui.Env, "API_KEY=modkey")
	assert.Contains(t, ui.Env, "JWT_KEY=jwt")
	assert.Contains(t, ui.Env, "ADMIN_USER=alice", "mtui provisions the admin before its onboarding is open")
	assert.Contains(t, ui.Env, "ENABLE_FEATURES=api,modmanagement")
	assert.Contains(t, ui.Env, "PROVISION_GAME=https://example.com/game")
	assert.Contains(t, ui.Env, "INSTALL_MTUI_MOD=true")
	assert.Contains(t, ui.Env, "TAIL_ENGINE_LOGFILE=/world/debug.txt")
	assert.Contains(t, ui.Env, "WASM_MINETEST_HOST="+engineName, "the wasm client reaches the engine by hostname")
	assert.Contains(t, ui.Env, "WASM_MINETEST_PORT=30001", "on the port it listens to")
	for _, m := range ui.Mounts {
		assert.NotContains(t, m.Source, "docker.sock")
	}
	assert.Equal(t, "luanti", ui.Network)
	assert.Equal(t, serverID, ui.Labels[docker.LabelServerID])

	// the config connects the engine to mtui
	world := filepath.Join(dir, "servers", serverID, "world")
	conf, err := os.ReadFile(filepath.Join(world, "minetest.conf"))
	require.NoError(t, err)
	assert.Contains(t, string(conf), "mtui.url = http://"+uiName+":8080\n")
	assert.Contains(t, string(conf), "mtui.key = modkey\n")
	assert.Contains(t, string(conf), "secure.http_mods = mtui\n")
	assert.Contains(t, string(conf), "name = alice\n")
	assert.NotContains(t, string(conf), "port =", "the command line sets the port")
	assert.Contains(t, string(conf), "server_address = world.luanti.example\n")
	assert.FileExists(t, filepath.Join(world, "world.mt"))

	// nothing changes until a game is installed
	report = r.Apply(ctx, desired("5.12.0"))
	assert.Equal(t, agentapi.ServerSetup, report.Servers[0].State)
	assert.Empty(t, f.takeLog())

	// the user installs a game: the engine starts
	installGame(t, dir)
	report = r.Apply(ctx, desired("5.12.0"))
	assert.Equal(t, agentapi.ServerRunning, report.Servers[0].State)
	assert.Equal(t, "luanti:5.12.0", report.Servers[0].Engine.Image)
	assert.Equal(t, []string{"pull luanti:5.12.0", "run " + engineName + " luanti:5.12.0"}, f.takeLog())
	engine := f.specs[engineName]
	assert.Equal(t, ui.User, engine.User)
	assert.Contains(t, strings.Join(engine.Cmd, " "), "--world /world --config /world/minetest.conf --port 30001")
	assert.Equal(t, []docker.Mount{{Source: world, Target: "/world"}}, engine.Mounts)

	// idempotent
	r.Apply(ctx, desired("5.12.0"))
	assert.Empty(t, f.takeLog())
}

func TestExistingConfigIsKept(t *testing.T) {
	r, _, dir := setup(t)
	world := filepath.Join(dir, "servers", serverID, "world")
	require.NoError(t, os.MkdirAll(world, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(world, "minetest.conf"), []byte("edited in mtui\n"), 0o644))

	r.Apply(context.Background(), desired("5.12.0"))
	conf, err := os.ReadFile(filepath.Join(world, "minetest.conf"))
	require.NoError(t, err)
	assert.Equal(t, "edited in mtui\n", string(conf))
}

func TestEngineUpgrade(t *testing.T) {
	r, f, dir := setup(t)
	ctx := context.Background()
	installGame(t, dir)
	r.Apply(ctx, desired("5.12.0"))
	f.takeLog()
	marker := filepath.Join(dir, "servers", serverID, "world", "map.sqlite")
	require.NoError(t, os.WriteFile(marker, []byte("world data"), 0o644))

	// a version that does not exist: the old engine keeps running
	f.badImages["luanti:9.9.9"] = true
	report := r.Apply(ctx, desired("9.9.9"))
	assert.Equal(t, agentapi.ServerError, report.Servers[0].State)
	assert.Contains(t, report.Servers[0].Message, "manifest unknown")
	assert.Equal(t, "luanti:5.12.0", report.Servers[0].Engine.Image)
	assert.Empty(t, f.takeLog())

	// a real upgrade: pull first, then recreate only the engine
	report = r.Apply(ctx, desired("5.13.0"))
	assert.Equal(t, agentapi.ServerRunning, report.Servers[0].State)
	assert.Equal(t, []string{"pull luanti:5.13.0", "remove " + engineName, "run " + engineName + " luanti:5.13.0"}, f.takeLog())
	assert.FileExists(t, marker, "the world is kept")
}

func TestContainerStates(t *testing.T) {
	r, f, dir := setup(t)
	ctx := context.Background()
	installGame(t, dir)
	r.Apply(ctx, desired("5.12.0"))
	f.takeLog()

	f.containers[engineName].State = "restarting"
	f.containers[engineName].Restarts = 4
	st := r.Apply(ctx, desired("5.12.0")).Servers[0]
	assert.Equal(t, agentapi.ServerError, st.State)
	assert.Contains(t, st.Message, "4 restarts")
	assert.Equal(t, 4, st.Engine.Restarts)
	assert.Empty(t, f.takeLog(), "docker handles restarts itself")

	// stopped by hand: started again
	f.containers[engineName].State = "exited"
	st = r.Apply(ctx, desired("5.12.0")).Servers[0]
	assert.Equal(t, agentapi.ServerRunning, st.State)
	assert.Equal(t, []string{"start " + engineName}, f.takeLog())

	// a broken mtui doesn't mark the game server down
	f.containers[uiName].State = "restarting"
	st = r.Apply(ctx, desired("5.12.0")).Servers[0]
	assert.Equal(t, agentapi.ServerRunning, st.State)
	assert.Equal(t, "restarting", st.UI.State)
}

func TestRemove(t *testing.T) {
	for _, purge := range []bool{false, true} {
		r, f, dir := setup(t)
		ctx := context.Background()
		installGame(t, dir)
		r.Apply(ctx, desired("5.12.0"))
		f.takeLog()

		ds := desired("5.12.0")
		ds.Servers[0].State = agentapi.ServerAbsent
		ds.Servers[0].PurgeData = purge
		st := r.Apply(ctx, ds).Servers[0]
		assert.Equal(t, agentapi.ServerRemoved, st.State)
		assert.ElementsMatch(t, []string{"remove " + engineName, "remove " + uiName, "remove " + relayClientName}, f.takeLog())
		assert.NoDirExists(t, filepath.Join(dir, "servers", serverID))

		trash, _ := filepath.Glob(filepath.Join(dir, "trash", serverID+"-*", "world", "game", "game.conf"))
		if purge {
			assert.Empty(t, trash, "purged")
		} else {
			assert.Len(t, trash, 1, "moved to the trash")
		}

		// repeated: still REMOVED, nothing to do
		assert.Equal(t, agentapi.ServerRemoved, r.Apply(ctx, ds).Servers[0].State)
		assert.Empty(t, f.takeLog())
	}
}

func TestInvalidID(t *testing.T) {
	r, f, _ := setup(t)
	ds := desired("5.12.0")
	ds.Servers[0].ID = "../../etc"
	st := r.Apply(context.Background(), ds).Servers[0]
	assert.Equal(t, agentapi.ServerError, st.State)
	assert.Empty(t, f.takeLog())
}

func TestProxyEnv(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	r := reconcile.New(&reconcile.Config{
		DataDir: dir, EngineImage: "luanti", UIImage: "mtui", RelayClientImage: relayClientImage, TunnelKey: tunnelKey(t, dir),
		Proxy: map[string]string{
			"http_proxy":  "http://proxy:3128",
			"HTTPS_PROXY": "http://proxy:3128",
			"no_proxy":    "localhost,.internal",
		},
	}, f)
	installGame(t, dir)
	r.Apply(context.Background(), desired("5.12.0"))

	ui := f.specs[uiName]
	assert.Contains(t, ui.Env, "http_proxy=http://proxy:3128")
	assert.Contains(t, ui.Env, "HTTPS_PROXY=http://proxy:3128")
	assert.Contains(t, ui.Env, "no_proxy=localhost,.internal")
	assert.Contains(t, ui.Env, "API_KEY=modkey")

	// the engine reaches mtui directly
	engine := f.specs[engineName]
	assert.Equal(t, []string{
		"HTTPS_PROXY=http://proxy:3128",
		"NO_PROXY=" + uiName,
		"http_proxy=http://proxy:3128",
		"no_proxy=localhost,.internal," + uiName,
	}, engine.Env)

	// the relay-client opens raw connections only: a proxy change does not recreate it
	for _, e := range f.specs[relayClientName].Env {
		assert.NotContains(t, strings.ToLower(e), "proxy")
	}
}

func TestNoProxyEnv(t *testing.T) {
	r, f, dir := setup(t)
	installGame(t, dir)
	r.Apply(context.Background(), desired("5.12.0"))
	assert.Empty(t, f.specs[engineName].Env)
	for _, e := range f.specs[uiName].Env {
		assert.NotContains(t, strings.ToLower(e), "proxy")
	}
}

func TestRelayClient(t *testing.T) {
	r, f, dir := setup(t)
	ctx := context.Background()
	ds := desired("5.12.0")
	ds.Relay = &agentapi.DesiredRelay{Endpoint: "relay.example:7400", CertFingerprint: "relayfp"}
	st := r.Apply(ctx, ds).Servers[0]
	assert.Equal(t, agentapi.ServerSetup, st.State)

	// the container: agent image with the subcommand, its config dir and the
	// node's key read-only, on the luanti network, no docker socket
	rc := f.specs[relayClientName]
	require.NotNil(t, rc)
	cfgDir := filepath.Join(dir, "servers", serverID, "relay-client")
	assert.Equal(t, r.RelayClientDir(serverID), cfgDir)
	assert.Equal(t, relayClientImage, rc.Image)
	assert.Equal(t, []string{"relay-client"}, rc.Cmd)
	assert.Equal(t, []docker.Mount{
		{Source: cfgDir, Target: "/relay-client"},
		{Source: filepath.Join(dir, "agent", "tunnel.key"), Target: "/tunnel.key", ReadOnly: true},
	}, rc.Mounts)
	assert.Contains(t, rc.Env, "TUNNEL_CERT_FINGERPRINT=fp1")
	assert.Equal(t, "luanti", rc.Network)
	assert.Equal(t, reconcile.RoleRelayClient, rc.Labels[docker.LabelRole])
	assert.Equal(t, serverID, rc.Labels[docker.LabelServerID])
	assert.Empty(t, rc.User, "the image's user (root) reads the key")

	// its desired state: the server, the relay and where engine and mtui listen
	readDesired := func() *relayclient.Desired {
		b, err := os.ReadFile(filepath.Join(cfgDir, "desired.json"))
		require.NoError(t, err)
		d := &relayclient.Desired{}
		require.NoError(t, json.Unmarshal(b, d))
		return d
	}
	assert.Equal(t, &relayclient.Desired{
		ServerID: serverID, Relay: ds.Relay, Engine: engineName + ":30001", UI: uiName + ":8080",
	}, readDesired())
	f.takeLog()

	// a new relay only rewrites the file: the relay-client follows it by itself
	ds.Relay = &agentapi.DesiredRelay{Endpoint: "other.example:7400", CertFingerprint: "otherfp"}
	r.Apply(ctx, ds)
	assert.Equal(t, "other.example:7400", readDesired().Relay.Endpoint)
	assert.Empty(t, f.takeLog())
	// no relay: the relay-client keeps its tunnel closed
	ds.Relay = nil
	r.Apply(ctx, ds)
	assert.Nil(t, readDesired().Relay)

	// an agent update brings a new image: the relay-client keeps running
	r.SetRelayClientImage("sha256:agent2")
	r.Apply(ctx, ds)
	assert.Empty(t, f.takeLog(), "not recreated for a new agent image")

	// a new tunnel key: recreated, with the new image
	r.SetTunnelFingerprint("fp2")
	r.Apply(ctx, ds)
	assert.Equal(t, []string{"pull sha256:agent2", "remove " + relayClientName, "run " + relayClientName + " sha256:agent2"}, f.takeLog())

	// a stopped relay-client is started again
	f.containers[relayClientName].State = "exited"
	r.Apply(ctx, ds)
	assert.Equal(t, []string{"start " + relayClientName}, f.takeLog())
}

func TestRelayClientPrerequisites(t *testing.T) {
	r, f, dir := setup(t)
	ctx := context.Background()

	// the agent could not find out its own image
	r.SetRelayClientImage("")
	st := r.Apply(ctx, desired("5.12.0")).Servers[0]
	assert.Equal(t, agentapi.ServerError, st.State)
	assert.Equal(t, "relay-client image unknown: set RELAY_CLIENT_IMAGE", st.Message)
	assert.Nil(t, f.containers[relayClientName])

	// no tunnel key: not mounted, or docker would create a directory in its place
	r.SetRelayClientImage(relayClientImage)
	require.NoError(t, os.Remove(filepath.Join(dir, "agent", "tunnel.key")))
	st = r.Apply(ctx, desired("5.12.0")).Servers[0]
	assert.Equal(t, agentapi.ServerError, st.State)
	assert.Contains(t, st.Message, "tunnel key")
	assert.Nil(t, f.containers[relayClientName])
}
