// Package agent runs on a node: it registers with the manager, sends
// heartbeats and converges the node's docker state towards the desired state.
// It is not in the data path: each server's relay-client container holds the
// tunnel to the relay, so the agent can restart or update while players play.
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
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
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
	servers     []string               // ids of the servers that should run, from the last desired state

	trigger chan struct{} // wakes the reconcile loop early

	healthWritten bool // owned by the heartbeat loop

	// owned by the reconcile loop
	imageWarned bool                   // the relay-client image could not be found, logged once
	desired     *agentapi.DesiredState // last one received, used while the manager is unreachable
	lastReport  []byte
	lastSent    time.Time
}

func New(cfg *Config, version string, d Docker) *Agent {
	return &Agent{
		cfg:     cfg,
		version: version,
		api:     client.New(cfg.ManagerURL),
		docker:  d,
		trigger: make(chan struct{}, 1),
		reconciler: reconcile.New(&reconcile.Config{
			DataDir:          cfg.DataDir,
			EngineImage:      cfg.EngineImage,
			UIImage:          cfg.UIImage,
			MtuiFeatures:     cfg.MtuiFeatures,
			ProvisionGame:    cfg.ProvisionGame,
			Proxy:            cfg.Proxy,
			RelayClientImage: cfg.RelayClientImage,
			TunnelKey:        TunnelKeyPath(cfg.DataDir),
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
	if err = a.ensureTunnelCert(); err != nil {
		return fmt.Errorf("tunnel certificate: %w", err)
	}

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
	servers := a.servers
	a.mu.Unlock()
	req.Tunnel = a.tunnelInfo(servers, time.Now())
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
	var servers []string
	for i := range ds.Servers {
		if ds.Servers[i].State != agentapi.ServerAbsent {
			servers = append(servers, ds.Servers[i].ID)
		}
	}
	a.mu.Lock()
	a.servers = servers
	a.mu.Unlock()
	if ds.Relay == nil {
		logrus.Debug("no relay known yet, the servers are unreachable")
	}

	report := a.reconciler.Apply(ctx, ds)
	if report == nil { // interrupted
		return ctx.Err()
	}
	return a.sendStatus(ctx, report)
}

// ensureTunnelCert loads or creates the node's tunnel certificate, which
// every relay-client of the node presents to the relay.
func (a *Agent) ensureTunnelCert() error {
	_, fp, err := tunnelproto.LoadOrCreateCert(TunnelKeyPath(a.cfg.DataDir), "luanti-hosting-agent "+a.cfg.AgentID)
	if err != nil {
		return err
	}
	a.reconciler.SetTunnelFingerprint(fp)
	a.mu.Lock()
	a.fingerprint = fp
	a.mu.Unlock()
	logrus.WithField("fingerprint", fp).Info("tunnel certificate loaded")
	return nil
}

// tunnelInfo sums up the relay-clients' status files for the heartbeat: the
// node counts as connected while every server's relay-client is connected
// and its status fresh, since the newest of those connections.
func (a *Agent) tunnelInfo(servers []string, now time.Time) *agentapi.TunnelInfo {
	info := &agentapi.TunnelInfo{}
	for _, id := range servers {
		st, err := relayclient.ReadStatus(a.reconciler.RelayClientDir(id))
		if err != nil || !st.Connected || !st.Fresh(now) {
			return &agentapi.TunnelInfo{}
		}
		info.Since = max(info.Since, st.Since)
	}
	info.Connected = len(servers) > 0
	return info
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

// bootstrap prepares the node itself: the luanti network the servers'
// containers join, and the image of the relay-clients. It is idempotent and
// runs on every reconcile, so it also repairs a network that was removed by hand.
func (a *Agent) bootstrap(ctx context.Context) error {
	if err := a.docker.EnsureNetwork(ctx, docker.NetworkName); err != nil {
		return err
	}
	a.resolveRelayClientImage(ctx)
	return nil
}

// resolveRelayClientImage makes the relay-clients run the image id of the
// agent's own container, unless RELAY_CLIENT_IMAGE names one. The id is
// present locally, so nothing is pulled, and a moving tag cannot drift.
// Until it is known the servers report an error.
func (a *Agent) resolveRelayClientImage(ctx context.Context) {
	if a.reconciler.RelayClientImage() != "" || a.cfg.Container == "" {
		return
	}
	info, err := a.docker.Inspect(ctx, a.cfg.Container)
	if err != nil || info == nil || info.ImageID == "" {
		if !a.imageWarned {
			logrus.WithError(err).WithField("container", a.cfg.Container).Warn(
				"cannot find the agent's own image for the relay-clients (set AGENT_CONTAINER if the hostname is not the container id, or RELAY_CLIENT_IMAGE)")
			a.imageWarned = true
		}
		return
	}
	a.reconciler.SetRelayClientImage(info.ImageID)
	logrus.WithField("image", info.ImageID).Info("relay-clients run the agent's image")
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
