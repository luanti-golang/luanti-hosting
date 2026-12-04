// Package agent runs on a node: it registers with the manager, sends
// heartbeats and converges the node's docker state towards the desired state.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"syscall"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent/client"
	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agent/reconcile"
	"github.com/luanti-hosting/luanti-hosting/agent/tunnel"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/selfupdate"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/sirupsen/logrus"
)

const (
	maxBackoff = 5 * time.Minute
	// a status report goes out when something changed, and at least this often
	statusInterval = time.Minute
)

// Docker is the part of the docker daemon the agent uses.
type Docker interface {
	reconcile.Docker
	Version(ctx context.Context) (string, error)
	EnsureNetwork(ctx context.Context, name string) error
	ConnectContainer(ctx context.Context, network, container string) error
	ListManaged(ctx context.Context) ([]agentapi.ManagedContainer, error)
}

type Agent struct {
	cfg     *Config
	version string
	api     *client.Client
	docker  Docker

	reconciler *reconcile.Reconciler
	updater    *selfupdate.Controller // nil: no self-updates

	mu          sync.Mutex
	image       string                 // the image the agent's container runs, once known
	update      *agentapi.UpdateStatus // a running or failed self-update
	revision    int64                  // last desired revision the manager announced
	fingerprint string                 // of the tunnel certificate, once there is one
	tunnel      *tunnel.Client         // once the desired state named the relay

	trigger chan struct{} // wakes the reconcile loop early

	healthWritten bool // owned by the heartbeat loop

	// owned by the reconcile loop
	desired    *agentapi.DesiredState // last one received, used while the manager is unreachable
	lastReport []byte
	lastSent   time.Time
}

func New(cfg *Config, version string, d Docker) *Agent {
	return &Agent{
		cfg:     cfg,
		version: version,
		api:     client.New(cfg.ManagerURL),
		docker:  d,
		trigger: make(chan struct{}, 1),
		reconciler: reconcile.New(&reconcile.Config{
			DataDir:       cfg.DataDir,
			EngineImage:   cfg.EngineImage,
			UIImage:       cfg.UIImage,
			MtuiFeatures:  cfg.MtuiFeatures,
			ProvisionGame: cfg.ProvisionGame,
			Proxy:         cfg.Proxy,
		}, d),
	}
}

// Run registers if needed, then heartbeats and reconciles until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	creds, err := a.ensureRegistered(ctx)
	if err != nil {
		return err
	}
	a.api.SetCredentials(creds.AgentID, creds.Secret)

	// every node is behind a relay: the certificate is created up front, so
	// the first heartbeat brings its fingerprint to the manager and the relay
	if err = a.ensureTunnel(); err != nil {
		return fmt.Errorf("tunnel certificate: %w", err)
	}
	defer func() {
		if t := a.tunnelClient(); t != nil {
			t.Close()
		}
	}()

	var wg sync.WaitGroup
	wg.Go(func() { a.heartbeatLoop(ctx) })
	wg.Go(func() { a.reconcileLoop(ctx) })
	if a.updater != nil && a.cfg.UpdateInterval > 0 {
		wg.Go(func() { a.updateLoop(ctx) })
	}
	wg.Wait()
	return nil
}

