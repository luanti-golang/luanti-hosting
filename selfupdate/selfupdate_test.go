package selfupdate

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSuccessorSpec(t *testing.T) {
	old := &container.InspectResponse{
		ID:   "0123456789abcdef0123",
		Name: "/luanti-agent",
		Config: &container.Config{
			Hostname:   "0123456789ab",
			Image:      "ghcr.io/org/agent:1.0",
			Env:        []string{"PATH=/usr/bin", "MANAGER_URL=https://m", "HOSTNAME=0123456789ab"},
			Entrypoint: []string{"/agent"},
			Cmd:        nil,
			Labels:     map[string]string{"org.opencontainers.image.version": "1.0", "com.docker.compose.service": "relay"},
		},
		HostConfig: &container.HostConfig{
			Binds:         []string{"/var/run/docker.sock:/var/run/docker.sock", "/data:/data"},
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			NetworkMode:   "bridge",
		},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
			"bridge": {},
			"luanti": {Aliases: []string{"0123456789ab", "agent"}, EndpointID: "e1"},
		}},
	}
	spec := successorSpec(old, "luanti-agent", "ghcr.io/org/agent:1.1",
		[]string{"PATH=/usr/bin"}, []string{"/agent"}, nil, map[string]string{"org.opencontainers.image.version": "1.0"})

	assert.Equal(t, "luanti-agent", spec.Name)
	assert.Equal(t, "ghcr.io/org/agent:1.1", spec.Config.Image)
	assert.Equal(t, "", spec.Config.Hostname, "the derived hostname is not copied")
	assert.Equal(t, []string{"MANAGER_URL=https://m"}, spec.Config.Env, "only the env the container itself set")
	assert.Nil(t, spec.Config.Entrypoint, "the new image's entrypoint applies")
	assert.Equal(t, map[string]string{"com.docker.compose.service": "relay"}, spec.Config.Labels)
	assert.Equal(t, old.HostConfig.Binds, spec.HostConfig.Binds)
	assert.Equal(t, container.RestartPolicyUnlessStopped, spec.HostConfig.RestartPolicy.Name)
	require.Contains(t, spec.NetworkingConfig.EndpointsConfig, "luanti")
	assert.Equal(t, []string{"agent"}, spec.NetworkingConfig.EndpointsConfig["luanti"].Aliases)
	assert.Empty(t, spec.NetworkingConfig.EndpointsConfig["luanti"].EndpointID)
	assert.Contains(t, spec.NetworkingConfig.EndpointsConfig, "bridge")
	// the old container's config is untouched
	assert.Equal(t, "ghcr.io/org/agent:1.0", old.Config.Image)
	assert.Len(t, old.Config.Env, 3)
}

func TestHealthMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent", "health.json")
	assert.False(t, Healthy(path, time.Now()), "no marker")
	require.NoError(t, WriteHealth(path, "1.1"))
	assert.True(t, Healthy(path, processStart), "written by a process of this container")
	assert.False(t, Healthy(path, time.Now().Add(time.Minute)), "left by a process before the container started")
	assert.False(t, Healthy(path, time.Time{}))
}

func TestResultFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	assert.Nil(t, ReadResult(path))
	require.NoError(t, writeResult(path, &Result{Target: "r:1", Message: "boom"}))
	r := ReadResult(path)
	require.NotNil(t, r)
	assert.False(t, r.OK)
	assert.Equal(t, "boom", r.Message)
	assert.NotZero(t, r.Time)
}
