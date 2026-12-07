// Package relay runs on a host with a public address: it registers with the
// manager, accepts the tunnels of the agents behind it and forwards game
// traffic (UDP) and mtui traffic (HTTP, behind Traefik) to them.
package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/client"
	"github.com/luanti-hosting/luanti-hosting/relay/httpproxy"
	"github.com/luanti-hosting/luanti-hosting/relay/traefik"
	"github.com/luanti-hosting/luanti-hosting/relay/tunnel"
	"github.com/luanti-hosting/luanti-hosting/relay/udp"
	"github.com/luanti-hosting/luanti-hosting/relay/updater"
	"github.com/luanti-hosting/luanti-hosting/selfupdate"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/sirupsen/logrus"
)

const (
	maxBackoff = 5 * time.Minute
	// a status report goes out when something other than the byte counters
	// changed, and at least this often
	statusInterval = time.Minute
)

type Relay struct {
	cfg     *Config
	version string
	api     *client.Client

	cert        *tls.Certificate
	fingerprint string

	tunnel  *tunnel.Server
	udp     *udp.Forwarder
	proxy   *httpproxy.Proxy
	traefik *traefik.Provider

	mu       sync.Mutex
	revision int64 // last desired revision the manager announced
	trigger  chan struct{}

	healthWritten bool // owned by the heartbeat loop

	// the addresses reported to the manager and when they were last
	// discovered; owned by registration, then by the heartbeat loop
	ipv4, ipv6   string
	discoveredAt time.Time

	// owned by the reconcile loop
	desired     *agentapi.RelayDesiredState
	tunnelPort  int // the port last asked of the tunnel server
	tunnelErr   error
	httpServers []*http.Server
	httpErr     error
	traefikErr  error // writing TRAEFIK_FILE failed
	lastReport  []byte
	lastSent    time.Time
}

func New(cfg *Config, version string) *Relay {
	r := &Relay{
		cfg:     cfg,
		version: version,
		api:     client.New(cfg.ManagerURL),
		trigger: make(chan struct{}, 1),
		traefik: traefik.NewProvider(cfg.Traefik, cfg.TraefikFile),
		ipv4:    cfg.PublicIPv4,
		ipv6:    cfg.PublicIPv6,
	}
	return r
}

// Fingerprint is the relay's tunnel certificate fingerprint, known after Run started.
func (r *Relay) Fingerprint() string { return r.fingerprint }

// Run loads or creates the tunnel certificate, registers if needed, then
// heartbeats and reconciles until ctx ends.
func (r *Relay) Run(ctx context.Context) error {
	cert, fp, err := tunnelproto.LoadOrCreateCert(TunnelKeyPath(r.cfg.DataDir), "luanti-hosting-relay "+r.cfg.RelayID)
	if err != nil {
		return fmt.Errorf("tunnel certificate: %w", err)
	}
	r.cert, r.fingerprint = cert, fp
	logrus.WithField("fingerprint", fp).Info("tunnel certificate loaded")

	creds, err := r.ensureRegistered(ctx)
	if err != nil {
		return err
	}
	r.api.SetCredentials(creds.RelayID, creds.Secret)

	r.tunnel = tunnel.New(cert, func(nodeID, serverID string, session uint32, payload []byte) {
		r.udp.FromAgent(nodeID, serverID, session, payload)
	})
	r.udp = udp.New(r.tunnel)
	r.udp.SetPublished(r.cfg.PublishedUDPPorts)
	r.proxy = httpproxy.New(r.tunnel)
	defer func() {
		for _, s := range r.httpServers {
			s.Close()
		}
		r.proxy.Close()
		r.udp.Close()
		r.tunnel.Close()
	}()
	r.ensureTunnel(r.cfg.TunnelPort)
	r.ensureHTTP()

	var wg sync.WaitGroup
	wg.Go(func() { r.heartbeatLoop(ctx) })
	wg.Go(func() { r.reconcileLoop(ctx) })
	if r.cfg.UpdateInterval > 0 {
		wg.Go(func() { r.updateLoop(ctx) })
	}
	wg.Wait()
	return nil
}

