package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay"
	"github.com/luanti-hosting/luanti-hosting/relay/updater"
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

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case updater.Command: // the update sidecar in the relay's compose file
			logrus.WithField("version", Version).Info("relay updater starting")
			if err := updater.Run(ctx, updater.ConfigFromEnv()); err != nil {
				logrus.WithError(err).Fatal("updater failed")
			}
			return
		case selfupdate.Command: // the helper that replaces a container
			if err := selfupdate.Main(ctx, os.Args[2:]); err != nil {
				logrus.WithError(err).Fatal("self-update failed")
			}
			return
		}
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

	if err = relay.New(cfg, Version).Run(ctx); err != nil && ctx.Err() == nil {
		logrus.WithError(err).Fatal("relay failed")
	}
	logrus.Info("relay stopped")
}
