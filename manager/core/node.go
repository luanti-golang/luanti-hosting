package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/sirupsen/logrus"
)

const (
	RegistrationTokenTTL = 24 * time.Hour
	NodeOfflineAfter     = 60 * time.Second
)

var (
	ErrNotFound          = errors.New("not found")
	ErrForbidden         = errors.New("forbidden")
	ErrNodeDisabled      = errors.New("node is disabled")
	ErrAgentUnauthorized = errors.New("invalid agent credentials")
	ErrNodeHasServers    = errors.New("node still has servers")
)

// NodeSettings are what an admin sets on a node. RelayID is required when
// creating a node; afterwards the relay changes only through AssignNodeRelay,
// which moves the node's servers to new ports.

// ValidationError is a user input problem; the web layer answers it with 400.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidateDNSLabel checks a name used as a DNS label: lowercase letters,
// digits and inner hyphens, 1-63 chars.
func ValidateDNSLabel(name string) bool {
	return dnsLabel.MatchString(name)
}

type NodeSettings struct {
	Name       string `json:"name"`
	Alias      string `json:"alias"`
	MaxServers int    `json:"max_servers"`
	RelayID    string `json:"relay_id"`
	// AgentVersionOverride replaces the global agent version; empty follows it
	AgentVersionOverride string `json:"agent_version_override"`
}

func validateNodeSettings(s *NodeSettings) error {
	if !ValidateDNSLabel(s.Name) {
		return invalid("name must be a DNS label: a-z, 0-9 and '-', 1-63 characters")
	}
	if len(s.Alias) > 256 {
		return invalid("alias is too long")
	}
	if s.MaxServers < 0 {
		return invalid("max_servers must not be negative")
	}
	return validateUpdateVersion("agent version", s.AgentVersionOverride)
}

// CreateNode creates a node behind a relay, in state CREATED, and returns its
// one-time registration token in plain text. Only the hash is stored.
func (c *Core) CreateNode(s *NodeSettings, adminID string) (*types.Node, string, error) {
	if err := validateNodeSettings(s); err != nil {
		return nil, "", err
	}
	if s.RelayID == "" {
		return nil, "", invalid("a node needs a relay: players reach its servers only through one")
	}
	existing, err := c.repos.NodeRepo.GetByName(s.Name)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		return nil, "", invalid("a node named %q exists already", s.Name)
	}

	token := newToken()
	n := &types.Node{
		Name:                  s.Name,
		Alias:                 s.Alias,
		State:                 types.NodeStateCreated,
		RegistrationTokenHash: hashToken(token),
		RegistrationExpires:   time.Now().Add(RegistrationTokenTTL).Unix(),
		MaxServers:            s.MaxServers,
		RelayID:               s.RelayID,
		DesiredRevision:       1,
		AgentVersionOverride:  s.AgentVersionOverride,
	}
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		r, err := tx.RelayRepo.LockByID(s.RelayID)
		if err != nil {
			return err
		}
		if r == nil {
			return invalid("that relay does not exist")
		}
		if r.State == types.RelayStateDisabled {
			return invalid("that relay is disabled")
		}
		if err = tx.NodeRepo.Insert(n); err != nil {
			return err
		}
		// the relay learns the node, and later its certificate
		_, err = tx.RelayRepo.IncrementRevision(r.ID)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeCreated, UserID: &adminID, NodeID: &n.ID, Message: n.Name})
	return n, token, nil
}

// UpdateNode changes a node's alias, capacity and agent version override. The name is fixed after
// creation, because agents refer to it, and the relay changes through
// AssignNodeRelay.
func (c *Core) UpdateNode(id string, s *NodeSettings, adminID string) (*types.Node, error) {
	n, err := c.repos.NodeRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, ErrNotFound
	}
	s.Name = n.Name
	if err = validateNodeSettings(s); err != nil {
		return nil, err
	}

	cols := map[string]any{
		"alias":                  s.Alias,
		"max_servers":            s.MaxServers,
		"agent_version_override": s.AgentVersionOverride,
	}
	if err = c.repos.NodeRepo.UpdateColumns(id, cols); err != nil {
		return nil, err
	}
	if s.AgentVersionOverride != n.AgentVersionOverride {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeUpdated, UserID: &adminID, NodeID: &n.ID,
			Message: fmt.Sprintf("agent version override %q -> %q", n.AgentVersionOverride, s.AgentVersionOverride)})
	}
	return c.repos.NodeRepo.GetByID(id)
}

