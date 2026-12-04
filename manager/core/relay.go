package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/portlist"
	"github.com/sirupsen/logrus"
)

const RelayOfflineAfter = 60 * time.Second

// TraefikImage is the Traefik version in the generated relay compose file.
const TraefikImage = "traefik:v3"

var (
	ErrRelayUnauthorized = errors.New("invalid relay credentials")
	ErrRelayDisabled     = errors.New("relay is disabled")
	ErrRelayHasNodes     = errors.New("relay still has nodes")
)

type RelaySettings struct {
	Name           string `json:"name"`
	Alias          string `json:"alias"`
	PortRangeStart int    `json:"port_range_start"` // public UDP ports, one per server
	PortRangeEnd   int    `json:"port_range_end"`
	TunnelPort     int    `json:"tunnel_port"` // TCP and UDP port agents connect to
	// ComposeOptions shape the compose file returned on create; not stored
	ComposeOptions
	// RelayVersionOverride replaces the global relay version; empty follows it
	RelayVersionOverride string `json:"relay_version_override"`
}

// Traefik network modes for ComposeOptions.TraefikNetwork. With docker, the
// relay itself joins the existing Traefik's docker network and publishes its
// ports instead of using the host network.
const (
	TraefikNetworkHost   = "host"
	TraefikNetworkBridge = "bridge"
	TraefikNetworkDocker = "docker"
)

// MaxRelayPorts caps a relay's port range, and so the game ports a relay on a
// docker network publishes: every published port costs NAT rules and possibly
// a docker-proxy process. A relay created before the cap with a wider range
// keeps it, and may shrink it, but not grow or move it; on a docker network it
// still publishes at most MaxRelayPorts.
const MaxRelayPorts = 500

// relayHTTPPort is the relay's HTTP listener port for an external Traefik.
const relayHTTPPort = "7480"

// Where the relay listens and an external Traefik on a docker bridge network
// reaches it: the default docker0 gateway, which host.docker.internal resolves
// to with extra_hosts host-gateway.
const (
	bridgeHTTPListen = "172.17.0.1:7480"
	bridgeBackendURL = "http://host.docker.internal:7480"
)

// ComposeOptions only go into a generated compose file and are not stored.
type ComposeOptions struct {
	// ACMEEmail is for the bundled Traefik's certificates; empty uses
	// ACME_EMAIL. Not needed with ExternalTraefik.
	ACMEEmail string `json:"acme_email"`
	// ExternalTraefik leaves the bundled Traefik out: the relay writes its
	// routers into TraefikDynamicDir, the directory a Traefik already on the
	// host watches with its file provider.
	ExternalTraefik   bool   `json:"external_traefik"`
	TraefikDynamicDir string `json:"traefik_dynamic_dir"`
	// TraefikEntrypoint is that Traefik's TLS entrypoint; empty means websecure.
	TraefikEntrypoint string `json:"traefik_entrypoint"`
	// TraefikCertResolver is its ACME resolver; empty means none, for a
	// certificate it already has (e.g. a wildcard).
	TraefikCertResolver string `json:"traefik_certresolver"`
	// TraefikNetwork is where that Traefik runs: host (default), reaching the
	// relay on loopback; a docker bridge network, reaching the relay on the
	// host through the docker0 gateway; or docker, with the relay on that
	// Traefik's docker network.
	TraefikNetwork string `json:"traefik_network"`
	// TraefikDockerNetwork names the existing Traefik's docker network, for
	// TraefikNetwork docker.
	TraefikDockerNetwork string `json:"traefik_docker_network"`
	// PublishedUDPPorts are the game ports the relay publishes on a docker
	// network, e.g. "30000-30019,30100"; empty means the relay's whole port
	// range. All within the port range, at most MaxRelayPorts.
	PublishedUDPPorts string `json:"published_udp_ports"`
}

