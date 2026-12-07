// Package reconcile converges a node's docker state towards the desired state
// and reports what it finds. It is declarative and idempotent: every pass
// looks at what exists and fixes the difference, so the agent can be restarted
// or interrupted at any point.
package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/sirupsen/logrus"
)

const (
	RoleEngine      = "engine"
	RoleUI          = "ui"
	RoleRelayClient = "relay-client"

	// LabelSpec holds a hash of the container's spec. A different hash (new
	// version, port, settings) makes the reconciler recreate the container.
	LabelSpec = "luanti-hosting.spec"

	// EngineUID is the user the luanti image runs as. The world dir belongs
	// to it, and mtui runs as the same user, so both can write the world.
	EngineUID = 30000

	// UIPort is the port mtui listens on inside its container.
	UIPort = 8080
)

// Docker is the part of the docker daemon the reconciler uses.
type Docker interface {
	EnsureImage(ctx context.Context, ref string) error
	Inspect(ctx context.Context, name string) (*docker.ContainerInfo, error)
	Run(ctx context.Context, spec *docker.ContainerSpec) error
	Start(ctx context.Context, name string) error
	Remove(ctx context.Context, name string) error
}

type Config struct {
	DataDir       string // same path on the host and in the agent container
	EngineImage   string // repository, e.g. ghcr.io/luanti-org/luanti
	UIImage       string // repository, e.g. ghcr.io/luanti-golang/mtui
	MtuiFeatures  string // ENABLE_FEATURES for mtui
	ProvisionGame string // PROVISION_GAME for mtui: the game it installs into world/game
	// Proxy holds proxy variables (http_proxy, HTTPS_PROXY, no_proxy, ...)
	// from the host, set on the engine and mtui containers. The relay-client
	// opens only raw TCP and UDP connections and needs none.
	Proxy map[string]string

	// RelayClientImage runs the relay-clients (with the command
	// relayclient.Command). Empty until the agent knows it: SetRelayClientImage.
	RelayClientImage string
	// TunnelKey is the node's tunnel key file, mounted read-only into every
	// relay-client; same path on the host and in the agent container.
	TunnelKey string
}

type Reconciler struct {
	cfg    *Config
	docker Docker
	now    func() time.Time

	// the tunnel certificate's fingerprint, part of the relay-client's spec:
	// a new key recreates the relay-clients, whose bind mount still shows the old file
	tunnelFingerprint string
}

func New(cfg *Config, d Docker) *Reconciler {
	return &Reconciler{cfg: cfg, docker: d, now: time.Now}
}

// SetRelayClientImage sets the image of the relay-clients, when it was not
// configured. Call it from the goroutine that calls Apply, or before.
func (r *Reconciler) SetRelayClientImage(image string) { r.cfg.RelayClientImage = image }

// RelayClientImage is the image the relay-clients run, or empty.
func (r *Reconciler) RelayClientImage() string { return r.cfg.RelayClientImage }

// SetTunnelFingerprint sets the fingerprint of the certificate in TunnelKey.
// Call it before the first Apply.
func (r *Reconciler) SetTunnelFingerprint(fp string) { r.tunnelFingerprint = fp }

// worldUser is the uid:gid both containers run as: the owner of the world dir.
var worldUser = strconv.Itoa(EngineUID) + ":" + strconv.Itoa(EngineUID)

var validID = regexp.MustCompile(`^[a-zA-Z0-9-]{8,64}$`)

// names of a server's containers, from the id without dashes
func shortID(id string) string {
	s := strings.ReplaceAll(id, "-", "")
	return s[:min(12, len(s))]
}

func EngineName(id string) string      { return "engine-" + shortID(id) }
func UIName(id string) string          { return "mtui-" + shortID(id) }
func RelayClientName(id string) string { return "relay-client-" + shortID(id) }

// EngineAddr is where the engine of a server listens (UDP), on the luanti
// network. port is the server's public port, which the engine listens on too.
func EngineAddr(id string, port int) string {
	return net.JoinHostPort(EngineName(id), strconv.Itoa(port))
}

