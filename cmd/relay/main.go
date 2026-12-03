package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay"
	"github.com/sirupsen/logrus"
)

var Version = "dev"

func main() {
	if lvl, err := logrus.ParseLevel(os.Getenv("LOGLEVEL")); err == nil {
		logrus.SetLevel(lvl)
	}

	cfg, err := relay.ConfigFromEnv()
	if err != nil {
		logrus.WithError(err).Fatal("invalid configuration")
	}

	logrus.WithFields(logrus.Fields{
		"version":          Version,
		"protocol_version": agentapi.RelayProtocolVersion,
		"manager":          cfg.ManagerURL,
		"relay_id":         cfg.RelayID,
	}).Info("relay starting")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = relay.New(cfg, Version).Run(ctx); err != nil && ctx.Err() == nil {
		logrus.WithError(err).Fatal("relay failed")
	}
	logrus.Info("relay stopped")
}