var (
	emailLike       = regexp.MustCompile(`^[^\s@"']+@[^\s@"']+$`)
	traefikNameLike = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	hostPathLike    = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
	// docker's rule for network names
	dockerNetworkLike = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

func (c *Core) validateRelaySettings(s *RelaySettings) error {
	if !ValidateDNSLabel(s.Name) {
		return invalid("name must be a DNS label: a-z, 0-9 and '-', 1-63 characters")
	}
	if len(s.Alias) > 256 {
		return invalid("alias is too long")
	}
	if s.PortRangeStart < 1024 || s.PortRangeEnd > 65535 || s.PortRangeStart > s.PortRangeEnd {
		return invalid("port range must be within 1024-65535 and start <= end")
	}
	if s.TunnelPort < 1024 || s.TunnelPort > 65535 {
		return invalid("tunnel port must be within 1024-65535")
	}
	if s.TunnelPort >= s.PortRangeStart && s.TunnelPort <= s.PortRangeEnd {
		return invalid("tunnel port must lie outside the public port range")
	}
	return validateUpdateVersion("relay version", s.RelayVersionOverride)
}

// composeOptions checks the options and fills in the defaults: the manager's
// ACME email, without which the bundled Traefik cannot get certificates for
// mtui, the external Traefik's entrypoint and network, and the published UDP
// ports, which must lie in the relay's port range portStart-portEnd.
func (c *Core) composeOptions(o ComposeOptions, portStart, portEnd int) (ComposeOptions, error) {
	if o.ACMEEmail != "" && !emailLike.MatchString(o.ACMEEmail) {
		return o, invalid("acme email is not a valid address")
	}
	if !o.ExternalTraefik {
		if o.ACMEEmail == "" {
			o.ACMEEmail = c.cfg.ACMEEmail
		}
		if o.ACMEEmail == "" {
			return o, invalid("an acme email is required (or set ACME_EMAIL on the manager)")
		}
		return o, nil
	}
	o.TraefikDynamicDir = strings.TrimRight(o.TraefikDynamicDir, "/")
	if !hostPathLike.MatchString(o.TraefikDynamicDir) || strings.Contains(o.TraefikDynamicDir, "..") {
		return o, invalid("traefik dynamic config directory must be an absolute path on the relay host")
	}
	if o.TraefikEntrypoint == "" {
		o.TraefikEntrypoint = "websecure"
	}
	if !traefikNameLike.MatchString(o.TraefikEntrypoint) {
		return o, invalid("traefik entrypoint is not a valid name")
	}
	if o.TraefikCertResolver != "" && !traefikNameLike.MatchString(o.TraefikCertResolver) {
		return o, invalid("traefik cert resolver is not a valid name")
	}
	switch o.TraefikNetwork {
	case "":
		o.TraefikNetwork = TraefikNetworkHost
	case TraefikNetworkHost, TraefikNetworkBridge, TraefikNetworkDocker:
	default:
		return o, invalid("traefik network must be host, bridge or docker")
	}
	if o.TraefikNetwork != TraefikNetworkDocker {
		return o, nil
	}
	if !dockerNetworkLike.MatchString(o.TraefikDockerNetwork) {
		return o, invalid("traefik docker network is not a valid docker network name")
	}
	if strings.TrimSpace(o.PublishedUDPPorts) == "" {
		o.PublishedUDPPorts = fmt.Sprintf("%d-%d", portStart, portEnd)
	}
	ports, err := portlist.Parse(o.PublishedUDPPorts, MaxRelayPorts)
	if err != nil {
		return o, invalid("published udp ports: %v", err)
	}
	if len(ports) == 0 {
		return o, invalid("published udp ports must name at least one port")
	}
	if ports[0] < portStart || ports[len(ports)-1] > portEnd {
		return o, invalid("published udp ports must lie within the port range %d-%d", portStart, portEnd)
	}
	o.PublishedUDPPorts = portlist.Format(ports)
	return o, nil
}

// CreateRelay creates a relay in state CREATED and returns its one-time
// registration token in plain text. Only the hash is stored.
func (c *Core) CreateRelay(s *RelaySettings, adminID string) (*types.Relay, string, error) {
	if err := c.validateRelaySettings(s); err != nil {
		return nil, "", err
	}
	if s.PortRangeEnd-s.PortRangeStart+1 > MaxRelayPorts {
		return nil, "", invalid("the port range must not span more than %d ports", MaxRelayPorts)
	}
	if _, err := c.composeOptions(s.ComposeOptions, s.PortRangeStart, s.PortRangeEnd); err != nil {
		return nil, "", err
	}
	existing, err := c.repos.RelayRepo.GetByName(s.Name)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		return nil, "", invalid("a relay named %q exists already", s.Name)
	}

	token := newToken()
	r := &types.Relay{
		Name:                  s.Name,
		Alias:                 s.Alias,
		State:                 types.RelayStateCreated,
		RegistrationTokenHash: hashToken(token),
		RegistrationExpires:   time.Now().Add(RegistrationTokenTTL).Unix(),
		TunnelPort:            s.TunnelPort,
		PortRangeStart:        s.PortRangeStart,
		PortRangeEnd:          s.PortRangeEnd,
		DesiredRevision:       1,
		RelayVersionOverride:  s.RelayVersionOverride,
	}
	if err = c.repos.RelayRepo.Insert(r); err != nil {
		if isUniqueViolation(err, "relay_name") {
			return nil, "", invalid("a relay named %q exists already", s.Name)
		}
		return nil, "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayCreated, UserID: &adminID, RelayID: &r.ID, Message: r.Name})
	return r, token, nil
}

// UpdateRelay changes a relay's settings. The name is fixed after creation,
// because DNS records and agents refer to it. The port range must still cover
// every relay port in use. The relay and the agents behind it fetch the new
// state on their next poll.
func (c *Core) UpdateRelay(id string, s *RelaySettings, adminID string) (*types.Relay, error) {
	r, err := c.repos.RelayRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrNotFound
	}
	s.Name = r.Name
	if err = c.validateRelaySettings(s); err != nil {
		return nil, err
	}

	err = c.repos.Transaction(func(tx *db.Repositories) error {
		// the lock keeps relay ports from being allocated outside the new range meanwhile
		if r, err = tx.RelayRepo.LockByID(id); err != nil || r == nil {
			return errOr(err, ErrNotFound)
		}
		if s.PortRangeEnd-s.PortRangeStart+1 > MaxRelayPorts &&
			(s.PortRangeStart < r.PortRangeStart || s.PortRangeEnd > r.PortRangeEnd) {
			return invalid("the port range must not span more than %d ports; a wider existing range may only shrink", MaxRelayPorts)
		}
		ports, err := tx.ServerRepo.UsedPorts(id)
		if err != nil {
			return err
		}
		for _, p := range ports {
			if p < s.PortRangeStart || p > s.PortRangeEnd {
				return invalid("port %d is in use and must stay inside the range", p)
			}
		}
		cols := map[string]any{
			"alias":            s.Alias,
			"port_range_start": s.PortRangeStart,
			"port_range_end":   s.PortRangeEnd,
			"tunnel_port":      s.TunnelPort,

			"relay_version_override": s.RelayVersionOverride,
		}
		if err = tx.RelayRepo.UpdateColumns(id, cols); err != nil {
			return err
		}
		// the tunnel port is part of the agents' desired state, the rest of the relay's
		return bumpRelayAndNodes(tx, id)
	})
	if err != nil {
		return nil, err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayUpdated, UserID: &adminID, RelayID: &id, Message: s.Name})
	return c.repos.RelayRepo.GetByID(id)
}