func (r *Relay) ensureRegistered(ctx context.Context) (*Credentials, error) {
	creds, err := LoadCredentials(r.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if creds.usableFor(r.cfg) {
		logrus.Debug("using stored relay credentials")
		return creds, nil
	}
	if r.cfg.RelayToken == "" {
		return nil, errors.New("not registered yet and RELAY_TOKEN is empty: run the compose file from the manager")
	}
	var backoff time.Duration
	for {
		creds, err = r.register(ctx)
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

func (r *Relay) register(ctx context.Context) (*Credentials, error) {
	r.maybeDiscoverIPs(ctx)
	resp, err := r.api.Register(ctx, &agentapi.RelayRegisterRequest{
		RelayID:               r.cfg.RelayID,
		RegistrationToken:     r.cfg.RelayToken,
		RelayVersion:          r.version,
		PublicIPv4:            r.ipv4,
		PublicIPv6:            r.ipv6,
		TunnelCertFingerprint: r.fingerprint,
	})
	if err != nil {
		return nil, err
	}
	creds := &Credentials{
		RelayID:                 r.cfg.RelayID,
		Secret:                  resp.RelaySecret,
		RegistrationTokenSHA256: tokenFingerprint(r.cfg.RelayToken),
	}
	if err = SaveCredentials(r.cfg.DataDir, creds); err != nil {
		return nil, fmt.Errorf("registered, but saving the credentials failed (rotate the relay's token in the manager): %w", err)
	}
	logrus.WithField("relay_id", creds.RelayID).Info("registered with the manager")
	return creds, nil
}

func (r *Relay) heartbeatLoop(ctx context.Context) {
	var backoff time.Duration
	for {
		wait := r.cfg.HeartbeatInterval
		if err := r.heartbeat(ctx); err != nil {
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

func (r *Relay) heartbeat(ctx context.Context) error {
	r.maybeDiscoverIPs(ctx)
	req := &agentapi.RelayHeartbeatRequest{
		RelayVersion:          r.version,
		PublicIPv4:            r.ipv4,
		PublicIPv6:            r.ipv6,
		TunnelCertFingerprint: r.fingerprint,
	}
	if st := updater.ReadStatus(r.cfg.DataDir); st != nil {
		req.RelayImage, req.Update = st.Image, st.Update
	}
	resp, err := r.api.Heartbeat(ctx, req)
	if err != nil {
		return err
	}
	if !r.healthWritten {
		// the manager accepts this relay: an update to it succeeded
		if err := selfupdate.WriteHealth(updater.HealthPath(r.cfg.DataDir), r.version); err != nil {
			logrus.WithError(err).Warn("writing the update health marker failed")
		} else {
			r.healthWritten = true
		}
	}
	r.mu.Lock()
	changed := resp.DesiredRevision != r.revision
	r.revision = resp.DesiredRevision
	r.mu.Unlock()
	if changed {
		logrus.WithField("revision", resp.DesiredRevision).Debug("desired revision changed")
		select {
		case r.trigger <- struct{}{}:
		default:
		}
	}
	return nil
}

func (r *Relay) reconcileLoop(ctx context.Context) {
	t := time.NewTicker(r.cfg.PollInterval)
	defer t.Stop()
	for {
		if err := r.reconcile(ctx); err != nil && ctx.Err() == nil {
			logrus.WithError(err).Error("reconcile failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.trigger:
		}
	}
}

// reconcile applies the desired state: the tunnel endpoint and the accepted
// agents, the UDP listeners and the HTTP routes. Without the manager it keeps
// applying the last state it got.
func (r *Relay) reconcile(ctx context.Context) error {
	ds, err := r.api.DesiredState(ctx)
	if err != nil {
		if r.desired == nil {
			return fmt.Errorf("fetching the desired state: %w", err)
		}
		logrus.WithError(err).Warn(describe("fetching the desired state failed, applying the last one", err))
		ds = r.desired
	}
	if r.desired == nil || ds.Revision != r.desired.Revision {
		logrus.WithFields(logrus.Fields{
			"revision": ds.Revision, "nodes": len(ds.Nodes), "udp_routes": len(ds.UDPRoutes), "http_routes": len(ds.HTTPRoutes),
		}).Info("applying desired state")
	}
	r.desired = ds

	report := r.apply(ds)
	return r.sendStatus(ctx, report)
}

func (r *Relay) apply(ds *agentapi.RelayDesiredState) *agentapi.RelayStatusReport {
	port := ds.TunnelPort
	if port == 0 {
		port = r.cfg.TunnelPort
	}
	// a tunnel port the container does not publish cannot be reached: keep
	// the published one open and report the difference on every route
	var tunnelErr error
	if pub := r.cfg.PublishedTunnelPort; pub != 0 && port != pub {
		tunnelErr = fmt.Errorf("tunnel port %d is not published by the relay's compose file (it publishes %d)", port, pub)
		port = pub
	}
	r.ensureTunnel(port)
	if tunnelErr == nil {
		tunnelErr = r.tunnelErr
	}
	r.tunnel.SetNodes(ds.Nodes)
	r.tunnel.SetServers(routedServers(ds))
	routes := r.udp.Apply(ds.UDPRoutes)
	r.proxy.SetRoutes(ds.HTTPRoutes)
	if err := r.traefik.SetRoutes(ds.HTTPRoutes); err != nil {
		if r.traefikErr == nil || r.traefikErr.Error() != err.Error() {
			logrus.WithError(err).WithField("file", r.cfg.TraefikFile).Error("updating traefik's config failed")
		}
		r.traefikErr = err
	} else {
		r.traefikErr = nil
	}
	r.ensureHTTP()

	hasHTTP := map[string]bool{}
	for _, h := range ds.HTTPRoutes {
		hasHTTP[h.ServerID] = true
	}
	for i := range routes {
		rt := &routes[i]
		switch {
		case tunnelErr != nil:
			rt.State, rt.Message = "ERROR", tunnelErr.Error()
		case rt.State == "OK" && hasHTTP[rt.ServerID] && r.httpErr != nil:
			rt.State, rt.Message = "ERROR", r.httpErr.Error()
		case rt.State == "OK" && hasHTTP[rt.ServerID] && r.traefikErr != nil:
			rt.State, rt.Message = "ERROR", r.traefikErr.Error()
		}
	}
	return &agentapi.RelayStatusReport{
		RevisionApplied: ds.Revision,
		Nodes:           r.tunnel.Status(),
		Routes:          routes,
	}
}

// routedServers maps every server with a route to the node it runs on: the
// servers a node's relay-clients may claim.
func routedServers(ds *agentapi.RelayDesiredState) map[string]string {
	m := map[string]string{}
	for _, rt := range ds.UDPRoutes {
		m[rt.ServerID] = rt.NodeID
	}
	for _, rt := range ds.HTTPRoutes {
		m[rt.ServerID] = rt.NodeID
	}
	return m
}

// ensureTunnel (re)opens the tunnel endpoint when the wanted port changed or
// the last attempt failed.
func (r *Relay) ensureTunnel(port int) {
	if port == r.tunnelPort && r.tunnelErr == nil {
		return
	}
	r.tunnelPort = port
	r.tunnelErr = r.tunnel.Listen(port)
	if r.tunnelErr != nil {
		logrus.WithError(r.tunnelErr).WithField("port", port).Error("opening the tunnel endpoint failed")
	}
}

// ensureHTTP starts the listeners for Traefik: the proxy and the provider
// endpoint. A failed one is tried again on the next reconcile.
func (r *Relay) ensureHTTP() {
	if r.httpServers != nil {
		return
	}
	var servers []*http.Server
	for _, l := range []struct {
		addr    string
		handler http.Handler
	}{{r.cfg.HTTPListen, r.proxy}, {r.cfg.TraefikListen, r.traefik}} {
		ln, err := net.Listen("tcp", l.addr)
		if err != nil {
			for _, s := range servers {
				s.Close()
			}
			r.httpErr = fmt.Errorf("http listener: %w", err)
			logrus.WithError(err).WithField("addr", l.addr).Error("opening an http listener failed")
			return
		}
		s := &http.Server{Handler: l.handler, ReadHeaderTimeout: 30 * time.Second}
		go func() { _ = s.Serve(ln) }()
		servers = append(servers, s)
		logrus.WithField("addr", ln.Addr().String()).Info("http listener open")
	}
	r.httpServers, r.httpErr = servers, nil
}

// sendStatus reports when something other than the byte counters changed,
// or after statusInterval.
func (r *Relay) sendStatus(ctx context.Context, report *agentapi.RelayStatusReport) error {
	cmp := *report
	cmp.Nodes = make([]agentapi.TunnelState, len(report.Nodes))
	for i, n := range report.Nodes {
		n.RxBytes, n.TxBytes = 0, 0
		cmp.Nodes[i] = n
	}
	b, err := json.Marshal(&cmp)
	if err != nil {
		return err
	}
	if bytes.Equal(b, r.lastReport) && time.Since(r.lastSent) < statusInterval {
		return nil
	}
	if err = r.api.Status(ctx, report); err != nil {
		return fmt.Errorf("%s: %w", describe("sending the status failed", err), err)
	}
	r.lastReport = b
	r.lastSent = time.Now()
	return nil
}

// describe adds a hint for the answers an admin has to act on.
func describe(msg string, err error) string {
	switch client.StatusCode(err) {
	case http.StatusUnauthorized:
		return msg + ": credentials rejected; the token may be expired or rotated, use the relay's current compose file"
	case http.StatusForbidden:
		return msg + ": the relay is disabled in the manager"
	case http.StatusUpgradeRequired:
		return msg + ": this relay is too old for the manager; its updater updates it once the manager names a version, otherwise update its image by hand"
	}
	return msg
}

// updateLoop passes the version the manager wants on to the updater sidecar,
// which replaces the relay's container. The relay itself has no docker socket.
func (r *Relay) updateLoop(ctx context.Context) {
	wait := min(10*time.Second, r.cfg.UpdateInterval)
	for sleep(ctx, wait) {
		wait = r.cfg.UpdateInterval
		info, err := r.api.Update(ctx)
		if err != nil {
			logrus.WithError(err).Warn(describe("asking for updates failed", err))
			continue
		}
		if info.Version != "" && !agentapi.ValidUpdateVersion(info.Version) {
			logrus.WithField("version", info.Version).Warn("the manager named an invalid version")
			continue
		}
		if err = updater.WriteDesired(r.cfg.DataDir, info.Version); err != nil {
			logrus.WithError(err).Error("recording the desired version failed")
		}
	}
}

func nextBackoff(d time.Duration) time.Duration {
	if d == 0 {
		return time.Second
	}
	return min(2*d, maxBackoff)
}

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