// UIAddr is where mtui of a server listens (TCP), on the luanti network.
func UIAddr(id string) string { return net.JoinHostPort(UIName(id), strconv.Itoa(UIPort)) }

func (r *Reconciler) serverDir(id string) string { return filepath.Join(r.cfg.DataDir, "servers", id) }
func (r *Reconciler) worldDir(id string) string  { return filepath.Join(r.serverDir(id), "world") }

// RelayClientDir is the config dir of a server's relay-client: the agent
// writes desired.json there, the relay-client status.json.
func (r *Reconciler) RelayClientDir(id string) string {
	return filepath.Join(r.serverDir(id), "relay-client")
}

// Apply converges every server in ds and returns the status report.
func (r *Reconciler) Apply(ctx context.Context, ds *agentapi.DesiredState) *agentapi.StatusReport {
	report := &agentapi.StatusReport{RevisionApplied: ds.Revision, Servers: []agentapi.ServerStatus{}}
	for i := range ds.Servers {
		s := &ds.Servers[i]
		var st agentapi.ServerStatus
		switch {
		case !validID.MatchString(s.ID):
			st = agentapi.ServerStatus{ID: s.ID, State: agentapi.ServerError, Message: "invalid server id"}
		case s.State == agentapi.ServerAbsent:
			st = r.remove(ctx, s)
		default:
			st = r.ensure(ctx, s, ds.Relay)
		}
		if ctx.Err() != nil {
			// interrupted: report nothing rather than half-true states
			return nil
		}
		report.Servers = append(report.Servers, st)
	}
	return report
}

// ensure makes a server run: files, mtui, its relay-client, and the engine
// once a game is installed. relay is the node's relay, nil while unknown.
func (r *Reconciler) ensure(ctx context.Context, s *agentapi.DesiredServer, relay *agentapi.DesiredRelay) agentapi.ServerStatus {
	st := agentapi.ServerStatus{ID: s.ID}
	fail := func(err error) agentapi.ServerStatus {
		logrus.WithError(err).WithField("server", s.ID).Error("reconcile failed")
		st.State = agentapi.ServerError
		st.Message = err.Error()
		r.observe(ctx, s, &st)
		return st
	}

	if err := r.ensureFiles(s); err != nil {
		return fail(err)
	}
	if err := r.ensureContainer(ctx, r.uiSpec(s)); err != nil {
		return fail(err)
	}
	// before the engine: mtui is reachable during SETUP
	if err := r.ensureRelayClient(ctx, s, relay); err != nil {
		return fail(err)
	}

	installed, err := gameInstalled(r.worldDir(s.ID))
	if err != nil {
		return fail(err)
	}
	if !installed {
		// a fresh server: wait for the user to install a game in mtui,
		// instead of letting the engine crash-loop without one
		if err = r.docker.Remove(ctx, EngineName(s.ID)); err != nil {
			return fail(err)
		}
		st.State = agentapi.ServerSetup
		st.Message = "install a game in mtui"
		r.observe(ctx, s, &st)
		return st
	}
	if err = r.ensureContainer(ctx, r.engineSpec(s)); err != nil {
		return fail(err)
	}

	r.observe(ctx, s, &st)
	st.State, st.Message = engineState(st.Engine)
	return st
}

// observe fills in the containers' states.
func (r *Reconciler) observe(ctx context.Context, s *agentapi.DesiredServer, st *agentapi.ServerStatus) {
	if info, err := r.docker.Inspect(ctx, EngineName(s.ID)); err == nil && info != nil {
		st.Engine = &agentapi.ContainerState{State: info.State, Restarts: info.Restarts, Image: info.Image}
	}
	if info, err := r.docker.Inspect(ctx, UIName(s.ID)); err == nil && info != nil {
		st.UI = &agentapi.ContainerState{State: info.State, Restarts: info.Restarts, Image: info.Image}
	}
}