func errOr(err, def error) error {
	if err != nil {
		return err
	}
	return def
}

// bumpRelayAndNodes announces a change to a relay's desired state, and to the
// state of every agent behind it, in the caller's transaction.
func bumpRelayAndNodes(tx *db.Repositories, relayID string) error {
	if _, err := tx.RelayRepo.IncrementRevision(relayID); err != nil {
		return err
	}
	return tx.NodeRepo.IncrementRevisionByRelay(relayID)
}

// bumpNode announces a change to a node's servers: the node's desired state
// and its relay's. It locks the node row, so the relay cannot change
// underneath it.
func bumpNode(tx *db.Repositories, nodeID string) error {
	n, err := tx.NodeRepo.LockByID(nodeID)
	if err != nil || n == nil {
		return err
	}
	if _, err = tx.NodeRepo.IncrementRevision(nodeID); err != nil {
		return err
	}
	_, err = tx.RelayRepo.IncrementRevision(n.RelayID)
	return err
}

// RotateRelayToken invalidates the relay's secret and any open registration
// token, and returns a new registration token. The relay is CREATED again
// until it registers with the new token. opts are for the compose file the
// caller builds from the token; they are checked first, so that a rotation
// never leaves a token nobody can turn into a compose file.
func (c *Core) RotateRelayToken(id string, opts ComposeOptions, adminID string) (*types.Relay, string, error) {
	r, err := c.repos.RelayRepo.GetByID(id)
	if err != nil {
		return nil, "", err
	}
	if r == nil {
		return nil, "", ErrNotFound
	}
	if _, err = c.composeOptions(opts, r.PortRangeStart, r.PortRangeEnd); err != nil {
		return nil, "", err
	}
	token := newToken()
	cols := map[string]any{
		"token_hash":              "",
		"registration_token_hash": hashToken(token),
		"registration_expires":    time.Now().Add(RegistrationTokenTTL).Unix(),
	}
	if r.State != types.RelayStateDisabled {
		cols["state"] = types.RelayStateCreated
	}
	if err = c.repos.RelayRepo.UpdateColumns(id, cols); err != nil {
		return nil, "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayTokenRotated, UserID: &adminID, RelayID: &id})
	r, err = c.repos.RelayRepo.GetByID(id)
	return r, token, err
}

// SetRelayDisabled disables a relay (it is rejected from then on) or enables
// it again. An enabled relay is OFFLINE until its next heartbeat, or CREATED
// if it never registered. Disabling changes no desired state: nothing fails
// over automatically.
func (c *Core) SetRelayDisabled(id string, disabled bool, adminID string) (*types.Relay, error) {
	r, err := c.repos.RelayRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrNotFound
	}
	state := types.RelayStateDisabled
	if !disabled {
		state = types.RelayStateOffline
		if r.TokenHash == "" {
			state = types.RelayStateCreated
		}
	}
	if state == r.State {
		return r, nil
	}
	if err = c.repos.RelayRepo.UpdateColumns(id, map[string]any{"state": state}); err != nil {
		return nil, err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayStateChanged, UserID: &adminID, RelayID: &id,
		Message: fmt.Sprintf("%s -> %s", r.State, state)})
	r.State = state
	return r, nil
}

