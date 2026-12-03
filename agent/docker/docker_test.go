package docker_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDocker runs against the local docker daemon and skips without one.
func TestDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	d, err := docker.New()
	require.NoError(t, err)
	defer d.Close()
	v, err := d.Version(ctx)
	if err != nil {
		t.Skipf("no docker daemon: %v", err)
	}
	assert.NotEmpty(t, v)

	name := fmt.Sprintf("luanti-hosting-test-%d", time.Now().UnixNano())
	defer d.RemoveNetwork(context.Background(), name)
	require.NoError(t, d.EnsureNetwork(ctx, name))
	require.NoError(t, d.EnsureNetwork(ctx, name), "idempotent")
	require.NoError(t, d.RemoveNetwork(ctx, name))
	require.NoError(t, d.RemoveNetwork(ctx, name), "missing is fine")

	_, err = d.ListManaged(ctx)
	assert.NoError(t, err)
}
