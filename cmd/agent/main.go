package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient"
	"github.com/luanti-hosting/luanti-hosting/selfupdate"
	"github.com/sirupsen/logrus"
)

var Version = "dev"

func main() {
	if lvl, err := logrus.ParseLevel(os.Getenv("LOGLEVEL")); err == nil {
		logrus.SetLevel(lvl)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// the helper that replaces an agent container runs the new image with this command
	if len(os.Args) > 1 && os.Args[1] == selfupdate.Command {
		if err := selfupdate.Main(ctx, os.Args[2:]); err != nil {
			logrus.WithError(err).Fatal("self-update failed")
		}
		return
	}
	// the agent runs each server's relay-client from its own image with this command
	if len(os.Args) > 1 && os.Args[1] == relayclient.Command {
		if err := relayclient.Main(ctx); err != nil {
			logrus.WithError(err).Fatal("relay-client failed")
		}
		return
	}

	cfg, err := agent.ConfigFromEnv()
	if err != nil {
		logrus.WithError(err).Fatal("invalid configuration")
	}

	logrus.WithFields(logrus.Fields{
		"version":          Version,
		"protocol_version": agentapi.ProtocolVersion,
		"manager":          cfg.ManagerURL,
		"agent_id":         cfg.AgentID,
	}).Info("agent starting")

	d, err := docker.New()
	if err != nil {
		logrus.WithError(err).Fatal("docker client")
	}
	defer d.Close()

	a := agent.New(cfg, Version, d)
	if cfg.SelfUpdate && cfg.Container != "" {
		u, err := selfupdate.New()
		if err != nil {
			logrus.WithError(err).Fatal("docker client")
		}
		defer u.Close()
		a.SetUpdater(&selfupdate.Controller{Docker: u, Launcher: cfg.Container})
	}
	if err = a.Run(ctx); err != nil && ctx.Err() == nil {
		logrus.WithError(err).Fatal("agent failed")
	}
	logrus.Info("agent stopped")
}
