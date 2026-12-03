package core

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

var (
	ErrNoCapacity     = errors.New("no node has room for another server")
	ErrServerRemoving = errors.New("server is being removed")
)

var (
	imageTag   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	playerName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,20}$`)
	// labels that name parts of the manager's own DNS tree
	reservedDNSNames = []string{"node", "relay"}
)

type ServerCreate struct {
	Name          string `json:"name"`
	DNSName       string `json:"dns_name"`
	NodeID        string `json:"node_id"` // empty: the manager picks one
	EngineVersion string `json:"engine_version"`
	UIVersion     string `json:"ui_version"`
	Admin         string `json:"admin"` // in-game admin; defaults to the user's name
}

type ServerUpdate struct {
	Name          string `json:"name"`
	EngineVersion string `json:"engine_version"`
	UIVersion     string `json:"ui_version"`
}

func validateDisplayName(name string) error {
	if strings.TrimSpace(name) == "" || len(name) > 64 {
		return invalid("name must be 1-64 characters")
	}
	return nil
}

func validateVersions(engine, ui string) error {
	if !imageTag.MatchString(engine) {
		return invalid("engine version must be an image tag, e.g. 5.12.0")
	}
	if !imageTag.MatchString(ui) {
		return invalid("mtui version must be an image tag, e.g. 1.80")
	}
	return nil
}

// CreateServer places a new server on a node, allocates its port and bumps the
// node's revision, all in one transaction per candidate node.
func (c *Core) CreateServer(userID, userName string, req *ServerCreate) (*types.Server, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.DNSName = strings.ToLower(strings.TrimSpace(req.DNSName))
	if req.EngineVersion == "" {
		req.EngineVersion = c.cfg.DefaultEngineVersion
	}
	if req.UIVersion == "" {
		req.UIVersion = c.cfg.DefaultUIVersion
	}
	if req.Admin == "" {
		req.Admin = "admin"
		if playerName.MatchString(userName) {
			req.Admin = userName
		}
	}

	if err := validateDisplayName(req.Name); err != nil {
		return nil, err
	}
	if !ValidateDNSLabel(req.DNSName) || slices.Contains(reservedDNSNames, req.DNSName) {
		return nil, invalid("address name must be a DNS label (a-z, 0-9 and '-', 1-63 characters) and not %s",
			strings.Join(reservedDNSNames, " or "))
	}
	if err := validateVersions(req.EngineVersion, req.UIVersion); err != nil {
		return nil, err
	}
	if !playerName.MatchString(req.Admin) {
		return nil, invalid("admin must be a valid player name (a-z, A-Z, 0-9, '_', '-', 1-20 characters)")
	}
	existing, err := c.repos.ServerRepo.GetByDNSName(req.DNSName)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, invalid("the address name %q is taken", req.DNSName)
	}

	candidates, err := c.placementCandidates(req.NodeID)
	if err != nil {
		return nil, err
	}
	for _, nodeID := range candidates {
		s := &types.Server{
			UserID:        userID,
			NodeID:        nodeID,
			Name:          req.Name,
			DNSName:       req.DNSName,
			EngineVersion: req.EngineVersion,
			UIVersion:     req.UIVersion,
			JWTKey:        newToken(),
			MtuiModKey:    newToken(),
			Admin:         req.Admin,
			State:         types.ServerStateCreated,
		}
		ok, err := c.insertOnNode(s)
		if isUniqueViolation(err, "server_dns_name") {
			return nil, invalid("the address name %q is taken", req.DNSName)
		}
		if err != nil {
			return nil, err
		}
		if ok {
			c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerCreated, UserID: &userID, NodeID: &nodeID, ServerID: &s.ID,
				Message: fmt.Sprintf("%s on port %d", s.DNSName, s.Port)})
			c.TriggerDNS()
			return s, nil
		}
	}
	return nil, ErrNoCapacity
}

// placementCandidates lists the nodes to try, best first: the chosen node, or
// all online nodes with the fewest servers first.
func (c *Core) placementCandidates(nodeID string) ([]string, error) {
	if nodeID != "" {
		n, err := c.repos.NodeRepo.GetByID(nodeID)
		if err != nil {
			return nil, err
		}
		if n == nil || !acceptsServers(n) {
			return nil, invalid("that node does not accept servers")
		}
		return []string{nodeID}, nil
	}
	choices, err := c.NodeChoices()
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(choices))
	for i, ch := range choices {
		ids[i] = ch.ID
	}
	return ids, nil
}

// acceptsServers: registered and not disabled. An offline node may still get
// servers chosen explicitly; they start once it is back.
func acceptsServers(n *types.Node) bool {
	return n.State == types.NodeStateOnline || n.State == types.NodeStateOffline
}

// insertOnNode inserts s with the lowest free port of its node. It returns
// false without error when the node is full.
func (c *Core) insertOnNode(s *types.Server) (bool, error) {
	inserted := false
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		n, err := tx.NodeRepo.LockByID(s.NodeID)
		if err != nil || n == nil || !acceptsServers(n) {
			return err
		}
		ports, err := tx.ServerRepo.UsedPorts(n.ID)
		if err != nil {
			return err
		}
		// max_servers 0 lets an admin drain a node: it keeps its servers but gets no new ones
		if len(ports) >= n.MaxServers {
			return nil
		}
		port := lowestFreePort(ports, n.PortRangeStart, n.PortRangeEnd)
		if port == 0 {
			return nil
		}
		s.Port = port
		if n.RelayID != nil {
			// a relayed server also needs a public port on the relay; the node
			// row is locked first, then the relay's, as everywhere
			r, err := tx.RelayRepo.LockByID(*n.RelayID)
			if err != nil || r == nil {
				return errOr(err, ErrNotFound)
			}
			used, err := tx.ServerRepo.UsedRelayPorts(r.ID)
			if err != nil {
				return err
			}
			rp := lowestFreePort(used, r.PortRangeStart, r.PortRangeEnd)
			if rp == 0 {
				return nil
			}
			s.RelayID, s.RelayPort = &r.ID, &rp
		}
		if err = tx.ServerRepo.Insert(s); err != nil {
			return err
		}
		if err = bumpNode(tx, n.ID); err != nil {
			return err
		}
		inserted = true
		return nil
	})
	return inserted, err
}

// lowestFreePort returns the lowest port in [start, end] not in used (sorted
// ascending), or 0 if the range is full.
func lowestFreePort(used []int, start, end int) int {
	p := start
	for _, u := range used {
		if u < p {
			continue
		}
		if u > p {
			break
		}
		p++
	}
	if p > end {
		return 0
	}
	return p
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

// NodeChoice is what users see of a node when they pick where a server goes.
type NodeChoice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Alias string `json:"alias"`
	Free  int    `json:"free"` // servers it can still take
}

// NodeChoices lists the online nodes with room, those with the fewest servers first.
func (c *Core) NodeChoices() ([]*NodeChoice, error) {
	nodes, err := c.repos.NodeRepo.GetByState(types.NodeStateOnline)
	if err != nil {
		return nil, err
	}
	list := []*NodeChoice{}
	used := map[string]int{}
	relays := map[string]int{} // relay id -> public ports still free
	for _, n := range nodes {
		count, err := c.repos.ServerRepo.CountByNodeID(n.ID)
		if err != nil {
			return nil, err
		}
		free := min(n.MaxServers-int(count), n.PortRangeEnd-n.PortRangeStart+1-int(count))
		if n.RelayID != nil {
			rf, ok := relays[*n.RelayID]
			if !ok {
				if rf, err = c.relayFreePorts(*n.RelayID); err != nil {
					return nil, err
				}
				relays[*n.RelayID] = rf
			}
			free = min(free, rf)
		}
		if free > 0 {
			list = append(list, &NodeChoice{ID: n.ID, Name: n.Name, Alias: n.Alias, Free: free})
			used[n.ID] = int(count)
		}
	}
	slices.SortStableFunc(list, func(a, b *NodeChoice) int { return used[a.ID] - used[b.ID] })
	return list, nil
}

// relayFreePorts is how many public ports a relay has left.
func (c *Core) relayFreePorts(relayID string) (int, error) {
	r, err := c.repos.RelayRepo.GetByID(relayID)
	if err != nil || r == nil {
		return 0, err
	}
	count, err := c.repos.ServerRepo.CountByRelayID(relayID)
	return relayFree(r, int(count)), err
}

// GetServerFor returns a server its owner or an admin may see. Others get
// ErrNotFound, so ids of other users' servers don't leak.
func (c *Core) GetServerFor(id string, claims *types.Claims) (*types.Server, error) {
	s, err := c.repos.ServerRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, ErrNotFound
	}
	if s.UserID == claims.UserID {
		return s, nil
	}
	// the role is read from the database, like RequireRole does
	u, err := c.repos.UserRepo.GetByID(claims.UserID)
	if err != nil {
		return nil, err
	}
	if u == nil || u.Role != types.UserRoleAdmin {
		return nil, ErrNotFound
	}
	return s, nil
}

// UpdateServer changes a server's name and versions. A version change bumps
// the node's revision, so the agent recreates the container.
func (c *Core) UpdateServer(s *types.Server, req *ServerUpdate, actorID string) (*types.Server, error) {
	if s.State == types.ServerStateRemoving {
		return nil, ErrServerRemoving
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := validateDisplayName(req.Name); err != nil {
		return nil, err
	}
	if err := validateVersions(req.EngineVersion, req.UIVersion); err != nil {
		return nil, err
	}
	versionsChanged := req.EngineVersion != s.EngineVersion || req.UIVersion != s.UIVersion
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		err := tx.ServerRepo.UpdateColumns(s.ID, map[string]any{
			"name":           req.Name,
			"engine_version": req.EngineVersion,
			"ui_version":     req.UIVersion,
		})
		if err == nil && versionsChanged {
			_, err = tx.NodeRepo.IncrementRevision(s.NodeID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if versionsChanged {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerUpdated, UserID: &actorID, NodeID: &s.NodeID, ServerID: &s.ID,
			Message: fmt.Sprintf("engine %s -> %s, mtui %s -> %s", s.EngineVersion, req.EngineVersion, s.UIVersion, req.UIVersion)})
	}
	return c.repos.ServerRepo.GetByID(s.ID)
}

// DeleteServer marks a server REMOVING. The agent removes its containers (and
// with purge its world) and reports REMOVED; then the row is deleted.
func (c *Core) DeleteServer(s *types.Server, purge bool, actorID string) (*types.Server, error) {
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		err := tx.ServerRepo.UpdateColumns(s.ID, map[string]any{
			"state":      types.ServerStateRemoving,
			"purge_data": purge,
		})
		if err == nil {
			err = bumpNode(tx, s.NodeID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if s.State != types.ServerStateRemoving {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerStateChanged, UserID: &actorID, NodeID: &s.NodeID, ServerID: &s.ID,
			Message: fmt.Sprintf("%s -> %s (purge: %v)", s.State, types.ServerStateRemoving, purge)})
	}
	c.TriggerDNS()
	return c.repos.ServerRepo.GetByID(s.ID)
}

// ForgetServer deletes a server's row right away, without waiting for the
// agent. For admins, when a node is gone for good: anything still running on
// the node stays there.
func (c *Core) ForgetServer(s *types.Server, actorID string) error {
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		err := tx.ServerRepo.Delete(s.ID)
		if err == nil {
			err = bumpNode(tx, s.NodeID)
		}
		return err
	})
	if err != nil {
		return err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerRemoved, UserID: &actorID, NodeID: &s.NodeID, ServerID: &s.ID,
		Message: s.DNSName + " (forgotten without the agent)"})
	c.TriggerDNS()
	return nil
}

// ServerFQDN is the server's DNS name, or "" without SERVER_DOMAIN_SUFFIX.
func (c *Core) ServerFQDN(s *types.Server) string {
	if c.cfg.ServerDomainSuffix == "" {
		return ""
	}
	return s.DNSName + c.cfg.ServerDomainSuffix
}

// NodeFQDN is the name of the node's A/AAAA records, or "" without SERVER_DOMAIN_SUFFIX.
func (c *Core) NodeFQDN(n *types.Node) string {
	if c.cfg.ServerDomainSuffix == "" {
		return ""
	}
	return n.Name + ".node" + c.cfg.ServerDomainSuffix
}

// ServerAddress is how players and admins reach a server.
type ServerAddress struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	GameAddress string `json:"game_address"` // host:port for the Luanti client
	UIURL       string `json:"ui_url"`       // mtui
	Relayed     bool   `json:"relayed"`
}

// ServerAddress computes a server's public address. It is the only place that
// does: the UI just shows it. Without a domain suffix it falls back to the IP
// of the node, or of the relay for a relayed server. r is the server's relay
// and only matters for relayed servers.
//
// Direct: {fqdn}:{port} and http://{fqdn}:{port}/. Relayed: {fqdn}:{relay_port}
// and https://{fqdn}/, which needs a name and HTTP routing on the relay.
func (c *Core) ServerAddress(s *types.Server, n *types.Node, r *types.Relay) *ServerAddress {
	if s.RelayID != nil && s.RelayPort != nil {
		a := &ServerAddress{Port: *s.RelayPort, Relayed: true}
		a.Host = c.ServerFQDN(s)
		if a.Host == "" && r != nil {
			a.Host = ipHost(r.PublicIPv4, r.PublicIPv6)
		}
		if a.Host == "" {
			return a
		}
		a.GameAddress = fmt.Sprintf("%s:%d", a.Host, a.Port)
		if r != nil && r.HTTPEnabled && c.ServerFQDN(s) != "" {
			a.UIURL = "https://" + a.Host + "/"
		}
		return a
	}
	host := c.ServerFQDN(s)
	if host == "" && n != nil {
		host = ipHost(n.IPv4, n.IPv6)
	}
	if host == "" {
		return &ServerAddress{Port: s.Port}
	}
	hostPort := fmt.Sprintf("%s:%d", host, s.Port)
	return &ServerAddress{Host: host, Port: s.Port, GameAddress: hostPort, UIURL: "http://" + hostPort + "/"}
}

// ipHost picks an address to use as a host: IPv4, else IPv6 in brackets.
func ipHost(ipv4, ipv6 string) string {
	switch {
	case ipv4 != "":
		return ipv4
	case ipv6 != "":
		return "[" + ipv6 + "]"
	}
	return ""
}

// DesiredState assembles what the node's agent should run.
func (c *Core) DesiredState(nodeID string) (*agentapi.DesiredState, error) {
	// the revision is read before the servers: if a change lands in between,
	// the agent gets newer servers with an older revision and simply fetches
	// again when the heartbeat announces the new one
	n, err := c.repos.NodeRepo.GetByID(nodeID)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, ErrNotFound
	}
	servers, err := c.repos.ServerRepo.GetByNodeID(nodeID)
	if err != nil {
		return nil, err
	}
	ds := &agentapi.DesiredState{Revision: n.DesiredRevision, Servers: []agentapi.DesiredServer{}}
	if n.RelayID != nil {
		r, err := c.repos.RelayRepo.GetByID(*n.RelayID)
		if err != nil {
			return nil, err
		}
		// until the relay has registered, its address and certificate are unknown
		if r != nil && r.TunnelCertFingerprint != "" {
			if host := c.relayEndpointHost(r); host != "" {
				ds.Relay = &agentapi.DesiredRelay{
					Endpoint:        net.JoinHostPort(host, strconv.Itoa(r.TunnelPort)),
					CertFingerprint: r.TunnelCertFingerprint,
				}
			}
		}
	}
	for _, s := range servers {
		presence := agentapi.ServerPresent
		if s.State == types.ServerStateRemoving || s.State == types.ServerStateRemoved {
			presence = agentapi.ServerAbsent
		}
		ds.Servers = append(ds.Servers, agentapi.DesiredServer{
			ID:            s.ID,
			FQDN:          c.ServerFQDN(s),
			Port:          s.Port,
			EngineVersion: s.EngineVersion,
			UIVersion:     s.UIVersion,
			JWTKey:        s.JWTKey,
			MtuiModKey:    s.MtuiModKey,
			Admin:         s.Admin,
			State:         presence,
			PurgeData:     s.PurgeData,
		})
	}
	return ds, nil
}

// agent state -> server state, for servers that should exist
var reportedStates = map[agentapi.ServerState]types.ServerState{
	agentapi.ServerSetup:    types.ServerStateSetup,
	agentapi.ServerStarting: types.ServerStateProvisioning,
	agentapi.ServerRunning:  types.ServerStateRunning,
	agentapi.ServerError:    types.ServerStateError,
}

// ApplyStatus records an agent's status report. Reports about servers of
// other nodes are ignored. A server being removed is deleted once the agent
// reports it REMOVED.
func (c *Core) ApplyStatus(n *types.Node, report *agentapi.StatusReport) error {
	if err := c.repos.NodeRepo.UpdateColumns(n.ID, map[string]any{"revision_applied": report.RevisionApplied}); err != nil {
		return err
	}
	servers, err := c.repos.ServerRepo.GetByNodeID(n.ID)
	if err != nil {
		return err
	}
	byID := map[string]*types.Server{}
	for _, s := range servers {
		byID[s.ID] = s
	}

	now := time.Now().Unix()
	removed := false
	for _, st := range report.Servers {
		s := byID[st.ID]
		if s == nil {
			continue
		}
		if s.State == types.ServerStateRemoving {
			if st.State != agentapi.ServerRemoved {
				continue
			}
			ok, err := c.repos.ServerRepo.DeleteRemoving(s.ID)
			if err != nil {
				return err
			}
			if ok {
				removed = true
				c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerRemoved, NodeID: &n.ID, ServerID: &s.ID, Message: s.DNSName})
			}
			continue
		}

		cols := map[string]any{
			"status_message":  truncate(st.Message, 1024),
			"status_updated":  now,
			"engine_state":    "",
			"engine_restarts": 0,
			"engine_image":    "",
			"ui_state":        "",
			"ui_image":        "",
		}
		if st.Engine != nil {
			cols["engine_state"] = truncate(st.Engine.State, 32)
			cols["engine_restarts"] = st.Engine.Restarts
			cols["engine_image"] = truncate(st.Engine.Image, 256)
		}
		if st.UI != nil {
			cols["ui_state"] = truncate(st.UI.State, 32)
			cols["ui_image"] = truncate(st.UI.Image, 256)
		}
		state, known := reportedStates[st.State]
		if known {
			cols["state"] = state
		}
		ok, err := c.repos.ServerRepo.UpdateStatus(s.ID, cols)
		if err != nil {
			return err
		}
		if ok && known && state != s.State {
			msg := fmt.Sprintf("%s -> %s", s.State, state)
			if st.Message != "" {
				msg += ": " + st.Message
			}
			c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerStateChanged, NodeID: &n.ID, ServerID: &s.ID,
				Message: truncate(msg, 1024)})
		}
	}
	if removed {
		c.TriggerDNS()
	}
	return nil
}

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
