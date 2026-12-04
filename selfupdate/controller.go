package selfupdate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

// RetryAfter is how long a failed update to a version waits before it is
// tried again. A different version is tried right away.
const RetryAfter = time.Hour

// Target is a container a Controller keeps at the wanted version.
type Target struct {
	Container string // name or id
	// HealthFile is where the target's process writes its marker once it
	// works (WriteHealth); empty judges by the container running stably.
	HealthFile string
	// ResultFile is where the helper records how the update went. Both files
	// must be at the same path in the launcher's mounts, which the helper gets.
	ResultFile string
}

// State is where a target stands.
type State struct {
	Image  string                 // the image the target runs
	Update *agentapi.UpdateStatus // nil: up to date or updates are off
}

// Controller launches helpers that update a target container.
type Controller struct {
	Docker *Docker
	// Launcher is the container that runs the controller (name or id). The
	// helper gets its mounts (the docker socket and the data dir) and its
	// DOCKER_* env vars.
	Launcher string
}

// helperName is the name of the helper that updates the container name.
func helperName(name string) string { return name + "-updater" }

// Step moves the target one step towards version: it reports a running
// helper, clears up a finished one, and starts one if the target runs another
// version. An empty version only reports the target's image.
func (c *Controller) Step(ctx context.Context, t *Target, version string) (*State, error) {
	target, err := c.Docker.Inspect(ctx, t.Container)
	if err == nil && target == nil {
		// a helper is swapping it: the old container has its backup name
		target, err = c.Docker.Inspect(ctx, backupName(t.Container))
	}
	if err != nil {
		return nil, err
	}
	if target == nil || target.Config == nil {
		return nil, fmt.Errorf("container %s not found", t.Container)
	}
	name := strings.TrimPrefix(target.Name, "/")
	if base, ok := strings.CutSuffix(name, backupName("")); ok {
		if h, err := c.Docker.Inspect(ctx, helperName(base)); err == nil && h != nil {
			name = base
		}
	}
	st := &State{Image: target.Config.Image}

	helper, err := c.Docker.Inspect(ctx, helperName(name))
	if err != nil {
		return st, err
	}
	if helper != nil {
		running := helper.State != nil && (helper.State.Running || helper.State.Restarting)
		if running {
			st.Update = &agentapi.UpdateStatus{Target: helper.Config.Labels[LabelTarget], State: agentapi.UpdateInProgress, Time: time.Now().Unix()}
			return st, nil
		}
		if err = c.Docker.remove(ctx, helper.ID); err != nil {
			return st, err
		}
	}

	if version == "" {
		return st, nil
	}
	if !agentapi.ValidUpdateVersion(version) {
		return st, fmt.Errorf("invalid version %q", version)
	}
	ref := agentapi.ImageRef(agentapi.ImageRepository(target.Config.Image), version)
	if ref == target.Config.Image {
		return st, nil
	}
	if r := ReadResult(t.ResultFile); r != nil && !r.OK && r.Target == ref && time.Since(time.Unix(r.Time, 0)) < RetryAfter {
		st.Update = &agentapi.UpdateStatus{Target: ref, State: agentapi.UpdateFailed, Message: r.Message, Time: r.Time}
		return st, nil
	}

	log := logrus.WithFields(logrus.Fields{"container": name, "from": target.Config.Image, "to": ref})
	log.Info("updating")
	if err = c.Docker.Pull(ctx, ref); err != nil {
		_ = writeResult(t.ResultFile, &Result{Target: ref, Message: err.Error()})
		st.Update = &agentapi.UpdateStatus{Target: ref, State: agentapi.UpdateFailed, Message: err.Error(), Time: time.Now().Unix()}
		return st, nil
	}
	if err = c.launch(ctx, target, name, ref, t); err != nil {
		_ = writeResult(t.ResultFile, &Result{Target: ref, Message: err.Error()})
		st.Update = &agentapi.UpdateStatus{Target: ref, State: agentapi.UpdateFailed, Message: err.Error(), Time: time.Now().Unix()}
		return st, nil
	}
	st.Update = &agentapi.UpdateStatus{Target: ref, State: agentapi.UpdateInProgress, Time: time.Now().Unix()}
	return st, nil
}

// launch starts the helper: the new image running the self-update command,
// with the launcher's mounts, no network and a restart policy that brings it
// back if it crashes half way (Replace picks up from there).
func (c *Controller) launch(ctx context.Context, target *container.InspectResponse, name, ref string, t *Target) error {
	launcher, err := c.Docker.Inspect(ctx, c.Launcher)
	if err != nil {
		return err
	}
	if launcher == nil || launcher.HostConfig == nil || launcher.Config == nil {
		return fmt.Errorf("own container %s not found", c.Launcher)
	}
	var env []string
	for _, e := range launcher.Config.Env {
		if strings.HasPrefix(e, "DOCKER_") || strings.HasPrefix(e, "LOGLEVEL=") {
			env = append(env, e)
		}
	}
	cmd := []string{"self-update",
		"--container", target.ID,
		"--name", name,
		"--image", ref,
		"--result-file", t.ResultFile,
	}
	if t.HealthFile != "" {
		cmd = append(cmd, "--health-file", t.HealthFile)
	}
	res, err := c.Docker.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: helperName(name),
		Config: &container.Config{
			Image: ref,
			Cmd:   cmd,
			Env:   env,
			Labels: map[string]string{
				LabelHelper: "true",
				LabelTarget: ref,
				LabelFor:    name,
			},
		},
		HostConfig: &container.HostConfig{
			Binds:         launcher.HostConfig.Binds,
			Mounts:        launcher.HostConfig.Mounts,
			NetworkMode:   "none",
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyOnFailure, MaximumRetryCount: helperRetry},
		},
	})
	if err != nil {
		return fmt.Errorf("create the update helper: %w", err)
	}
	if err = c.Docker.start(ctx, res.ID); err != nil {
		_ = c.Docker.remove(ctx, res.ID)
		return fmt.Errorf("start the update helper: %w", err)
	}
	logrus.WithFields(logrus.Fields{"helper": helperName(name), "image": ref}).Info("update helper started")
	return nil
}
