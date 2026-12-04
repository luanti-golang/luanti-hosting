package agentapi

// The manager <-> relay contract. It lives next to the agent's because both
// are small, versioned REST contracts that the manager serves.

// RelayProtocolVersion is sent by relays in the RelayProtocolHeader on every
// call. Like the agent's, the manager accepts a range of versions and answers
// anything else with 426 Upgrade Required.
const (
	RelayProtocolVersion    = 1
	MinRelayProtocolVersion = 1
)

const (
	RelayProtocolHeader = "X-Relay-Protocol"
	RelayBasePath       = "/api/relay/v1"
)

// POST {RelayBasePath}/register

type RelayRegisterRequest struct {
	RelayID               string `json:"relay_id"`
	RegistrationToken     string `json:"registration_token"`
	RelayVersion          string `json:"relay_version"`
	PublicIPv4            string `json:"public_ipv4,omitempty"`
	PublicIPv6            string `json:"public_ipv6,omitempty"`
	TunnelCertFingerprint string `json:"tunnel_cert_fingerprint"`
}

type RelayRegisterResponse struct {
	RelaySecret string `json:"relay_secret"`
}

// GET {RelayBasePath}/whoami, unauthenticated

// RelayWhoamiResponse is the address the manager sees a request come from.
// A relay asks once over IPv4 and once over IPv6 to learn its public
// addresses when PUBLIC_IPV4/PUBLIC_IPV6 are not set.
type RelayWhoamiResponse struct {
	IP string `json:"ip"`
}

// POST {RelayBasePath}/heartbeat

type RelayHeartbeatRequest struct {
	RelayVersion string `json:"relay_version"`
	// RelayImage is the image the relay's container runs, as its updater
	// reported it; empty without an updater.
	RelayImage            string        `json:"relay_image,omitempty"`
	Update                *UpdateStatus `json:"update,omitempty"`
	PublicIPv4            string        `json:"public_ipv4,omitempty"`
	PublicIPv6            string        `json:"public_ipv6,omitempty"`
	TunnelCertFingerprint string        `json:"tunnel_cert_fingerprint"`
}

type RelayHeartbeatResponse struct {
	DesiredRevision int64 `json:"desired_revision"`
}

// GET {RelayBasePath}/desired-state

type RelayDesiredState struct {
	Revision   int64 `json:"revision"`
	TunnelPort int   `json:"tunnel_port"`
	// Nodes are the agents the relay accepts on its tunnel. A node whose agent
	// has not reported a certificate yet has an empty CertFingerprint and must
	// be rejected until the next desired state brings it.
	Nodes      []RelayNode `json:"nodes"`
	UDPRoutes  []UDPRoute  `json:"udp_routes"`
	HTTPRoutes []HTTPRoute `json:"http_routes"`
}

type RelayNode struct {
	NodeID          string `json:"node_id"`
	CertFingerprint string `json:"cert_fingerprint"`
}

// UDPRoute forwards a public UDP port on the relay to a server's engine,
// through the tunnel of the node it runs on. The agent knows the engine.
type UDPRoute struct {
	ServerID   string `json:"server_id"`
	PublicPort int    `json:"public_port"`
	NodeID     string `json:"node_id"`
}

// HTTPRoute forwards requests for FQDN to a server's mtui, through the tunnel
// of the node it runs on.
type HTTPRoute struct {
	ServerID string `json:"server_id"`
	FQDN     string `json:"fqdn"`
	NodeID   string `json:"node_id"`
}

// POST {RelayBasePath}/status

type RelayStatusReport struct {
	RevisionApplied int64         `json:"revision_applied"`
	Nodes           []TunnelState `json:"nodes"`
	Routes          []RouteStatus `json:"routes"`
}

type TunnelState struct {
	NodeID    string `json:"node_id"`
	Connected bool   `json:"connected"`
	Since     int64  `json:"since,omitempty"` // unix time the tunnel was established
	RxBytes   int64  `json:"rx_bytes"`
	TxBytes   int64  `json:"tx_bytes"`
}

type RouteStatus struct {
	ServerID string `json:"server_id"`
	State    string `json:"state"` // OK | ERROR
	Message  string `json:"message,omitempty"`
}

// RelayAuthorizationHeader builds the bearer value relays send after registering.
func RelayAuthorizationHeader(relayID, secret string) string {
	return "Bearer " + relayID + ":" + secret
}