// DeleteRelay removes a relay that no node is assigned to.
func (c *Core) DeleteRelay(id, adminID string) error {
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		r, err := tx.RelayRepo.LockByID(id)
		if err != nil || r == nil {
			return errOr(err, ErrNotFound)
		}
		nodes, err := tx.NodeRepo.GetByRelayID(id)
		if err != nil {
			return err
		}
		if len(nodes) > 0 {
			return ErrRelayHasNodes
		}
		return tx.RelayRepo.Delete(id)
	})
	if err != nil {
		return err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayRemoved, UserID: &adminID, RelayID: &id})
	c.TriggerDNS()
	return nil
}

// RelayCompose is the docker-compose.yml an admin runs on the relay host: the
// relay, its updater and, unless opts.ExternalTraefik, Traefik in front of it
// for mtui. The registration token is the one-time token from CreateRelay or
// RotateRelayToken.
func (c *Core) RelayCompose(r *types.Relay, registrationToken string, opts ComposeOptions) (string, error) {
	opts, err := c.composeOptions(opts, r.PortRangeStart, r.PortRangeEnd)
	if err != nil {
		return "", err
	}
	q := yamlString
	image := c.installImage(c.cfg.RelayImage, db.SettingRelayVersion)
	docker := opts.ExternalTraefik && opts.TraefikNetwork == TraefikNetworkDocker
	// on the existing Traefik's docker network, under a name unique there
	alias := "luanti-relay-" + r.Name
	tunnelPort := strconv.Itoa(r.TunnelPort)
	var b strings.Builder
	if opts.ExternalTraefik {
		fmt.Fprintf(&b, "# The relay writes its routers to %s, for the Traefik already on this host:\n", opts.TraefikDynamicDir)
		fmt.Fprintf(&b, "#   --providers.file.directory=<that directory, as Traefik sees it> --providers.file.watch=true\n")
		switch opts.TraefikNetwork {
		case TraefikNetworkBridge:
			fmt.Fprintf(&b, "# On a docker bridge network, that Traefik reaches the relay at %s and needs\n", bridgeBackendURL)
			fmt.Fprintf(&b, "#   extra_hosts: [\"host.docker.internal:host-gateway\"]\n")
			fmt.Fprintf(&b, "# Port %s must not be reachable from the internet.\n", relayHTTPPort)
		case TraefikNetworkDocker:
			fmt.Fprintf(&b, "# The relay joins Traefik's docker network %q as %s and publishes its ports.\n", opts.TraefikDockerNetwork, alias)
			fmt.Fprintf(&b, "# That network must not be internal: the relay needs outbound access to the manager.\n")
			fmt.Fprintf(&b, "# Every container on it can reach the relay's plain HTTP port %s.\n", relayHTTPPort)
			fmt.Fprintf(&b, "# Only the UDP ports %s are published: servers on other ports of the range,\n", opts.PublishedUDPPorts)
			fmt.Fprintf(&b, "# or a changed tunnel port, show an error until this file is generated again.\n")
		default:
			fmt.Fprintf(&b, "# Port %s must not be reachable from the internet.\n", relayHTTPPort)
		}
	}
	volumes := []string{"/data/relay:/data/relay"}
	if opts.ExternalTraefik {
		volumes = append(volumes, opts.TraefikDynamicDir+":/traefik-dynamic")
	}
	fmt.Fprintf(&b, "services:\n")
	fmt.Fprintf(&b, "  relay:\n")
	fmt.Fprintf(&b, "    image: %s\n", q(image))
	if docker {
		ports := []string{tunnelPort + ":" + tunnelPort + "/tcp", tunnelPort + ":" + tunnelPort + "/udp"}
		udpPorts, _ := portlist.Parse(opts.PublishedUDPPorts, 0)
		for _, pr := range portlist.Ranges(udpPorts) {
			ports = append(ports, pr.String()+":"+pr.String()+"/udp")
		}
		fmt.Fprintf(&b, "    networks:\n")
		fmt.Fprintf(&b, "      traefik:\n")
		fmt.Fprintf(&b, "        aliases: %s\n", yamlList([]string{alias}))
		fmt.Fprintf(&b, "    ports:\n")
		for _, p := range ports {
			fmt.Fprintf(&b, "      - %s\n", q(p))
		}
	} else {
		fmt.Fprintf(&b, "    network_mode: host\n")
	}
	fmt.Fprintf(&b, "    restart: unless-stopped\n")
	fmt.Fprintf(&b, "    volumes: %s\n", yamlList(volumes))
	fmt.Fprintf(&b, "    environment:\n")
	fmt.Fprintf(&b, "      MANAGER_URL: %s\n", q(c.cfg.BaseURL))
	fmt.Fprintf(&b, "      RELAY_ID: %s\n", q(r.ID))
	fmt.Fprintf(&b, "      RELAY_TOKEN: %s\n", q(registrationToken))
	fmt.Fprintf(&b, "      TUNNEL_PORT: %s\n", q(tunnelPort))
	if opts.ExternalTraefik {
		fmt.Fprintf(&b, "      TRAEFIK_FILE: %s\n", q("/traefik-dynamic/"+alias+".yml"))
		fmt.Fprintf(&b, "      TRAEFIK_ENTRYPOINT: %s\n", q(opts.TraefikEntrypoint))
		fmt.Fprintf(&b, "      TRAEFIK_CERTRESOLVER: %s\n", q(opts.TraefikCertResolver))
		switch opts.TraefikNetwork {
		case TraefikNetworkBridge:
			fmt.Fprintf(&b, "      HTTP_LISTEN: %s\n", q(bridgeHTTPListen))
			fmt.Fprintf(&b, "      TRAEFIK_BACKEND_URL: %s\n", q(bridgeBackendURL))
		case TraefikNetworkDocker:
			// not published: only Traefik's network reaches it
			fmt.Fprintf(&b, "      HTTP_LISTEN: %s\n", q(":"+relayHTTPPort))
			fmt.Fprintf(&b, "      TRAEFIK_BACKEND_URL: %s\n", q("http://"+alias+":"+relayHTTPPort))
			fmt.Fprintf(&b, "      PUBLISHED_UDP_PORTS: %s\n", q(opts.PublishedUDPPorts))
			fmt.Fprintf(&b, "      PUBLISHED_TUNNEL_PORT: %s\n", q(tunnelPort))
		}
	}
	// the updater replaces the relay container when the manager names a new
	// version. It holds the docker socket, so the public-facing relay does not;
	// they share only the data dir, where the relay leaves the wanted version
	fmt.Fprintf(&b, "  updater:\n")
	fmt.Fprintf(&b, "    image: %s\n", q(image))
	fmt.Fprintf(&b, "    restart: unless-stopped\n")
	fmt.Fprintf(&b, "    command: [\"updater\"]\n")
	fmt.Fprintf(&b, "    network_mode: none\n")
	fmt.Fprintf(&b, "    volumes: [\"/var/run/docker.sock:/var/run/docker.sock\", \"/data/relay:/data/relay\"]\n")
	if docker {
		fmt.Fprintf(&b, "networks:\n")
		fmt.Fprintf(&b, "  traefik:\n")
		fmt.Fprintf(&b, "    external: true\n")
		fmt.Fprintf(&b, "    name: %s\n", q(opts.TraefikDockerNetwork))
	}
	if opts.ExternalTraefik {
		return b.String(), nil
	}
	fmt.Fprintf(&b, "  traefik:\n")
	fmt.Fprintf(&b, "    image: %s\n", q(TraefikImage))
	fmt.Fprintf(&b, "    network_mode: host\n")
	fmt.Fprintf(&b, "    restart: unless-stopped\n")
	fmt.Fprintf(&b, "    volumes: [\"/data/relay/acme:/acme\"]\n")
	fmt.Fprintf(&b, "    command:\n")
	for _, arg := range []string{
		"--entrypoints.web.address=:80",
		"--entrypoints.web.http.redirections.entrypoint.to=websecure",
		"--entrypoints.websecure.address=:443",
		"--certificatesresolvers.le.acme.email=" + opts.ACMEEmail,
		"--certificatesresolvers.le.acme.storage=/acme/acme.json",
		"--certificatesresolvers.le.acme.httpchallenge.entrypoint=web",
		"--providers.http.endpoint=http://127.0.0.1:7481/traefik/config",
		"--providers.http.pollinterval=5s",
	} {
		fmt.Fprintf(&b, "      - %s\n", q(arg))
	}
	return b.String(), nil
}