// engineState derives the server's state from its engine container. The mtui
// container is reported separately and never marks the game server down.
func engineState(c *agentapi.ContainerState) (agentapi.ServerState, string) {
	if c == nil {
		return agentapi.ServerStarting, ""
	}
	switch c.State {
	case "running":
		return agentapi.ServerRunning, ""
	case "created":
		return agentapi.ServerStarting, ""
	case "restarting":
		return agentapi.ServerError, fmt.Sprintf("the engine keeps crashing (%d restarts), see its log in mtui", c.Restarts)
	}
	return agentapi.ServerError, "the engine is " + c.State
}

// ensureContainer creates the container if it is missing or its spec changed
// (e.g. a new version), and starts it if it was stopped.
func (r *Reconciler) ensureContainer(ctx context.Context, spec *docker.ContainerSpec) error {
	hash := specHash(spec)
	spec.Labels[LabelSpec] = hash

	cur, err := r.docker.Inspect(ctx, spec.Name)
	if err != nil {
		return err
	}
	if cur != nil && cur.Labels[LabelSpec] == hash {
		switch cur.State {
		case "exited", "created", "dead":
			return r.docker.Start(ctx, spec.Name)
		}
		return nil // running, restarting (docker handles it), paused
	}

	// pull before removing, so a bad version keeps the old container running
	if err = r.docker.EnsureImage(ctx, spec.Image); err != nil {
		return err
	}
	if cur != nil {
		logrus.WithFields(logrus.Fields{"container": spec.Name, "image": spec.Image}).Info("spec changed, recreating container")
		if err = r.docker.Remove(ctx, spec.Name); err != nil {
			return err
		}
	}
	return r.docker.Run(ctx, spec)
}

