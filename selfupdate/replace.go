// Package selfupdate replaces the agent's and the relay's containers with a
// newer image. A container cannot swap itself out, so the work is done by a
// short-lived helper container that runs the new image with the
// "self-update" command: it renames and stops the old container, creates the
// new one with the same settings, waits until it is healthy and only then
// removes the old one. If the new container does not become healthy, the
// helper removes it and starts the old one again.
//
// The helper runs the new version's code with flags the old version chose,
// so the flags of the self-update command (see Main) must never change
// incompatibly.
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

// Labels on helper containers.
const (
	LabelHelper = "luanti-hosting.updater"       // "true"
	LabelTarget = "luanti-hosting.update-target" // the image reference it updates to
	LabelFor    = "luanti-hosting.update-for"    // the name of the container it replaces
	helperRetry = 3                              // restarts of a helper that crashed
	stopTimeout = 30                             // seconds the old container gets to stop
	stableAfter = 10 * time.Second               // without a health file: running this long is healthy
	pollEvery   = 2 * time.Second
)

// DefaultHealthTimeout is how long a new container gets to become healthy.
const DefaultHealthTimeout = 3 * time.Minute

// Docker is a connection to the docker daemon.
type Docker struct {
	cli *client.Client
}

// New connects to the docker daemon named by the DOCKER_* env vars.
func New() (*Docker, error) {
	cli, err := client.New(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Docker{cli: cli}, nil
}

func (d *Docker) Close() error { return d.cli.Close() }

// Inspect returns a container, or nil if it does not exist.
func (d *Docker) Inspect(ctx context.Context, name string) (*container.InspectResponse, error) {
	res, err := d.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", name, err)
	}
	return &res.Container, nil
}

// Pull fetches an image. A digest that is present already is not pulled
// again, and an image that cannot be pulled but is present (loaded by hand,
// or the registry is down) is used as it is.
func (d *Docker) Pull(ctx context.Context, ref string) error {
	_, inspectErr := d.cli.ImageInspect(ctx, ref)
	present := inspectErr == nil
	if present && strings.Contains(ref, "@sha256:") {
		return nil
	}
	logrus.WithField("image", ref).Info("pulling image")
	err := d.pull(ctx, ref)
	if err != nil && present {
		logrus.WithError(err).WithField("image", ref).Warn("pull failed, using the local image")
		return nil
	}
	return err
}

func (d *Docker) pull(ctx context.Context, ref string) error {
	resp, err := d.cli.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer resp.Close()
	if err = resp.Wait(ctx); err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	return nil
}

func (d *Docker) remove(ctx context.Context, id string) error {
	_, err := d.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", id, err)
	}
	return nil
}

func (d *Docker) rename(ctx context.Context, id, name string) error {
	if _, err := d.cli.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: name}); err != nil {
		return fmt.Errorf("rename %s to %s: %w", id, name, err)
	}
	return nil
}

func (d *Docker) start(ctx context.Context, id string) error {
	if _, err := d.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", id, err)
	}
	return nil
}

func (d *Docker) stop(ctx context.Context, id string) error {
	timeout := stopTimeout
	if _, err := d.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &timeout}); err != nil {
		return fmt.Errorf("stop %s: %w", id, err)
	}
	return nil
}

// ReplaceOptions name the container to replace and how to judge its successor.
type ReplaceOptions struct {
	ContainerID string // the container to replace
	Name        string // its name; the new container gets it
	Image       string // the image reference to run
	// HealthFile is where the new process writes its marker once it works
	// (WriteHealth); empty judges by the container running stably.
	HealthFile    string
	HealthTimeout time.Duration
}

func backupName(name string) string { return name + "-old" }

