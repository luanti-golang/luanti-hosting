// Package docker is the agent's thin wrapper over the docker engine API.
package docker

import (
	"context"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

const (
	// NetworkName is the network every server's containers join.
	NetworkName = "luanti"

	LabelManaged  = "luanti-hosting.managed"
	LabelServerID = "luanti-hosting.server-id"
	LabelRole     = "luanti-hosting.role"
)

type Docker struct {
	cli *client.Client
}

// New connects to the docker daemon named by the DOCKER_* env vars, by
// default the socket at /var/run/docker.sock.
func New() (*Docker, error) {
	cli, err := client.New(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Docker{cli: cli}, nil
}

func (d *Docker) Close() error { return d.cli.Close() }

// Version returns the docker daemon's version, e.g. "29.1.0".
func (d *Docker) Version(ctx context.Context) (string, error) {
	v, err := d.cli.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return "", err
	}
	return v.Version, nil
}

// EnsureNetwork creates the bridge network name unless it exists. It asks for
// IPv6 first and falls back to IPv4 only if the daemon cannot provide it.
func (d *Docker) EnsureNetwork(ctx context.Context, name string) error {
	_, err := d.cli.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err == nil {
		return nil
	}
	if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("inspect network %s: %w", name, err)
	}

	ipv6 := true
	opts := client.NetworkCreateOptions{
		Driver:     "bridge",
		EnableIPv6: &ipv6,
		Labels:     map[string]string{LabelManaged: "true"},
	}
	_, err = d.cli.NetworkCreate(ctx, name, opts)
	if err != nil && !cerrdefs.IsConflict(err) {
		logrus.WithError(err).WithField("network", name).Warn("creating an IPv6 network failed, falling back to IPv4 only")
		opts.EnableIPv6 = nil
		_, err = d.cli.NetworkCreate(ctx, name, opts)
	}
	if err != nil && !cerrdefs.IsConflict(err) { // conflict: created concurrently
		return fmt.Errorf("create network %s: %w", name, err)
	}
	logrus.WithField("network", name).Info("created docker network")
	return nil
}

// ConnectContainer attaches a container to a network unless it is attached
// already, e.g. a test container that has to reach engines and mtuis by name.
func (d *Docker) ConnectContainer(ctx context.Context, networkName, container string) error {
	res, err := d.cli.ContainerInspect(ctx, container, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect %s: %w", container, err)
	}
	if res.Container.NetworkSettings != nil {
		if _, ok := res.Container.NetworkSettings.Networks[networkName]; ok {
			return nil
		}
	}
	_, err = d.cli.NetworkConnect(ctx, networkName, client.NetworkConnectOptions{Container: res.Container.ID})
	if err != nil && !cerrdefs.IsConflict(err) {
		return fmt.Errorf("connect %s to network %s: %w", container, networkName, err)
	}
	logrus.WithFields(logrus.Fields{"container": container, "network": networkName}).Info("connected the agent to the network")
	return nil
}

// RemoveNetwork deletes a network; a missing one is no error.
func (d *Docker) RemoveNetwork(ctx context.Context, name string) error {
	_, err := d.cli.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	return nil
}

// ListManaged returns all containers (running or not) the agent created.
func (d *Docker) ListManaged(ctx context.Context) ([]agentapi.ManagedContainer, error) {
	res, err := d.cli.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", LabelManaged+"=true"),
	})
	if err != nil {
		return nil, err
	}
	list := make([]agentapi.ManagedContainer, 0, len(res.Items))
	for _, c := range res.Items {
		name := c.ID
		if len(c.Names) > 0 {
			name = c.Names[0]
			if len(name) > 0 && name[0] == '/' {
				name = name[1:]
			}
		}
		list = append(list, agentapi.ManagedContainer{
			ServerID: c.Labels[LabelServerID],
			Role:     c.Labels[LabelRole],
			Name:     name,
			Image:    c.Image,
			State:    string(c.State),
		})
	}
	return list, nil
}

// Mount binds a host directory or file into a container.
type Mount struct {
	Source string
	Target string
	// omitempty keeps the spec hash of existing read-write mounts unchanged
	ReadOnly bool `json:",omitempty"`
}

// ContainerSpec is everything the agent sets on a container it creates. It
// publishes no ports: players reach the containers only through the relay
// tunnel, which each server's relay-client serves from inside the luanti
// network.
type ContainerSpec struct {
	Name     string
	Hostname string
	Image    string
	// HashImage, if set, stands in for Image in the spec hash, so the
	// container is not recreated when only Image changes. Not part of the
	// hash itself, so specs without it hash as before.
	HashImage string `json:"-"`
	User      string
	Cmd       []string
	Env       []string
	Labels    map[string]string
	Mounts    []Mount
	Network   string
}

// ContainerInfo is what the agent reads back from a container.
type ContainerInfo struct {
	ID       string
	Image    string // the image as named at creation
	ImageID  string // sha256:..., the image the container runs
	State    string // created, running, restarting, exited, ...
	ExitCode int
	Restarts int
	Labels   map[string]string
}

// EnsureImage pulls ref unless it is present locally.
func (d *Docker) EnsureImage(ctx context.Context, ref string) error {
	_, err := d.cli.ImageInspect(ctx, ref)
	if err == nil {
		return nil
	}
	if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("inspect image %s: %w", ref, err)
	}
	logrus.WithField("image", ref).Info("pulling image")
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

// Inspect returns nil without error when the container does not exist.
func (d *Docker) Inspect(ctx context.Context, name string) (*ContainerInfo, error) {
	res, err := d.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", name, err)
	}
	c := res.Container
	info := &ContainerInfo{ID: c.ID, ImageID: c.Image, Restarts: c.RestartCount}
	if c.Config != nil {
		info.Image = c.Config.Image
		info.Labels = c.Config.Labels
	}
	if c.State != nil {
		info.State = string(c.State.Status)
		info.ExitCode = c.State.ExitCode
	}
	return info, nil
}

// Run creates and starts a container with restart policy unless-stopped.
func (d *Docker) Run(ctx context.Context, spec *ContainerSpec) error {
	mounts := make([]mount.Mount, 0, len(spec.Mounts))
	for _, m := range spec.Mounts {
		mounts = append(mounts, mount.Mount{Type: mount.TypeBind, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly})
	}

	res, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: spec.Name,
		Config: &container.Config{
			Hostname: spec.Hostname,
			Image:    spec.Image,
			User:     spec.User,
			Cmd:      spec.Cmd,
			Env:      spec.Env,
			Labels:   spec.Labels,
		},
		HostConfig: &container.HostConfig{
			Mounts:        mounts,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
			NetworkMode:   container.NetworkMode(spec.Network),
		},
		NetworkingConfig: &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{spec.Network: {}},
		},
	})
	if err != nil {
		return fmt.Errorf("create %s: %w", spec.Name, err)
	}
	if _, err = d.cli.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", spec.Name, err)
	}
	logrus.WithFields(logrus.Fields{"container": spec.Name, "image": spec.Image}).Info("started container")
	return nil
}

// Start starts an existing, stopped container.
func (d *Docker) Start(ctx context.Context, name string) error {
	if _, err := d.cli.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	return nil
}

// Remove force-removes a container; a missing one is no error.
func (d *Docker) Remove(ctx context.Context, name string) error {
	_, err := d.cli.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	if err == nil {
		logrus.WithField("container", name).Info("removed container")
	}
	return nil
}
