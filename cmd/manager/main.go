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
	_ = db.NewRepositories(g) // handed to core/web from step 3 on

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           web.NewRouter(Version),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logrus.WithFields(logrus.Fields{"addr": srv.Addr, "version": Version}).Info("manager listening")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logrus.WithError(err).Fatal("http server failed")
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logrus.WithError(err).Warn("shutdown")
	}
}
