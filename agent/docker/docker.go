// Package docker is the agent's thin wrapper over the docker engine API.
package docker

import (
	"context"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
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