// ensureRegistered returns stored credentials, or registers with AGENT_TOKEN
// and stores the result. It retries until it succeeds or ctx ends.
func (a *Agent) ensureRegistered(ctx context.Context) (*Credentials, error) {
	creds, err := LoadCredentials(a.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if creds.usableFor(a.cfg) {
		logrus.Debug("using stored agent credentials")
		return creds, nil
	}
	if a.cfg.AgentToken == "" {
		return nil, errors.New("not registered yet and AGENT_TOKEN is empty: run the install command from the manager")
	}

	var backoff time.Duration
	for {
		creds, err = a.register(ctx)
		if err == nil {
			return creds, nil
		}
		backoff = nextBackoff(backoff)
		logrus.WithError(err).WithField("retry_in", backoff).Error(describe("registration failed", err))
		if !sleep(ctx, backoff) {
			return nil, ctx.Err()
		}
	}
}

func (a *Agent) register(ctx context.Context) (*Credentials, error) {
	dockerVersion, err := a.docker.Version(ctx)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	resp, err := a.api.Register(ctx, &agentapi.RegisterRequest{
		AgentID:           a.cfg.AgentID,
		RegistrationToken: a.cfg.AgentToken,
		AgentVersion:      a.version,
		DockerVersion:     dockerVersion,
	})
	if err != nil {
		return nil, err
	}
	creds := &Credentials{
		AgentID:                 a.cfg.AgentID,
		Secret:                  resp.AgentSecret,
		RegistrationTokenSHA256: tokenFingerprint(a.cfg.AgentToken),
	}
	if err = SaveCredentials(a.cfg.DataDir, creds); err != nil {
		// the token is spent: without the file the node needs a new install command
		return nil, fmt.Errorf("registered, but saving the credentials failed (rotate the node's token in the manager): %w", err)
	}
	logrus.WithField("agent_id", creds.AgentID).Info("registered with the manager")
	return creds, nil
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	var backoff time.Duration
	for {
		wait := a.cfg.HeartbeatInterval
		if err := a.heartbeat(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			backoff = nextBackoff(backoff)
			wait = min(max(backoff, wait), maxBackoff)
			logrus.WithError(err).WithField("retry_in", wait).Error(describe("heartbeat failed", err))
		} else {
			backoff = 0
		}
		if !sleep(ctx, wait) {
			return
		}
	}
}

func (a *Agent) heartbeat(ctx context.Context) error {
	containers, err := a.docker.ListManaged(ctx)
	if err != nil {
		// still report in: the node is alive even if docker is not
		logrus.WithError(err).Warn("listing containers failed")
	}
	if containers == nil {
		containers = []agentapi.ManagedContainer{}
	}
	req := &agentapi.HeartbeatRequest{
		AgentVersion: a.version,
		DiskFree:     diskFree(a.cfg.DataDir),
		Containers:   containers,
	}
	a.mu.Lock()
	req.TunnelCertFingerprint = a.fingerprint
	req.AgentImage, req.Update = a.image, a.update
	t := a.tunnel
	a.mu.Unlock()
	if t != nil {
		req.Tunnel = t.Info()
	}
	resp, err := a.api.Heartbeat(ctx, req)
	if err != nil {
		return err
	}
	if !a.healthWritten {
		// the manager accepts this agent: an update to it succeeded
		if err := selfupdate.WriteHealth(UpdateHealthPath(a.cfg.DataDir), a.version); err != nil {
			logrus.WithError(err).Warn("writing the update health marker failed")
		} else {
			a.healthWritten = true
		}
	}

	a.mu.Lock()
	changed := resp.DesiredRevision != a.revision
	a.revision = resp.DesiredRevision
	a.mu.Unlock()
	if changed {
		logrus.WithField("revision", resp.DesiredRevision).Debug("desired revision changed")
		a.wake()
	}
	return nil
}

func (a *Agent) wake() {
	select {
	case a.trigger <- struct{}{}:
	default:
	}
}

func (a *Agent) reconcileLoop(ctx context.Context) {
	t := time.NewTicker(a.cfg.PollInterval)
	defer t.Stop()
	for {
		if err := a.reconcile(ctx); err != nil && ctx.Err() == nil {
			logrus.WithError(err).Error("reconcile failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.trigger:
		}
	}
}

// reconcile converges the node: the bootstrap, then every server of the
// desired state. Without the manager it keeps applying the last state it got.
func (a *Agent) reconcile(ctx context.Context) error {
	if err := a.bootstrap(ctx); err != nil {
		return err
	}
	ds, err := a.api.DesiredState(ctx)
	if err != nil {
		if a.desired == nil {
			return fmt.Errorf("fetching the desired state: %w", err)
		}
		logrus.WithError(err).Warn(describe("fetching the desired state failed, applying the last one", err))
		ds = a.desired
	}
	if a.desired == nil || ds.Revision != a.desired.Revision {
		logrus.WithFields(logrus.Fields{"revision": ds.Revision, "servers": len(ds.Servers)}).Info("applying desired state")
	}
	a.desired = ds
	a.applyTunnel(ds)

	report := a.reconciler.Apply(ctx, ds)
	if report == nil { // interrupted
		return ctx.Err()
	}
	return a.sendStatus(ctx, report)
}

// applyTunnel keeps the relay tunnel in line with the desired state: the
// relay to dial and the servers it may reach. Until the relay is known the
// tunnel stays closed and the servers are unreachable.
func (a *Agent) applyTunnel(ds *agentapi.DesiredState) {
	t := a.tunnelClient()
	if t == nil {
		return
	}
	if ds.Relay == nil {
		logrus.Debug("no relay known yet, the servers are unreachable")
	}
	targets := map[string]tunnel.Target{}
	for i := range ds.Servers {
		s := &ds.Servers[i]
		if s.State != agentapi.ServerPresent {
			continue
		}
		if a.cfg.TunnelTarget != nil {
			targets[s.ID] = a.cfg.TunnelTarget(s)
		} else {
			targets[s.ID] = tunnel.Target{Engine: reconcile.EngineAddr(s.ID, s.Port), UI: reconcile.UIAddr(s.ID)}
		}
	}
	t.Apply(ds.Relay, targets)
}

// ensureTunnel loads or creates the tunnel certificate and the client.
func (a *Agent) ensureTunnel() error {
	if a.tunnelClient() != nil {
		return nil
	}
	cert, fp, err := tunnelproto.LoadOrCreateCert(TunnelKeyPath(a.cfg.DataDir), "luanti-hosting-agent "+a.cfg.AgentID)
	if err != nil {
		return err
	}
	c := tunnel.New(cert)
	if a.cfg.TunnelTimings != nil {
		a.cfg.TunnelTimings(c)
	}
	a.mu.Lock()
	a.fingerprint, a.tunnel = fp, c
	a.mu.Unlock()
	logrus.WithField("fingerprint", fp).Info("tunnel certificate loaded")
	return nil
}

func (a *Agent) tunnelClient() *tunnel.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tunnel
}

// sendStatus reports when the report differs from the last one sent, or
// after statusInterval, so the manager sees fresh "last report" times.
func (a *Agent) sendStatus(ctx context.Context, report *agentapi.StatusReport) error {
	b, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if bytes.Equal(b, a.lastReport) && time.Since(a.lastSent) < statusInterval {
		return nil
	}
	if err = a.api.Status(ctx, report); err != nil {
		return fmt.Errorf("%s: %w", describe("sending the status failed", err), err)
	}
	a.lastReport = b
	a.lastSent = time.Now()
	return nil
}

// bootstrap prepares the node itself: the luanti network, with the agent's
// own container attached so the tunnel reaches engines and mtuis by name. It
// is idempotent and runs on every reconcile, so it also repairs a network
// that was removed by hand.
func (a *Agent) bootstrap(ctx context.Context) error {
	if err := a.docker.EnsureNetwork(ctx, docker.NetworkName); err != nil {
		return err
	}
	if a.cfg.Container == "" {
		return nil
	}
	if err := a.docker.ConnectContainer(ctx, docker.NetworkName, a.cfg.Container); err != nil {
		return fmt.Errorf("%w (the agent has to run in a docker container; set AGENT_CONTAINER if its hostname is not its id)", err)
	}
	return nil
}

// describe adds a hint for the answers an admin has to act on.
func describe(msg string, err error) string {
	switch client.StatusCode(err) {
	case http.StatusUnauthorized:
		return msg + ": credentials rejected; the token may be expired or rotated, run the node's current install command"
	case http.StatusForbidden:
		return msg + ": the node is disabled in the manager"
	case http.StatusUpgradeRequired:
		return msg + ": this agent is too old for the manager; it updates itself once the manager names a version, otherwise update its image by hand"
	}
	return msg
}

func nextBackoff(d time.Duration) time.Duration {
	if d == 0 {
		return time.Second
	}
	return min(2*d, maxBackoff)
}

// sleep waits for d and returns false if ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// diskFree returns the bytes available to the agent below dir, or 0.
func diskFree(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
