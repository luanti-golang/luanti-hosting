//go:build e2e

// End-to-end tests against the real docker daemon:
//
//	go test -tags e2e ./selfupdate/
//
// They pull alpine images, build a small image with the relay binary (which
// has the self-update command) and create and remove containers named
// lh-selfupdate-*.
package selfupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var sleeper = []string{"sh", "-c", "trap 'exit 0' TERM; sleep 3600 & wait"}

const (
	oldAlpine = "alpine:3.22"
	newAlpine = "alpine:3.23"
	testRepo  = "lh-selfupdate-test"
)

func setupDocker(t *testing.T) *Docker {
	d, err := New()
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	require.NoError(t, d.Pull(ctx, oldAlpine))
	require.NoError(t, d.Pull(ctx, newAlpine))
	return d
}

// runSleeper starts a container that only sleeps (and stops at SIGTERM), with
// a restart policy and a label, as the agent's container has.
func runSleeper(t *testing.T, d *Docker, name, image string, binds []string) string {
	return runSleeperIn(t, d, name, image, binds, "")
}

func runSleeperIn(t *testing.T, d *Docker, name, image string, binds []string, networkMode string) string {
	ctx := context.Background()
	_ = d.remove(ctx, name)
	_ = d.remove(ctx, backupName(name))
	res, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:      image,
			Entrypoint: sleeper,
			Env:        []string{"MANAGER_URL=https://hosting.example"},
			Labels:     map[string]string{"test": name},
		},
		HostConfig: &container.HostConfig{
			Binds:         binds,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			NetworkMode:   container.NetworkMode(networkMode),
		},
	})
	require.NoError(t, err)
	require.NoError(t, d.start(ctx, res.ID))
	t.Cleanup(func() {
		_ = d.remove(context.Background(), name)
		_ = d.remove(context.Background(), backupName(name))
	})
	return res.ID
}

func TestReplaceE2E(t *testing.T) {
	d := setupDocker(t)
	ctx := context.Background()
	name := "lh-selfupdate-replace"
	oldID := runSleeper(t, d, name, oldAlpine, nil)

	// success: same name and settings, new image, the old one is gone
	require.NoError(t, d.Replace(ctx, &ReplaceOptions{ContainerID: oldID, Name: name, Image: newAlpine}))
	cur, err := d.Inspect(ctx, name)
	require.NoError(t, err)
	require.NotNil(t, cur)
	assert.NotEqual(t, oldID, cur.ID)
	assert.Equal(t, newAlpine, cur.Config.Image)
	assert.True(t, cur.State.Running)
	assert.Equal(t, sleeper, []string(cur.Config.Entrypoint))
	assert.Contains(t, cur.Config.Env, "MANAGER_URL=https://hosting.example")
	assert.Equal(t, name, cur.Config.Labels["test"])
	assert.Equal(t, container.RestartPolicyUnlessStopped, cur.HostConfig.RestartPolicy.Name)
	gone, err := d.Inspect(ctx, oldID)
	require.NoError(t, err)
	assert.Nil(t, gone)

	// running again is a no-op
	require.NoError(t, d.Replace(ctx, &ReplaceOptions{ContainerID: cur.ID, Name: name, Image: newAlpine}))

	// failure: the successor never writes its health marker, the old
	// container comes back under its name
	err = d.Replace(ctx, &ReplaceOptions{
		ContainerID: cur.ID, Name: name, Image: oldAlpine,
		HealthFile: filepath.Join(t.TempDir(), "never.json"), HealthTimeout: 3 * time.Second,
	})
	require.Error(t, err)
	back, err := d.Inspect(ctx, name)
	require.NoError(t, err)
	require.NotNil(t, back)
	assert.Equal(t, cur.ID, back.ID)
	assert.True(t, back.State.Running)
	stale, err := d.Inspect(ctx, backupName(name))
	require.NoError(t, err)
	assert.Nil(t, stale)
}

// TestReplaceHostNetworkE2E swaps a container with network_mode host, as the
// relay runs.
func TestReplaceHostNetworkE2E(t *testing.T) {
	d := setupDocker(t)
	ctx := context.Background()
	name := "lh-selfupdate-host"
	oldID := runSleeperIn(t, d, name, oldAlpine, nil, "host")
	require.NoError(t, d.Replace(ctx, &ReplaceOptions{ContainerID: oldID, Name: name, Image: newAlpine}))
	cur, err := d.Inspect(ctx, name)
	require.NoError(t, err)
	require.NotNil(t, cur)
	assert.Equal(t, newAlpine, cur.Config.Image)
	assert.Equal(t, "host", string(cur.HostConfig.NetworkMode))
	assert.True(t, cur.State.Running)
}

// buildTestImage builds an image with the relay binary as entrypoint, like
// the real relay image, under two tags.
func buildTestImage(t *testing.T) {
	dir := t.TempDir()
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(file))
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "relay"), "./cmd/relay")
	build.Dir = root
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"),
		[]byte("FROM "+newAlpine+"\nCOPY relay /relay\nENTRYPOINT [\"/relay\"]\n"), 0o644))
	for _, tag := range []string{"1", "2"} {
		out, err = exec.Command("docker", "build", "-q", "-t", testRepo+":"+tag, dir).CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

func TestControllerE2E(t *testing.T) {
	d := setupDocker(t)
	buildTestImage(t)
	ctx := context.Background()

	// the launcher has what a real agent or updater has: the socket and a data dir
	data := t.TempDir()
	launcher := runSleeper(t, d, "lh-selfupdate-launcher", testRepo+":1",
		[]string{"/var/run/docker.sock:/var/run/docker.sock", data + ":" + data})
	target := runSleeper(t, d, "lh-selfupdate-target", testRepo+":1", nil)
	t.Cleanup(func() { _ = d.remove(context.Background(), helperName("lh-selfupdate-target")) })

	ctrl := &Controller{Docker: d, Launcher: launcher}
	tgt := &Target{Container: "lh-selfupdate-target", ResultFile: filepath.Join(data, "result.json")}

	st, err := ctrl.Step(ctx, tgt, "")
	require.NoError(t, err)
	assert.Equal(t, testRepo+":1", st.Image)
	assert.Nil(t, st.Update, "no version: nothing to do")

	st, err = ctrl.Step(ctx, tgt, "2")
	require.NoError(t, err)
	require.NotNil(t, st.Update)
	assert.Equal(t, "UPDATING", string(st.Update.State))

	// the helper swaps the container, then the next step clears the helper away
	assert.Eventually(t, func() bool {
		st, err = ctrl.Step(ctx, tgt, "2")
		require.NoError(t, err)
		return st.Update == nil && st.Image == testRepo+":2"
	}, 90*time.Second, time.Second)
	r := ReadResult(tgt.ResultFile)
	require.NotNil(t, r)
	assert.True(t, r.OK, r.Message)
	gone, err := d.Inspect(ctx, target)
	require.NoError(t, err)
	assert.Nil(t, gone)
	helper, err := d.Inspect(ctx, helperName("lh-selfupdate-target"))
	require.NoError(t, err)
	assert.Nil(t, helper)
}