// yamlList writes a flow sequence of quoted strings.
func yamlList(items []string) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// yamlString quotes a value as a YAML scalar. JSON strings are valid YAML.
func yamlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// normalizeFingerprint lowercases a SHA-256 fingerprint, accepting colons. An
// empty one stays empty (not reported yet); anything else must be 64 hex chars.
func normalizeFingerprint(fp string) (string, error) {
	fp = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fp), ":", ""))
	if fp != "" && !fingerprintRegex.MatchString(fp) {
		return "", invalid("tunnel certificate fingerprint must be a SHA-256 in hex")
	}
	return fp, nil
}

var fingerprintRegex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// RelayFQDN is the name of the relay's A/AAAA records, or "" without SERVER_DOMAIN_SUFFIX.
func (c *Core) RelayFQDN(r *types.Relay) string {
	if c.cfg.ServerDomainSuffix == "" {
		return ""
	}
	return r.Name + ".relay" + c.cfg.ServerDomainSuffix
}

// relayEndpointHost is where agents dial the relay: its public address
// (IPv4 first), else its DNS name. The address works before DNS has caught up.
func (c *Core) relayEndpointHost(r *types.Relay) string {
	if r.PublicIPv4 != "" {
		return r.PublicIPv4
	}
	if r.PublicIPv6 != "" {
		return r.PublicIPv6
	}
	return c.RelayFQDN(r)
}