func specHash(spec *docker.ContainerSpec) string {
	labels := map[string]string{}
	for k, v := range spec.Labels {
		if k != LabelSpec {
			labels[k] = v
		}
	}
	c := *spec
	c.Labels = labels
	if c.HashImage != "" {
		c.Image = c.HashImage
	}
	b, _ := json.Marshal(&c) // map keys are sorted, so this is stable
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func labels(id, role string) map[string]string {
	return map[string]string{
		docker.LabelManaged:  "true",
		docker.LabelServerID: id,
		docker.LabelRole:     role,
	}
}

func serverName(s *agentapi.DesiredServer) string {
	if s.FQDN != "" {
		return s.FQDN
	}
	return "Luanti server " + shortID(s.ID)
}

// engineSpec: the luanti dedicated server on the world dir. The game is the
// one mtui installed into world/game, which the engine loads as the world's
// embedded game. It listens on the server's public port inside its own
// network namespace and publishes nothing: the server's relay-client reaches
// it over the luanti network.
func (r *Reconciler) engineSpec(s *agentapi.DesiredServer) *docker.ContainerSpec {
	return &docker.ContainerSpec{
		Name:  EngineName(s.ID),
		Image: r.cfg.EngineImage + ":" + s.EngineVersion,
		User:  worldUser,
		Cmd: []string{
			"--world", "/world",
			"--config", "/world/minetest.conf",
			"--port", strconv.Itoa(s.Port),
			"--logfile", "/world/debug.txt",
		},
		// the engine reaches mtui by hostname, which no proxy can resolve
		Env:     r.proxyEnv(UIName(s.ID)),
		Labels:  labels(s.ID, RoleEngine),
		Mounts:  []docker.Mount{{Source: r.worldDir(s.ID), Target: "/world"}},
		Network: docker.NetworkName,
	}
}

// uiSpec: mtui as view and admin tool. It gets no docker socket and cannot
// start or stop the engine; its mod in the engine reaches it by hostname over
// the luanti network, and so does the server's relay-client.
func (r *Reconciler) uiSpec(s *agentapi.DesiredServer) *docker.ContainerSpec {
	name := UIName(s.ID)
	return &docker.ContainerSpec{
		Name:     name,
		Hostname: name, // mtui writes http://{hostname}:8080 as mtui.url
		Image:    r.cfg.UIImage + ":" + s.UIVersion,
		User:     worldUser,
		Env: append([]string{
			"WORLD_DIR=/world",
			"MINETEST_CONFIG=/world/minetest.conf",
			"TAIL_ENGINE_LOGFILE=/world/debug.txt",
			"JWT_KEY=" + s.JWTKey,
			"API_KEY=" + s.MtuiModKey,
			// mtui creates this admin (random password) on start, before its
			// onboarding could hand the server to whoever comes first; the owner
			// logs in through the manager's admin-login link
			"ADMIN_USER=" + s.Admin,
			"SERVER_NAME=" + serverName(s),
			"INSTALL_MTUI_MOD=true",
			"ENABLE_FEATURES=" + r.cfg.MtuiFeatures,
			"PROVISION_GAME=" + r.cfg.ProvisionGame,
			"COOKIE_SECURE=true",                         // served only over https, through the relay's traefik
			"WASM_MINETEST_HOST=" + EngineName(s.ID),     // the engine's hostname on the luanti network
			"WASM_MINETEST_PORT=" + strconv.Itoa(s.Port), // the engine's udp port
		}, r.proxyEnv()...),
		Labels:  labels(s.ID, RoleUI),
		Mounts:  []docker.Mount{{Source: r.worldDir(s.ID), Target: "/world"}},
		Network: docker.NetworkName,
	}
}

// ensureRelayClient writes the relay-client's desired.json (only when it
// changed) and keeps its container running. The relay-client picks a new
// desired state up by itself; its container is recreated only when its spec
// changes, never for a new agent image alone.
func (r *Reconciler) ensureRelayClient(ctx context.Context, s *agentapi.DesiredServer, relay *agentapi.DesiredRelay) error {
	if r.cfg.RelayClientImage == "" {
		return errors.New("relay-client image unknown: set RELAY_CLIENT_IMAGE")
	}
	// a missing source would make docker create a directory in its place
	if _, err := os.Stat(r.cfg.TunnelKey); err != nil {
		return fmt.Errorf("tunnel key: %w", err)
	}
	err := relayclient.WriteDesired(r.RelayClientDir(s.ID), &relayclient.Desired{
		ServerID: s.ID,
		Relay:    relay,
		Engine:   EngineAddr(s.ID, s.Port),
		UI:       UIAddr(s.ID),
	})
	if err != nil {
		return fmt.Errorf("writing the relay-client's desired state: %w", err)
	}
	return r.ensureContainer(ctx, r.relayClientSpec(s))
}

// relayClientImageHash stands in for the image in the relay-client's spec hash.
var relayClientImageHash = "relay-client-rev-" + strconv.Itoa(relayclient.Revision)

// relayClientSpec: the server's tunnel to the relay, from the agent's image.
// It gets its config dir and the node's tunnel key (read-only), but no docker
// socket and no manager credentials.
func (r *Reconciler) relayClientSpec(s *agentapi.DesiredServer) *docker.ContainerSpec {
	return &docker.ContainerSpec{
		Name:      RelayClientName(s.ID),
		Image:     r.cfg.RelayClientImage,
		HashImage: relayClientImageHash,
		Cmd:       []string{relayclient.Command},
		Env: []string{
			"CONFIG_DIR=/relay-client",
			"TUNNEL_KEY=/tunnel.key",
			"TUNNEL_CERT_FINGERPRINT=" + r.tunnelFingerprint,
		},
		Labels: labels(s.ID, RoleRelayClient),
		Mounts: []docker.Mount{
			{Source: r.RelayClientDir(s.ID), Target: "/relay-client"},
			{Source: r.cfg.TunnelKey, Target: "/tunnel.key", ReadOnly: true},
		},
		Network: docker.NetworkName,
	}
}

// proxyEnv returns the configured proxy variables as KEY=value, sorted so the
// spec hash is stable. When a proxy is set, the hosts in direct are added to
// no_proxy and NO_PROXY.
func (r *Reconciler) proxyEnv(direct ...string) []string {
	if len(r.cfg.Proxy) == 0 {
		return nil
	}
	vars := maps.Clone(r.cfg.Proxy)
	if len(direct) > 0 {
		for _, k := range []string{"no_proxy", "NO_PROXY"} {
			vars[k] = strings.Join(append(slices.DeleteFunc(strings.Split(vars[k], ","), func(h string) bool {
				return strings.TrimSpace(h) == ""
			}), direct...), ",")
		}
	}
	env := make([]string, 0, len(vars))
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		env = append(env, k+"="+vars[k])
	}
	return env
}

