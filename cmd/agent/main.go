package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/luanti-hosting/luanti-hosting/agent/docker"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/sirupsen/logrus"
)

var Version = "dev"

func main() {
	if lvl, err := logrus.ParseLevel(os.Getenv("LOGLEVEL")); err == nil {
		logrus.SetLevel(lvl)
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = agent.New(cfg, Version, d).Run(ctx); err != nil && ctx.Err() == nil {
		logrus.WithError(err).Fatal("agent failed")
	}
	logrus.Info("agent stopped")
}