// RegisterRelay exchanges a relay's registration token for a permanent relay
// secret. The token is single-use and expires after RegistrationTokenTTL.
func (c *Core) RegisterRelay(req *agentapi.RelayRegisterRequest, remoteIP string) (string, error) {
	r, err := c.repos.RelayRepo.GetByID(req.RelayID)
	if err != nil {
		return "", err
	}
	if r == nil || !tokenMatches(req.RegistrationToken, r.RegistrationTokenHash) ||
		time.Now().Unix() > r.RegistrationExpires {
		return "", ErrRelayUnauthorized
	}
	if r.State == types.RelayStateDisabled {
		return "", ErrRelayDisabled
	}
	fp, err := normalizeFingerprint(req.TunnelCertFingerprint)
	if err != nil {
		return "", err
	}
	if fp == "" {
		return "", invalid("the registration needs the relay's tunnel certificate fingerprint")
	}

	secret := newToken()
	ipv4, ipv6 := reportedIPs(req.PublicIPv4, req.PublicIPv6, remoteIP)
	cols := map[string]any{
		"token_hash":              hashToken(secret),
		"registration_token_hash": "",
		"registration_expires":    0,
		"state":                   types.RelayStateOnline,
		"relay_version":           req.RelayVersion,
		"public_ipv4":             ipv4,
		"public_ipv6":             ipv6,
		"tunnel_cert_fingerprint": fp,
		"last_seen":               time.Now().Unix(),
	}
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		if err := tx.RelayRepo.UpdateColumns(r.ID, cols); err != nil {
			return err
		}
		// the agents behind it now learn the relay's address and certificate
		return bumpRelayAndNodes(tx, r.ID)
	})
	if err != nil {
		return "", err
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayRegistered, RelayID: &r.ID, Message: "relay " + req.RelayVersion})
	c.TriggerDNS()
	return secret, nil
}

// AuthenticateRelay checks a relay's id and secret and returns it.
func (c *Core) AuthenticateRelay(id, secret string) (*types.Relay, error) {
	r, err := c.repos.RelayRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil || !tokenMatches(secret, r.TokenHash) {
		return nil, ErrRelayUnauthorized
	}
	if r.State == types.RelayStateDisabled {
		return nil, ErrRelayDisabled
	}
	return r, nil
}

