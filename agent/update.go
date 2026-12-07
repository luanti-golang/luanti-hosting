package agent

import (
	"context"
	"path/filepath"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/selfupdate"
	"github.com/sirupsen/logrus"
)

// UpdateHealthPath is the marker the agent writes after its first accepted
// heartbeat; the update helper waits for it before it removes the old agent.
func UpdateHealthPath(dataDir string) string {
	return filepath.Join(dataDir, "agent", "update-health.json")
}

// UpdateResultPath is where the update helper records how an update went.
func UpdateResultPath(dataDir string) string {
	return filepath.Join(dataDir, "agent", "update-result.json")
}

// SetUpdater enables self-updates through c, whose Launcher is the agent's
// own container. Call it before Run.
func (a *Agent) SetUpdater(c *selfupdate.Controller) {
	a.updater = c
}

// updateLoop asks the manager for the wanted version and updates the agent's
// container to it. The engines, mtuis and relay-clients keep running
// meanwhile, and so does game traffic: the new agent keeps the relay-clients
// unless their Revision changed.
func (a *Agent) updateLoop(ctx context.Context) {
	// the first check waits a little, so a fresh agent settles first
	wait := min(10*time.Second, a.cfg.UpdateInterval)
	for sleep(ctx, wait) {
		a.checkUpdate(ctx)
		wait = a.cfg.UpdateInterval
	}
}

func (a *Agent) checkUpdate(ctx context.Context) {
	version := ""
	info, err := a.api.Update(ctx)
	if err != nil {
		// still report the image and a running helper
		logrus.WithError(err).Warn(describe("asking for updates failed", err))
	} else {
		version = info.Version
	}
	st, err := a.updater.Step(ctx, &selfupdate.Target{
		Container:  a.cfg.Container,
		HealthFile: UpdateHealthPath(a.cfg.DataDir),
		ResultFile: UpdateResultPath(a.cfg.DataDir),
	}, version)
	if err != nil {
		logrus.WithError(err).Error("self-update failed")
	}
	if st == nil {
		return
	}
	if st.Update != nil && st.Update.State == agentapi.UpdateFailed {
		logrus.WithFields(logrus.Fields{"target": st.Update.Target, "message": st.Update.Message}).Warn("self-update failed, retrying later")
	}
	a.mu.Lock()
	a.image, a.update = st.Image, st.Update
	a.mu.Unlock()
}