// RotateNodeToken invalidates the agent's secret and any open registration
// token, and returns a new registration token. The node is CREATED again until
// an agent registers with the new token.
func (c *Core) RotateNodeToken(id, adminID string) (*types.Node, string, error) {
	n, err := c.repos.NodeRepo.GetByID(id)
	if err != nil {
		return nil, "", err
	}
	if n == nil {
		return nil, "", ErrNotFound
	}
	token := newToken()
	cols := map[string]any{
		"token_hash":              "",
		"registration_token_hash": hashToken(token),
		"registration_expires":    time.Now().Add(RegistrationTokenTTL).Unix(),
	}
	if n.State != types.NodeStateDisabled {
		cols["state"] = types.NodeStateCreated
	}
	if err = c.repos.NodeRepo.UpdateColumns(id, cols); err != nil {
		return nil, "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeTokenRotated, UserID: &adminID, NodeID: &n.ID})
	n, err = c.repos.NodeRepo.GetByID(id)
	return n, token, err
}

// SetNodeDisabled disables a node (its agent is rejected from then on) or
// enables it again. An enabled node is OFFLINE until its next heartbeat, or
// CREATED if it never registered.
func (c *Core) SetNodeDisabled(id string, disabled bool, adminID string) (*types.Node, error) {
	n, err := c.repos.NodeRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, ErrNotFound
	}
	state := types.NodeStateDisabled
	if !disabled {
		state = types.NodeStateOffline
		if n.TokenHash == "" {
			state = types.NodeStateCreated
		}
	}
	if state == n.State {
		return n, nil
	}
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		if err := tx.NodeRepo.UpdateColumns(id, map[string]any{"state": state}); err != nil {
			return err
		}
		// the relay accepts only enabled nodes
		_, err := tx.RelayRepo.IncrementRevision(n.RelayID)
		return err
	})
	if err != nil {
		return nil, err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeStateChanged, UserID: &adminID, NodeID: &n.ID,
		Message: fmt.Sprintf("%s -> %s", n.State, state)})
	n.State = state
	return n, nil
}

// DeleteNode removes a node without servers.
func (c *Core) DeleteNode(id, adminID string) error {
	n, err := c.repos.NodeRepo.GetByID(id)
	if err != nil {
		return err
	}
	if n == nil {
		return ErrNotFound
	}
	count, err := c.repos.ServerRepo.CountByNodeID(id)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrNodeHasServers
	}
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		if err := tx.NodeRepo.Delete(id); err != nil {
			return err
		}
		_, err := tx.RelayRepo.IncrementRevision(n.RelayID)
		return err
	})
	if err != nil {
		return err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeRemoved, UserID: &adminID, NodeID: &n.ID, Message: n.Name})
	return nil
}

// InstallCommand is the docker command an admin runs on the node. The agent
// needs no published ports: it only connects out, to the manager and the relay.
func (c *Core) InstallCommand(n *types.Node, registrationToken string) string {
	return strings.Join([]string{
		"docker run -d --name luanti-agent --restart unless-stopped",
		"  -v /var/run/docker.sock:/var/run/docker.sock -v /data:/data",
		"  -e MANAGER_URL=" + shellQuote(c.cfg.BaseURL) + " -e AGENT_ID=" + n.ID + " -e AGENT_TOKEN=" + registrationToken,
		"  " + shellQuote(c.installImage(c.cfg.AgentImage, db.SettingAgentVersion)),
	}, " \\\n")
}

var shellSafe = regexp.MustCompile(`^[a-zA-Z0-9_./:@=+-]+$`)

// shellQuote quotes a value for a POSIX shell when it needs it.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// RegisterAgent exchanges a node's registration token for a permanent agent
// secret. The token is single-use and expires after RegistrationTokenTTL.
func (c *Core) RegisterAgent(req *agentapi.RegisterRequest, remoteIP string) (string, error) {
	n, err := c.repos.NodeRepo.GetByID(req.AgentID)
	if err != nil {
		return "", err
	}
	if n == nil || !tokenMatches(req.RegistrationToken, n.RegistrationTokenHash) ||
		time.Now().Unix() > n.RegistrationExpires {
		return "", ErrAgentUnauthorized
	}
	if n.State == types.NodeStateDisabled {
		return "", ErrNodeDisabled
	}

	secret := newToken()
	ipv4, ipv6 := reportedIPs("", "", remoteIP)
	cols := map[string]any{
		"token_hash":              hashToken(secret),
		"registration_token_hash": "",
		"registration_expires":    0,
		"state":                   types.NodeStateOnline,
		"agent_version":           req.AgentVersion,
		"docker_version":          req.DockerVersion,
		"ipv4":                    ipv4,
		"ipv6":                    ipv6,
		"last_seen":               time.Now().Unix(),
	}
	if err = c.repos.NodeRepo.UpdateColumns(n.ID, cols); err != nil {
		return "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeRegistered, NodeID: &n.ID,
		Message: fmt.Sprintf("agent %s, docker %s", req.AgentVersion, req.DockerVersion)})
	return secret, nil
}