// RelayHeartbeat records a heartbeat and returns the relay's desired revision.
// A new certificate fingerprint or address reaches the agents behind the relay
// through their desired state.
func (c *Core) RelayHeartbeat(r *types.Relay, req *agentapi.RelayHeartbeatRequest, remoteIP string) (*agentapi.RelayHeartbeatResponse, error) {
	fp, err := normalizeFingerprint(req.TunnelCertFingerprint)
	if err != nil {
		return nil, err
	}
	ipv4, ipv6 := reportedIPs(req.PublicIPv4, req.PublicIPv6, remoteIP)
	cols := updateColumns(req.Update)
	cols["relay_version"] = req.RelayVersion
	cols["relay_image"] = reportedImage(req.RelayImage)
	cols["public_ipv4"] = ipv4
	cols["public_ipv6"] = ipv6
	cols["last_seen"] = time.Now().Unix()
	cols["state"] = types.RelayStateOnline
	fpChanged := fp != "" && fp != r.TunnelCertFingerprint
	if fpChanged {
		cols["tunnel_cert_fingerprint"] = fp
	}
	addrChanged := ipv4 != r.PublicIPv4 || ipv6 != r.PublicIPv6

	ok := false
	rev := r.DesiredRevision
	err = c.repos.Transaction(func(tx *db.Repositories) error {
		var err error
		if ok, err = tx.RelayRepo.RecordHeartbeat(r.ID, cols); err != nil || !ok {
			return err
		}
		if !fpChanged && !addrChanged {
			return nil
		}
		if err = bumpRelayAndNodes(tx, r.ID); err != nil {
			return err
		}
		cur, err := tx.RelayRepo.GetByID(r.ID)
		if cur != nil {
			rev = cur.DesiredRevision
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		// disabled or token rotated between authentication and now
		return nil, ErrRelayUnauthorized
	}
	if r.State != types.RelayStateOnline {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayStateChanged, RelayID: &r.ID,
			Message: fmt.Sprintf("%s -> %s", r.State, types.RelayStateOnline)})
	}
	if addrChanged {
		c.TriggerDNS()
	}
	return &agentapi.RelayHeartbeatResponse{DesiredRevision: rev}, nil
}

// MarkOfflineRelays sets relays without a recent heartbeat to OFFLINE. Their
// desired state stays as it is.
func (c *Core) MarkOfflineRelays(now time.Time) error {
	relays, err := c.repos.RelayRepo.MarkOffline(now.Add(-RelayOfflineAfter).Unix())
	if err != nil {
		return err
	}
	for _, r := range relays {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogRelayStateChanged, RelayID: &r.ID,
			Message: fmt.Sprintf("%s -> %s (no heartbeat)", types.RelayStateOnline, types.RelayStateOffline)})
		logrus.WithField("relay", r.Name).Warn("relay went offline")
	}
	return nil
}

// RelayDesiredState assembles what the relay should run: which agents may
// connect, which UDP ports it listens on and which hosts it routes.
func (c *Core) RelayDesiredState(relayID string) (*agentapi.RelayDesiredState, error) {
	// the revision is read before the rest, see DesiredState
	r, err := c.repos.RelayRepo.GetByID(relayID)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrNotFound
	}
	nodes, err := c.repos.NodeRepo.GetByRelayID(relayID)
	if err != nil {
		return nil, err
	}
	servers, err := c.repos.ServerRepo.GetByRelayID(relayID)
	if err != nil {
		return nil, err
	}

	ds := &agentapi.RelayDesiredState{
		Revision:   r.DesiredRevision,
		TunnelPort: r.TunnelPort,
		Nodes:      []agentapi.RelayNode{},
		UDPRoutes:  []agentapi.UDPRoute{},
		HTTPRoutes: []agentapi.HTTPRoute{},
	}
	active := map[string]bool{}
	for _, n := range nodes {
		if n.State == types.NodeStateDisabled {
			continue
		}
		active[n.ID] = true
		ds.Nodes = append(ds.Nodes, agentapi.RelayNode{NodeID: n.ID, CertFingerprint: n.TunnelCertFingerprint})
	}
	for _, s := range servers {
		if !active[s.NodeID] || s.State == types.ServerStateRemoving || s.State == types.ServerStateRemoved {
			continue
		}
		ds.UDPRoutes = append(ds.UDPRoutes, agentapi.UDPRoute{ServerID: s.ID, PublicPort: s.Port, NodeID: s.NodeID})
		// routing by Host needs a name
		if fqdn := c.ServerFQDN(s); fqdn != "" {
			ds.HTTPRoutes = append(ds.HTTPRoutes, agentapi.HTTPRoute{ServerID: s.ID, FQDN: fqdn, NodeID: s.NodeID})
		}
	}
	return ds, nil
}

