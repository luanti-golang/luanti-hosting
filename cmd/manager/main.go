package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/public"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/sirupsen/logrus"
)

var Version = "dev"

func main() {
	if lvl, err := logrus.ParseLevel(os.Getenv("LOGLEVEL")); err == nil {
		logrus.SetLevel(lvl)
	}

	cfg := types.NewConfig()
	if err := cfg.Validate(); err != nil {
		logrus.WithError(err).Fatal("invalid configuration")
	}

	sqlDB, g, err := db.Init(db.DSNFromEnv())
	if err != nil {
		logrus.WithError(err).Fatal("database connection failed")
	}
	defer sqlDB.Close()
	if err = db.Migrate(sqlDB); err != nil {
		logrus.WithError(err).Fatal("database migration failed")
	}
	repos := db.NewRepositories(g)

	var static http.Handler
	if cfg.Webdev {
		// serve the built frontend from disk, so `npm run watch` rebuilds show up
		// without restarting the manager
		logrus.Info("webdev: serving frontend from manager/public/dist")
		static = http.FileServer(http.Dir("manager/public/dist"))
	} else {
		static = http.FileServer(http.FS(public.Webapp))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	api := web.NewApi(repos, cfg, Version)
	go api.Core().RunBackground(ctx)

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           api.Router(static),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logrus.WithFields(logrus.Fields{"addr": srv.Addr, "version": Version}).Info("manager listening")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logrus.WithError(err).Fatal("http server failed")
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logrus.WithError(err).Warn("shutdown")
	}
}