// ensureFiles creates the world dir with minetest.conf and world.mt. Existing
// files are left alone: mtui and the user own them after the first start.
func (r *Reconciler) ensureFiles(s *agentapi.DesiredServer) error {
	world := r.worldDir(s.ID)
	if err := os.MkdirAll(world, 0o755); err != nil {
		return err
	}
	if err := chownEngine(world); err != nil {
		return err
	}
	if err := writeIfMissing(filepath.Join(world, "minetest.conf"), minetestConf(s)); err != nil {
		return err
	}
	return writeIfMissing(filepath.Join(world, "world.mt"), worldMT(s))
}

func minetestConf(s *agentapi.DesiredServer) string {
	lines := []string{
		"# written once by luanti-hosting; edit it in mtui",
		"# the port is set on the command line: the public port on the relay",
		"server_name = " + serverName(s),
		"name = " + s.Admin,
		"server_announce = false",
	}
	if s.FQDN != "" {
		// announcements would otherwise name the node's address, not the relay's
		lines = append(lines, "server_address = "+s.FQDN)
	}
	return strings.Join(append(lines,
		"",
		"# connects the engine to mtui through mtui's mod",
		"mtui.url = http://"+UIAddr(s.ID),
		"mtui.key = "+s.MtuiModKey,
		"secure.http_mods = mtui",
		"",
	), "\n")
}

func worldMT(s *agentapi.DesiredServer) string {
	return strings.Join([]string{
		"gameid = game", // the game mtui installs into world/game
		"world_name = " + serverName(s),
		"backend = sqlite3",
		"player_backend = sqlite3",
		"auth_backend = sqlite3",
		"mod_storage_backend = sqlite3",
		"",
	}, "\n")
}

func writeIfMissing(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	return chownEngine(path)
}

// chownEngine gives a path to the engine's user. Only root can, which the
// agent is in production; tests running as a normal user skip it.
func chownEngine(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(path, EngineUID, EngineUID)
}

// gameInstalled reports whether mtui has installed a game into world/game.
func gameInstalled(world string) (bool, error) {
	_, err := os.Stat(filepath.Join(world, "game", "game.conf"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// remove deletes a server's containers and moves its data to the trash, or
// deletes it with purge_data. Once nothing is left it reports REMOVED.
func (r *Reconciler) remove(ctx context.Context, s *agentapi.DesiredServer) agentapi.ServerStatus {
	st := agentapi.ServerStatus{ID: s.ID, State: agentapi.ServerRemoved}
	err := errors.Join(
		r.docker.Remove(ctx, EngineName(s.ID)),
		r.docker.Remove(ctx, UIName(s.ID)),
		r.docker.Remove(ctx, RelayClientName(s.ID)),
	)
	if err == nil {
		err = r.removeData(s)
	}
	if err != nil {
		logrus.WithError(err).WithField("server", s.ID).Error("removal failed")
		return agentapi.ServerStatus{ID: s.ID, State: agentapi.ServerError, Message: "removal failed: " + err.Error()}
	}
	return st
}

func (r *Reconciler) removeData(s *agentapi.DesiredServer) error {
	dir := r.serverDir(s.ID)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if s.PurgeData {
		logrus.WithField("server", s.ID).Info("deleting server data")
		return os.RemoveAll(dir)
	}
	trash := filepath.Join(r.cfg.DataDir, "trash")
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(trash, fmt.Sprintf("%s-%d", s.ID, r.now().Unix()))
	logrus.WithFields(logrus.Fields{"server": s.ID, "to": dst}).Info("moving server data to the trash")
	return os.Rename(dir, dst)
}