// ApplyRelayStatus records a relay's status report. Entries about nodes or
// servers that are not behind this relay are ignored.
func (c *Core) ApplyRelayStatus(r *types.Relay, report *agentapi.RelayStatusReport) error {
	if err := c.repos.RelayRepo.UpdateColumns(r.ID, map[string]any{"revision_applied": report.RevisionApplied}); err != nil {
		return err
	}
	nodes, err := c.repos.NodeRepo.GetByRelayID(r.ID)
	if err != nil {
		return err
	}
	nodeIDs := map[string]bool{}
	for _, n := range nodes {
		nodeIDs[n.ID] = true
	}
	for _, t := range report.Nodes {
		if !nodeIDs[t.NodeID] {
			continue
		}
		since := t.Since
		if !t.Connected {
			since = 0
		}
		err = c.repos.NodeRepo.UpdateColumns(t.NodeID, map[string]any{
			"tunnel_connected": t.Connected,
			"tunnel_since":     since,
			"tunnel_rx_bytes":  max(t.RxBytes, 0),
			"tunnel_tx_bytes":  max(t.TxBytes, 0),
		})
		if err != nil {
			return err
		}
	}

	servers, err := c.repos.ServerRepo.GetByRelayID(r.ID)
	if err != nil {
		return err
	}
	serverIDs := map[string]bool{}
	for _, s := range servers {
		serverIDs[s.ID] = true
	}
	for _, rt := range report.Routes {
		if !serverIDs[rt.ServerID] {
			continue
		}
		state := rt.State
		if state != types.RelayRouteOK {
			state = types.RelayRouteError
		}
		err = c.repos.ServerRepo.UpdateColumns(rt.ServerID, map[string]any{
			"relay_state":   state,
			"relay_message": truncate(rt.Message, 1024),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// AssignNodeRelay moves a node behind another relay. A node always has one:
// there is no direct access to go back to. It allocates ports on the new
// relay for the node's servers and bumps the revisions of the node and of
// both relays, so the new relay opens its listeners and the agent dials it on
// their next reconcile. Player addresses change and every engine restarts on
// its new port, which the UI warns about.
func (c *Core) AssignNodeRelay(nodeID, relayID, adminID string) (*types.Node, error) {
	if relayID == "" {
		return nil, invalid("a node needs a relay: players reach its servers only through one")
	}
	var from string
	err := c.repos.Transaction(func(tx *db.Repositories) error {
		n, err := tx.NodeRepo.LockByID(nodeID)
		if err != nil || n == nil {
			return errOr(err, ErrNotFound)
		}
		from = n.RelayID
		if from == relayID {
			return nil
		}

		servers, err := tx.ServerRepo.GetByNodeID(nodeID)
		if err != nil {
			return err
		}
		r, err := tx.RelayRepo.LockByID(relayID)
		if err != nil || r == nil {
			return errOr(err, ErrNotFound)
		}
		if r.State == types.RelayStateDisabled {
			return invalid("that relay is disabled")
		}
		used, err := tx.ServerRepo.UsedPorts(relayID)
		if err != nil {
			return err
		}
		ports := make([]int, len(servers))
		for i := range servers {
			p := lowestFreePort(used, r.PortRangeStart, r.PortRangeEnd)
			if p == 0 {
				return ErrNoCapacity
			}
			ports[i] = p
			used = insertSorted(used, p)
		}

		for i, s := range servers {
			cols := map[string]any{"relay_id": relayID, "port": ports[i], "relay_state": "", "relay_message": ""}
			if err = tx.ServerRepo.UpdateColumns(s.ID, cols); err != nil {
				return err
			}
		}
		cols := map[string]any{
			"relay_id": relayID, "tunnel_connected": false, "tunnel_since": 0, "tunnel_rx_bytes": 0, "tunnel_tx_bytes": 0,
		}
		if err = tx.NodeRepo.UpdateColumns(nodeID, cols); err != nil {
			return err
		}
		if _, err = tx.NodeRepo.IncrementRevision(nodeID); err != nil {
			return err
		}
		for _, id := range []string{from, relayID} {
			if _, err = tx.RelayRepo.IncrementRevision(id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if from != relayID {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogNodeRelayChanged, UserID: &adminID, NodeID: &nodeID,
			Message: fmt.Sprintf("relay %q -> %q", from, relayID)})
		c.TriggerDNS()
	}
	return c.repos.NodeRepo.GetByID(nodeID)
}

// insertSorted adds v to the ascending list.
func insertSorted(list []int, v int) []int {
	i := 0
	for i < len(list) && list[i] < v {
		i++
	}
	list = append(list, 0)
	copy(list[i+1:], list[i:])
	list[i] = v
	return list
}

// relayFree is how many more servers a relay has public ports for.
func relayFree(r *types.Relay, used int) int {
	return r.PortRangeEnd - r.PortRangeStart + 1 - used
}
