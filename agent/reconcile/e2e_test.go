//go:build e2e

package reconcile_test

// End-to-end test of the reconciler against the real docker daemon and the
// real engine, mtui and agent images. It needs root (the world dir is chowned
// to the engine's user), to run in a container (it attaches itself to the
// luanti network and reaches mtui and the engine by name), the data dir at the
// same path inside and out, and an agent image for the relay-client:
//
//	docker build -f Dockerfile.agent -t luanti-hosting-agent:dev .
//	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock \
//	  -v /tmp/lh-e2e:/tmp/lh-e2e -v "$PWD":/src -w /src -e E2E_DATA_DIR=/tmp/lh-e2e \
//	  -e E2E_RELAY_CLIENT_IMAGE=luanti-hosting-agent:dev \
//	  golang:1.26 go test -tags e2e -run TestE2E -v ./agent/reconcile/

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agent/reconcile"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestE2E(t *testing.T) {
	dataDir := os.Getenv("E2E_DATA_DIR")
	if dataDir == "" {
		t.Skip("E2E_DATA_DIR not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	d, err := docker.New()
	require.NoError(t, err)
	defer d.Close()
	require.NoError(t, d.EnsureNetwork(ctx, docker.NetworkName))
	self, err := os.Hostname()
	require.NoError(t, err)
	require.NoError(t, d.ConnectContainer(ctx, docker.NetworkName, self), "the test runs in a container")

	keyFile := filepath.Join(dataDir, "agent", "tunnel.key")
	_, fp, err := tunnelproto.LoadOrCreateCert(keyFile, "e2e")
	require.NoError(t, err)
	r := reconcile.New(&reconcile.Config{
		DataDir:          dataDir,
		EngineImage:      "ghcr.io/luanti-org/luanti",
		UIImage:          "ghcr.io/luanti-golang/mtui",
		MtuiFeatures:     "api,luashell,modmanagement,minetest_config,signup",
		RelayClientImage: envOr("E2E_RELAY_CLIENT_IMAGE", "luanti-hosting-agent:dev"),
		TunnelKey:        keyFile,
	}, d)
	r.SetTunnelFingerprint(fp)

	id := fmt.Sprintf("e2e00000-0000-0000-0000-%012d", time.Now().Unix())
	port := 30777
	ds := &agentapi.DesiredState{Revision: 1, Servers: []agentapi.DesiredServer{{
		ID: id, Port: port, EngineVersion: envOr("E2E_ENGINE_VERSION", "5.17.0"), UIVersion: envOr("E2E_UI_VERSION", "latest"),
		JWTKey: "e2e-jwt-key-0123456789", MtuiModKey: "e2e-mod-key", Admin: "admin", State: agentapi.ServerPresent,
	}}}
	defer func() {
		// always clean up
		d.Remove(context.Background(), reconcile.EngineName(id))
		d.Remove(context.Background(), reconcile.UIName(id))
		d.Remove(context.Background(), reconcile.RelayClientName(id))
		os.RemoveAll(filepath.Join(dataDir, "servers", id))
	}()

	// 1. fresh server: mtui comes up, no engine
	st := r.Apply(ctx, ds).Servers[0]
	require.Equal(t, agentapi.ServerSetup, st.State, st.Message)
	assert.Eventually(t, func() bool {
		resp, err := http.Get("http://" + reconcile.UIAddr(id) + "/")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	}, time.Minute, time.Second, "mtui answers on the luanti network")

	// the relay-client runs and, without a relay, reports why it has no tunnel
	assert.Eventually(t, func() bool {
		st, err := relayclient.ReadStatus(r.RelayClientDir(id))
		return err == nil && st.Error == "no relay known yet"
	}, time.Minute, time.Second, "the relay-client reports its status")

	// 2. a game appears in world/game (as mtui would install it): the engine starts and stays up
	world := filepath.Join(dataDir, "servers", id, "world")
	mod := filepath.Join(world, "game", "mods", "e2e")
	require.NoError(t, os.MkdirAll(mod, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(world, "game", "game.conf"), []byte("title = E2E\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(mod, "mod.conf"), []byte("name = e2e\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(mod, "init.lua"), []byte(`core.log("action", "e2e game loaded")`+"\n"), 0o644))

	st = r.Apply(ctx, ds).Servers[0]
	require.NotNil(t, st.Engine)
	time.Sleep(10 * time.Second)
	st = r.Apply(ctx, ds).Servers[0]
	assert.Equal(t, agentapi.ServerRunning, st.State, st.Message)
	assert.Equal(t, 0, st.Engine.Restarts, "the engine does not crash-loop")

	log, err := os.ReadFile(filepath.Join(world, "debug.txt"))
	require.NoError(t, err)
	assert.Contains(t, string(log), "e2e game loaded", "the engine loaded the embedded game")
	assert.FileExists(t, filepath.Join(world, "map.sqlite"), "the engine can write the world")

	// the engine answers a client handshake on the server's port, by name on
	// the luanti network (scripts/luanti-probe.py sends the same packet)
	conn, err := net.Dial("udp", reconcile.EngineAddr(id, port))
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Write([]byte{0x4f, 0x45, 0x74, 0x03, 0x00, 0x00, 0x00, 0x01})
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	require.NoError(t, err, "the engine answers")
	assert.GreaterOrEqual(t, n, 14)
	assert.Equal(t, []byte{0x00, 0x01}, buf[10:12], "SET_PEER_ID")

	// 3. removal with purge
	ds.Servers[0].State = agentapi.ServerAbsent
	ds.Servers[0].PurgeData = true
	st = r.Apply(ctx, ds).Servers[0]
	assert.Equal(t, agentapi.ServerRemoved, st.State, st.Message)
	assert.NoDirExists(t, filepath.Join(dataDir, "servers", id))
	info, err := d.Inspect(ctx, reconcile.UIName(id))
	require.NoError(t, err)
	assert.Nil(t, info)
}