// Replace swaps the container for one running opts.Image with the same
// settings. It is idempotent, so a helper that crashed and restarts picks up
// where it stopped. It returns an error if the update failed; the old
// container then runs again.
func (d *Docker) Replace(ctx context.Context, opts *ReplaceOptions) error {
	if opts.HealthTimeout == 0 {
		opts.HealthTimeout = DefaultHealthTimeout
	}
	log := logrus.WithFields(logrus.Fields{"container": opts.Name, "image": opts.Image})

	old, err := d.Inspect(ctx, opts.ContainerID)
	if err != nil {
		return err
	}
	if old == nil {
		// done already by an earlier run of this helper?
		if cur, err := d.Inspect(ctx, opts.Name); err == nil && cur != nil && cur.Config != nil && cur.Config.Image == opts.Image {
			return nil
		}
		return fmt.Errorf("the container %s to update does not exist any more", opts.ContainerID)
	}
	backup := backupName(opts.Name)

	// a container under the final name other than the old one is a successor
	// from an earlier, interrupted run
	var successor *container.InspectResponse
	if cur, err := d.Inspect(ctx, opts.Name); err != nil {
		return err
	} else if cur != nil && cur.ID != old.ID {
		successor = cur
	}
	if successor == nil && old.Config != nil && old.Config.Image == opts.Image {
		log.Info("the container runs the image already")
		return nil
	}

	if strings.TrimPrefix(old.Name, "/") != backup {
		if stale, err := d.Inspect(ctx, backup); err != nil {
			return err
		} else if stale != nil {
			// left behind by an earlier update; the old container is the current one
			if err = d.remove(ctx, stale.ID); err != nil {
				return err
			}
		}
		if err = d.rename(ctx, old.ID, backup); err != nil {
			return err
		}
	}

	newID, err := d.startSuccessor(ctx, old, successor, opts)
	if err == nil {
		log.Info("waiting for the new container to become healthy")
		err = d.waitHealthy(ctx, newID, opts)
	}
	if err != nil {
		log.WithError(err).Error("update failed, rolling back")
		if rbErr := d.rollback(context.WithoutCancel(ctx), old.ID, newID, opts.Name); rbErr != nil {
			return errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
		return err
	}
	if err = d.remove(ctx, old.ID); err != nil {
		log.WithError(err).Warn("removing the old container failed")
	}
	log.Info("update done")
	return nil
}

// startSuccessor stops the old container and creates and starts the new one,
// or reuses the successor an interrupted run created.
func (d *Docker) startSuccessor(ctx context.Context, old, successor *container.InspectResponse, opts *ReplaceOptions) (string, error) {
	if err := d.stop(ctx, old.ID); err != nil {
		return "", err
	}
	if successor != nil {
		if successor.Config != nil && successor.Config.Image == opts.Image {
			if successor.State == nil || !successor.State.Running {
				return successor.ID, d.start(ctx, successor.ID)
			}
			return successor.ID, nil
		}
		if err := d.remove(ctx, successor.ID); err != nil {
			return "", err
		}
	}
	oldImage, err := d.cli.ImageInspect(ctx, old.Image)
	if err != nil {
		return "", fmt.Errorf("inspect the old image: %w", err)
	}
	var imgEnv, imgEntrypoint, imgCmd []string
	var imgLabels map[string]string
	if c := oldImage.Config; c != nil {
		imgEnv, imgEntrypoint, imgCmd, imgLabels = c.Env, c.Entrypoint, c.Cmd, c.Labels
	}
	create := successorSpec(old, opts.Name, opts.Image, imgEnv, imgEntrypoint, imgCmd, imgLabels)
	res, err := d.cli.ContainerCreate(ctx, create)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", opts.Name, err)
	}
	return res.ID, d.start(ctx, res.ID)
}

