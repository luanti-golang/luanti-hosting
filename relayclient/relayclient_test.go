package relayclient_test

import (
	"context"
	"crypto/tls"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	relaytunnel "github.com/luanti-hosting/luanti-hosting/relay/tunnel"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/luanti-hosting/luanti-hosting/relayclient/tunnel"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type relay struct {
	srv *relaytunnel.Server
	fp  string
}

func newRelay(t *testing.T, nodeFP string) *relay {
	cert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	srv := relaytunnel.New(cert, nil)
	require.NoError(t, srv.Listen(0))
	t.Cleanup(func() { srv.Close() })
	srv.SetNodes([]agentapi.RelayNode{{NodeID: "n1", CertFingerprint: nodeFP}})
	srv.SetServers(map[string]string{"s1": "n1"})
	return &relay{srv: srv, fp: tunnelproto.Fingerprint(cert.Certificate[0])}
}

func (r *relay) desired() *agentapi.DesiredRelay {
	return &agentapi.DesiredRelay{Endpoint: "127.0.0.1:" + strconv.Itoa(r.srv.Port()), CertFingerprint: r.fp}
}

func (r *relay) connected() bool {
	st := r.srv.Status()
	return len(st) == 1 && st[0].Connected
}

// start runs a relay-client on dir until the test ends.
func start(t *testing.T, dir, keyFile, fp string) {
	r := &relayclient.Runner{
		Dir: dir, KeyFile: keyFile, Fingerprint: fp,
		PollInterval:   10 * time.Millisecond,
		StatusInterval: 50 * time.Millisecond,
		Timings: func(c *tunnel.Client) {
			c.MinBackoff = 10 * time.Millisecond
			c.MaxBackoff = 50 * time.Millisecond
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func status(t *testing.T, dir string) relayclient.Status {
	st, err := relayclient.ReadStatus(dir)
	if err != nil {
		return relayclient.Status{}
	}
	return *st
}

func TestRelayClient(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "relay-client")
	keyFile := filepath.Join(t.TempDir(), "tunnel.key")
	_, fp, err := tunnelproto.LoadOrCreateCert(keyFile, "node")
	require.NoError(t, err)
	r1, r2 := newRelay(t, fp), newRelay(t, fp)
	start(t, dir, keyFile, fp)

	// nothing to do yet: the status says why
	require.Eventually(t, func() bool { return status(t, dir).Updated > 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, status(t, dir).Error, "desired.json")
	assert.False(t, status(t, dir).Connected)

	// no relay known yet
	d := &relayclient.Desired{ServerID: "s1", Engine: "127.0.0.1:1", UI: "127.0.0.1:1"}
	require.NoError(t, relayclient.WriteDesired(dir, d))
	require.Eventually(t, func() bool { return status(t, dir).Error == "no relay known yet" }, 5*time.Second, 10*time.Millisecond)

	// the relay arrives: connected, with the server claimed
	d.Relay = r1.desired()
	require.NoError(t, relayclient.WriteDesired(dir, d))
	require.Eventually(t, func() bool { return status(t, dir).Connected && r1.connected() }, 5*time.Second, 10*time.Millisecond)
	st := status(t, dir)
	assert.Positive(t, st.Since)
	assert.Empty(t, st.Error)
	assert.True(t, st.Fresh(time.Now()))

	// the status is rewritten while nothing changes, so the agent sees it alive
	before := st.Updated
	require.Eventually(t, func() bool { return status(t, dir).Updated > before }, 3*time.Second, 50*time.Millisecond)

	// the node moves to another relay
	d.Relay = r2.desired()
	require.NoError(t, relayclient.WriteDesired(dir, d))
	require.Eventually(t, func() bool { return r2.connected() && !r1.connected() }, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return status(t, dir).Connected }, 5*time.Second, 10*time.Millisecond)

	// the relay stops routing the server to the node: disconnected, with the reason
	r2.srv.SetServers(map[string]string{})
	require.Eventually(t, func() bool { return status(t, dir).Error == tunnelproto.ClaimRejected.Error() }, 5*time.Second, 10*time.Millisecond)
	assert.False(t, status(t, dir).Connected)

	// the relay disappears from the desired state: the tunnel closes
	r2.srv.SetServers(map[string]string{"s1": "n1"})
	d.Relay = nil
	require.NoError(t, relayclient.WriteDesired(dir, d))
	require.Eventually(t, func() bool { return status(t, dir).Error == "no relay known yet" }, 5*time.Second, 10*time.Millisecond)
	assert.False(t, r2.connected())
}

func TestRelayClientKey(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "tunnel.key")
	other := filepath.Join(t.TempDir(), "other.key")
	_, fp, err := tunnelproto.LoadOrCreateCert(other, "node")
	require.NoError(t, err)
	r := newRelay(t, fp)
	require.NoError(t, relayclient.WriteDesired(dir, &relayclient.Desired{ServerID: "s1", Relay: r.desired()}))
	start(t, dir, keyFile, fp)

	// the key is not there yet
	require.Eventually(t, func() bool { return status(t, dir).Error != "" }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, status(t, dir).Error, "tunnel key")

	// a key with another certificate than the agent expects
	_, _, err = tunnelproto.LoadOrCreateCert(keyFile, "node")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return strings.Contains(status(t, dir).Error, "the agent expects") }, 5*time.Second, 10*time.Millisecond)

	// the right key: connected without a new desired state
	b, err := os.ReadFile(other)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyFile, b, 0o600))
	require.Eventually(t, func() bool { return status(t, dir).Connected && r.connected() }, 5*time.Second, 10*time.Millisecond)
}

func TestRelayClientRelayTooOld(t *testing.T) {
	// a relay from before v2: no ALPN, a hello and nothing else
	relayCert, err := tunnelproto.GenerateCert("relay")
	require.NoError(t, err)
	cfg := tunnelproto.ServerTLSConfig(relayCert, func(string) error { return nil })
	cfg.NextProtos = nil
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	require.NoError(t, err)
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			h, _ := tunnelproto.NewHello()
			_ = tunnelproto.WriteHello(c, h)
			go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
		}
	}()

	dir := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "tunnel.key")
	_, _, err = tunnelproto.LoadOrCreateCert(keyFile, "node")
	require.NoError(t, err)
	require.NoError(t, relayclient.WriteDesired(dir, &relayclient.Desired{ServerID: "s1", Relay: &agentapi.DesiredRelay{
		Endpoint: ln.Addr().String(), CertFingerprint: tunnelproto.Fingerprint(relayCert.Certificate[0]),
	}}))
	start(t, dir, keyFile, "")
	require.Eventually(t, func() bool {
		return status(t, dir).Error == "relay too old for relay-client (tunnel v1)"
	}, 5*time.Second, 10*time.Millisecond)
}

func TestWriteDesiredOnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	d := &relayclient.Desired{ServerID: "s1", Engine: "engine:30000", UI: "mtui:8080"}
	require.NoError(t, relayclient.WriteDesired(dir, d))
	path := filepath.Join(dir, relayclient.DesiredFile)
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(path, old, old))
	require.NoError(t, relayclient.WriteDesired(dir, d))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.WithinDuration(t, old, fi.ModTime(), time.Second, "unchanged content is not rewritten")

	d.Engine = "engine:30001"
	require.NoError(t, relayclient.WriteDesired(dir, d))
	fi, err = os.Stat(path)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), fi.ModTime(), 5*time.Second)
	assert.Equal(t, os.FileMode(0o644), fi.Mode().Perm())
}