// AuthenticateAgent checks an agent's id and secret and returns its node.
func (c *Core) AuthenticateAgent(id, secret string) (*types.Node, error) {
	n, err := c.repos.NodeRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if n == nil || !tokenMatches(secret, n.TokenHash) {
		return nil, ErrAgentUnauthorized
	}
	if n.State == types.NodeStateDisabled {
		return nil, ErrNodeDisabled
	}
	return n, nil
}

// AgentHeartbeat records a heartbeat and returns the node's desired revision.
// A new tunnel certificate fingerprint reaches the node's relay through the
// relay's desired state.
func (c *Core) AgentHeartbeat(n *types.Node, req *agentapi.HeartbeatRequest, remoteIP string) (*agentapi.HeartbeatResponse, error) {
	fp, err := normalizeFingerprint(req.TunnelCertFingerprint)
	if err != nil {
		return nil, err
	}
	ipv4, ipv6 := reportedIPs("", "", remoteIP)
	cols := updateColumns(req.Update)
	cols["agent_version"] = req.AgentVersion
	cols["agent_image"] = reportedImage(req.AgentImage)
	cols["ipv4"] = ipv4
	cols["ipv6"] = ipv6
	cols["last_seen"] = time.Now().Unix()
	cols["state"] = types.NodeStateOnline
	fpChanged := fp != "" && fp != n.TunnelCertFingerprint
	if fpChanged {
		cols["tunnel_cert_fingerprint"] = fp
	}

	ok := false
	rev := n.DesiredRevision
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		var err error
		if ok, err = tx.NodeRepo.RecordHeartbeat(n.ID, cols); err != nil || !ok || !fpChanged {
			return err
		}
		// the node row is locked, so its relay cannot change underneath us
		cur, err := tx.NodeRepo.LockByID(n.ID)
		if err != nil || cur == nil {
			return err
		}
		if rev, err = tx.NodeRepo.IncrementRevision(n.ID); err != nil {
			return err
		}
		_, err = tx.RelayRepo.IncrementRevision(cur.RelayID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		// disabled or token rotated between authentication and now
		return nil, ErrAgentUnauthorized
	}
	if n.State != types.NodeStateOnline {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeStateChanged, NodeID: &n.ID,
			Message: fmt.Sprintf("%s -> %s", n.State, types.NodeStateOnline)})
	}
	return &agentapi.HeartbeatResponse{DesiredRevision: rev}, nil
}

// reportedIPs prefers the addresses a relay reports (its PUBLIC_IPV4/6) and
// falls back to the address the request came from. Agents report none, so for
// nodes it always records the request's address.
func reportedIPs(ipv4, ipv6, remoteIP string) (string, string) {
	if ipv4 == "" && ipv6 == "" && remoteIP != "" {
		if strings.Contains(remoteIP, ":") {
			ipv6 = remoteIP
		} else {
			ipv4 = remoteIP
		}
	}
	return ipv4, ipv6
}

// MarkOfflineNodes sets nodes without a recent heartbeat to OFFLINE.
func (c *Core) MarkOfflineNodes(now time.Time) error {
	nodes, err := c.repos.NodeRepo.MarkOffline(now.Add(-NodeOfflineAfter).Unix())
	if err != nil {
		return err
	}
	for _, n := range nodes {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeStateChanged, NodeID: &n.ID,
			Message: fmt.Sprintf("%s -> %s (no heartbeat)", types.NodeStateOnline, types.NodeStateOffline)})
		logrus.WithField("node", n.Name).Warn("node went offline")
	}
	return nil
}

// DNSInterval is how often DNS is reconciled without a trigger.
const DNSInterval = 5 * time.Minute

// RunBackground runs the manager's periodic work until ctx ends.
func (c *Core) RunBackground(ctx context.Context) {
	go c.runDNS(ctx) // separate, so a slow DNS API never delays offline detection

	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := c.MarkOfflineNodes(now); err != nil {
				logrus.WithError(err).Error("offline detection failed")
			}
			if err := c.MarkOfflineRelays(now); err != nil {
				logrus.WithError(err).Error("relay offline detection failed")
			}
		}
	}
}

func (c *Core) runDNS(ctx context.Context) {
	t := time.NewTicker(DNSInterval)
	defer t.Stop()
	for {
		rctx, cancel := context.WithTimeout(ctx, time.Minute)
		if err := c.ReconcileDNS(rctx); err != nil && ctx.Err() == nil {
			logrus.WithError(err).Error("dns reconcile failed")
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.dnsTrigger:
		}
	}
}