// successorSpec copies a container's settings for the new image. What the
// old image itself brought along (its env, labels, entrypoint and command)
// is left out, so the new image's own values apply, and so is the hostname
// docker derived from the old container's id.
func successorSpec(old *container.InspectResponse, name, image string, imgEnv, imgEntrypoint, imgCmd []string, imgLabels map[string]string) client.ContainerCreateOptions {
	cfg := container.Config{}
	if old.Config != nil {
		cfg = *old.Config
	}
	cfg.Image = image
	if len(old.ID) >= 12 && cfg.Hostname == old.ID[:12] {
		cfg.Hostname = ""
	}
	cfg.Env = slices.DeleteFunc(slices.Clone(cfg.Env), func(e string) bool {
		return strings.HasPrefix(e, "HOSTNAME=") || slices.Contains(imgEnv, e)
	})
	if slices.Equal(cfg.Entrypoint, imgEntrypoint) {
		cfg.Entrypoint = nil
	}
	if slices.Equal(cfg.Cmd, imgCmd) {
		cfg.Cmd = nil
	}
	labels := map[string]string{}
	for k, v := range cfg.Labels {
		if iv, ok := imgLabels[k]; !ok || iv != v {
			labels[k] = v
		}
	}
	cfg.Labels = labels

	var hostCfg *container.HostConfig
	if old.HostConfig != nil {
		hc := *old.HostConfig
		hostCfg = &hc
	}

	endpoints := map[string]*network.EndpointSettings{}
	if old.NetworkSettings != nil {
		for net, ep := range old.NetworkSettings.Networks {
			es := &network.EndpointSettings{}
			if ep != nil {
				es.IPAMConfig = ep.IPAMConfig
				es.Links = ep.Links
				es.DriverOpts = ep.DriverOpts
				es.GwPriority = ep.GwPriority
				es.Aliases = slices.DeleteFunc(slices.Clone(ep.Aliases), func(a string) bool {
					return len(old.ID) >= 12 && a == old.ID[:12]
				})
			}
			endpoints[net] = es
		}
	}
	return client.ContainerCreateOptions{
		Name:             name,
		Config:           &cfg,
		HostConfig:       hostCfg,
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: endpoints},
	}
}

// waitHealthy waits until the new container's process wrote its health
// marker, or without a health file until it ran stably for a while. A
// container that exits or restarts fails at once.
func (d *Docker) waitHealthy(ctx context.Context, id string, opts *ReplaceOptions) error {
	deadline := time.Now().Add(opts.HealthTimeout)
	for {
		c, err := d.Inspect(ctx, id)
		if err != nil {
			return err
		}
		if c == nil {
			return errors.New("the new container disappeared")
		}
		st := c.State
		if st == nil {
			return errors.New("the new container has no state")
		}
		if c.RestartCount > 0 || st.Restarting || (!st.Running && st.Status != container.StateCreated) {
			return fmt.Errorf("the new container stopped (exit code %d) %s", st.ExitCode, st.Error)
		}
		started, _ := time.Parse(time.RFC3339Nano, st.StartedAt)
		if opts.HealthFile != "" {
			if Healthy(opts.HealthFile, started) {
				return nil
			}
		} else if st.Running && !started.IsZero() && time.Since(started) >= stableAfter {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the new container did not become healthy within %s", opts.HealthTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// rollback removes the new container and brings the old one back.
func (d *Docker) rollback(ctx context.Context, oldID, newID, name string) error {
	if newID != "" {
		if err := d.remove(ctx, newID); err != nil {
			return err
		}
	} else if cur, err := d.Inspect(ctx, name); err == nil && cur != nil && cur.ID != oldID {
		if err = d.remove(ctx, cur.ID); err != nil {
			return err
		}
	}
	if err := d.rename(ctx, oldID, name); err != nil {
		return err
	}
	return d.start(ctx, oldID)
}

// FindByLabels returns the ids of the containers, running or not, that carry
// all the labels.
func (d *Docker) FindByLabels(ctx context.Context, labels map[string]string) ([]string, error) {
	f := make(client.Filters)
	for k, v := range labels {
		f = f.Add("label", k+"="+v)
	}
	res, err := d.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(res.Items))
	for _, c := range res.Items {
		ids = append(ids, c.ID)
	}
	return ids, nil
}
