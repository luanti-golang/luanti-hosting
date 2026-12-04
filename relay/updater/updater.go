// Package updater is the relay's update sidecar. The relay faces the internet
// and has no docker socket; the updater has the socket but no network and no
// credentials. They share the relay's data dir: the relay writes the version
// the manager wants (desired.json) and its health marker, the updater writes
// what it sees (status.json) for the relay to report in its heartbeat.
package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/selfupdate"
	"github.com/sirupsen/logrus"
)

// Command is the first argument that runs the updater instead of the relay.
const Command = "updater"

// Desired is what the relay writes for the updater.
type Desired struct {
	Version string `json:"version"`
}

// Status is what the updater writes for the relay.
type Status struct {
	Image  string                 `json:"image"`
	Update *agentapi.UpdateStatus `json:"update,omitempty"`
	Time   int64                  `json:"time"`
}

// Dir is where the files the relay and the updater share live.
func Dir(dataDir string) string { return filepath.Join(dataDir, "relay", "update") }

func DesiredPath(dataDir string) string { return filepath.Join(Dir(dataDir), "desired.json") }
func StatusPath(dataDir string) string  { return filepath.Join(Dir(dataDir), "status.json") }
func HealthPath(dataDir string) string  { return filepath.Join(Dir(dataDir), "health.json") }
func resultPath(dataDir string) string  { return filepath.Join(Dir(dataDir), "result.json") }
func selfResultPath(dataDir string) string {
	return filepath.Join(Dir(dataDir), "updater-result.json")
}

type Config struct {
	DataDir string
	// RelayContainer names the relay's container; empty finds the service
	// "relay" of the updater's own compose project.
	RelayContainer string
	// Self is the updater's own container; empty uses its hostname.
	Self     string
	Interval time.Duration
}

func ConfigFromEnv() *Config {
	cfg := &Config{
		DataDir:        os.Getenv("DATA_DIR"),
		RelayContainer: os.Getenv("RELAY_CONTAINER"),
		Self:           os.Getenv("UPDATER_CONTAINER"),
		Interval:       15 * time.Second,
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "/data"
	}
	if cfg.Self == "" {
		// docker sets a container's hostname to its short id
		cfg.Self, _ = os.Hostname()
	}
	return cfg
}

// compose labels
const (
	labelProject = "com.docker.compose.project"
	labelService = "com.docker.compose.service"
)

// Run keeps the relay, and then the updater itself, at the version the relay
// passed on, until ctx ends.
func Run(ctx context.Context, cfg *Config) error {
	d, err := selfupdate.New()
	if err != nil {
		return err
	}
	defer d.Close()
	u := &updater{cfg: cfg, d: d, ctrl: &selfupdate.Controller{Docker: d, Launcher: cfg.Self}}
	logrus.WithField("data_dir", cfg.DataDir).Info("relay updater starting")
	for {
		if err := u.step(ctx); err != nil && ctx.Err() == nil {
			logrus.WithError(err).Error("update check failed")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(cfg.Interval):
		}
	}
}

type updater struct {
	cfg  *Config
	d    *selfupdate.Docker
	ctrl *selfupdate.Controller
}

func (u *updater) step(ctx context.Context) error {
	relay, err := u.relayContainer(ctx)
	if err != nil {
		return err
	}
	version := ""
	desired := &Desired{}
	if err := readJSON(DesiredPath(u.cfg.DataDir), desired); err == nil {
		version = desired.Version
	} else if !errors.Is(err, os.ErrNotExist) {
		logrus.WithError(err).Warn("reading the desired version failed")
	}
	if version != "" && !agentapi.ValidUpdateVersion(version) {
		logrus.WithField("version", version).Warn("ignoring an invalid desired version")
		version = ""
	}

	st, err := u.ctrl.Step(ctx, &selfupdate.Target{
		Container:  relay,
		HealthFile: HealthPath(u.cfg.DataDir),
		ResultFile: resultPath(u.cfg.DataDir),
	}, version)
	if st != nil {
		if werr := writeJSON(StatusPath(u.cfg.DataDir), &Status{Image: st.Image, Update: st.Update, Time: time.Now().Unix()}); werr != nil {
			logrus.WithError(werr).Warn("writing the update status failed")
		}
	}
	if err != nil || st == nil || st.Update != nil || version == "" {
		return err
	}

	// the relay is current: bring the updater along. Its successor counts as
	// healthy once it runs stably.
	if _, err = u.ctrl.Step(ctx, &selfupdate.Target{
		Container:  u.cfg.Self,
		ResultFile: selfResultPath(u.cfg.DataDir),
	}, version); err != nil {
		return fmt.Errorf("updating the updater: %w", err)
	}
	return nil
}

// relayContainer finds the relay: RELAY_CONTAINER, or the service "relay" of
// the updater's compose project.
func (u *updater) relayContainer(ctx context.Context) (string, error) {
	if u.cfg.RelayContainer != "" {
		return u.cfg.RelayContainer, nil
	}
	self, err := u.d.Inspect(ctx, u.cfg.Self)
	if err != nil {
		return "", err
	}
	if self == nil || self.Config == nil || self.Config.Labels[labelProject] == "" {
		return "", errors.New("not started by docker compose: set RELAY_CONTAINER to the relay's container")
	}
	ids, err := u.d.FindByLabels(ctx, map[string]string{
		labelProject: self.Config.Labels[labelProject],
		labelService: "relay",
	})
	if err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("found %d relay containers in compose project %q, want 1 (set RELAY_CONTAINER)", len(ids), self.Config.Labels[labelProject])
	}
	return ids[0], nil
}
