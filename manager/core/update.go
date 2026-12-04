package core

import (
	"fmt"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

// UpdateSettings are the versions every agent and relay should run, unless a
// node or relay overrides them. Empty turns automatic updates off. A version
// is an image tag or digest; the repository stays the one each agent or relay
// was installed from.
type UpdateSettings struct {
	AgentVersion string `json:"agent_version"`
	RelayVersion string `json:"relay_version"`
	// the repositories of AGENT_IMAGE and RELAY_IMAGE, for display: what new
	// installs use; installed agents and relays keep their own
	AgentRepository string `json:"agent_repository"`
	RelayRepository string `json:"relay_repository"`
	// the manager's own version: CI builds the manager, agent and relay
	// images from one commit under the same tags, so this tag exists for
	// both and speaks the manager's protocol. Empty for a dev build.
	// Read only, SetUpdateSettings ignores it.
	LatestVersion string `json:"latest_version"`
}

// latestVersion is the manager's version if it can be an image tag.
func (c *Core) latestVersion() string {
	if c.version == "dev" || !agentapi.ValidUpdateVersion(c.version) {
		return ""
	}
	return c.version
}

func validateUpdateVersion(what, v string) error {
	if v != "" && !agentapi.ValidUpdateVersion(v) {
		return invalid("%s must be an image tag or a sha256 digest", what)
	}
	return nil
}

func (c *Core) GetUpdateSettings() (*UpdateSettings, error) {
	agent, err := c.repos.SettingRepo.Get(db.SettingAgentVersion)
	if err != nil {
		return nil, err
	}
	relay, err := c.repos.SettingRepo.Get(db.SettingRelayVersion)
	if err != nil {
		return nil, err
	}
	return &UpdateSettings{
		AgentVersion:    agent,
		RelayVersion:    relay,
		AgentRepository: agentapi.ImageRepository(c.cfg.AgentImage),
		RelayRepository: agentapi.ImageRepository(c.cfg.RelayImage),
		LatestVersion:   c.latestVersion(),
	}, nil
}

// SetUpdateSettings changes the global versions. Agents and relays pick them
// up on their next update poll.
func (c *Core) SetUpdateSettings(s *UpdateSettings, adminID string) (*UpdateSettings, error) {
	if err := validateUpdateVersion("agent version", s.AgentVersion); err != nil {
		return nil, err
	}
	if err := validateUpdateVersion("relay version", s.RelayVersion); err != nil {
		return nil, err
	}
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		if err := tx.SettingRepo.Set(db.SettingAgentVersion, s.AgentVersion); err != nil {
			return err
		}
		return tx.SettingRepo.Set(db.SettingRelayVersion, s.RelayVersion)
	})
	if err != nil {
		return nil, err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogUpdateSettings, UserID: &adminID,
		Message: fmt.Sprintf("agent %q, relay %q", s.AgentVersion, s.RelayVersion)})
	return c.GetUpdateSettings()
}

// AgentUpdate is the version the node's agent should run.
func (c *Core) AgentUpdate(n *types.Node) (*agentapi.UpdateInfo, error) {
	if n.AgentVersionOverride != "" {
		return &agentapi.UpdateInfo{Version: n.AgentVersionOverride}, nil
	}
	v, err := c.repos.SettingRepo.Get(db.SettingAgentVersion)
	return &agentapi.UpdateInfo{Version: v}, err
}

// RelayUpdate is the version the relay should run.
func (c *Core) RelayUpdate(r *types.Relay) (*agentapi.UpdateInfo, error) {
	if r.RelayVersionOverride != "" {
		return &agentapi.UpdateInfo{Version: r.RelayVersionOverride}, nil
	}
	v, err := c.repos.SettingRepo.Get(db.SettingRelayVersion)
	return &agentapi.UpdateInfo{Version: v}, err
}

// installImage is the image a new install starts with: the configured image,
// at the global version if one is set, so a new node or relay does not
// update itself right after its first start.
func (c *Core) installImage(image, settingKey string) string {
	v, err := c.repos.SettingRepo.Get(settingKey)
	if err != nil || v == "" {
		return image
	}
	return agentapi.ImageRef(agentapi.ImageRepository(image), v)
}

// updateColumns maps a reported update status to the node or relay columns.
func updateColumns(u *agentapi.UpdateStatus) map[string]any {
	if u == nil {
		return map[string]any{"update_state": "", "update_message": ""}
	}
	msg := u.Message
	if len(msg) > 1024 {
		msg = msg[:1024]
	}
	state := string(u.State)
	if u.State != agentapi.UpdateInProgress && u.State != agentapi.UpdateFailed {
		state = ""
	}
	if u.Target != "" {
		msg = u.Target + ": " + msg
	}
	return map[string]any{"update_state": state, "update_message": msg}
}

// reportedImage trims an image reference to its column size.
func reportedImage(s string) string {
	if len(s) > 512 {
		return s[:512]
	}
	return s
}
