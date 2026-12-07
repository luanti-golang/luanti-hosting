package reconcile

import (
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/stretchr/testify/assert"
)

func testServer() *agentapi.DesiredServer {
	return &agentapi.DesiredServer{
		ID: "0b1e8a3c-5f2d-4c1e-9a7b-123456789abc", FQDN: "world.luanti.example", Port: 30001,
		EngineVersion: "5.12.0", UIVersion: "1.80", JWTKey: "jwt", MtuiModKey: "modkey", Admin: "alice", State: agentapi.ServerPresent,
	}
}

// TestSpecHashesStable pins the hashes of the engine and mtui specs: an agent
// update that changes them recreates every engine and mtui on every node.
// Fields added to docker.ContainerSpec or docker.Mount must stay out of the
// JSON when unset (omitempty, or "-").
func TestSpecHashesStable(t *testing.T) {
	r := New(&Config{DataDir: "/data", EngineImage: "luanti", UIImage: "mtui", MtuiFeatures: "api", ProvisionGame: "https://example.com/game"}, nil)
	assert.Equal(t, "2c9861f71b3b654f", specHash(r.engineSpec(testServer())))
	assert.Equal(t, "d3e01bd8fd67afad", specHash(r.uiSpec(testServer())))
}

// TestRelayClientHash: the relay-client's hash follows the Revision, not the image.
func TestRelayClientHash(t *testing.T) {
	r := New(&Config{DataDir: "/data", RelayClientImage: "sha256:agent1", TunnelKey: "/data/agent/tunnel.key"}, nil)
	r.SetTunnelFingerprint("fp")
	spec := r.relayClientSpec(testServer())
	h := specHash(spec)

	spec.Image = "sha256:agent2"
	assert.Equal(t, h, specHash(spec), "a new agent image keeps the relay-client")

	spec.HashImage = "relay-client-rev-999"
	assert.NotEqual(t, h, specHash(spec), "a new Revision recreates it")
}
