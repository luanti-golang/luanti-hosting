// Package agentapi holds the REST contract between the manager and its agents.
// Both binaries import it, so the wire format cannot drift between them.
package agentapi

// ProtocolVersion is sent by agents in the ProtocolHeader on every call.
// The manager accepts MinProtocolVersion up to ProtocolVersion and answers
// anything else with 426 Upgrade Required. The manager is upgraded first: when
// ProtocolVersion is raised, MinProtocolVersion stays at the previous value
// until no agent speaks it any more, so agents can be updated one by one.
// Version 2: every node is behind a relay; agents publish no host ports.
const (
	ProtocolVersion    = 2
	MinProtocolVersion = 2
)

const (
	ProtocolHeader = "X-Agent-Protocol"
	BasePath       = "/api/agent/v1"
)

// POST {BasePath}/register

type RegisterRequest struct {
	AgentID           string `json:"agent_id"`
	RegistrationToken string `json:"registration_token"`
	AgentVersion      string `json:"agent_version"`
	DockerVersion     string `json:"docker_version"`
}

type RegisterResponse struct {
	AgentSecret string `json:"agent_secret"`
}

// POST {BasePath}/heartbeat

type HeartbeatRequest struct {
	AgentVersion string `json:"agent_version"`
	// AgentImage is the image reference the agent's container runs, e.g.
	// ghcr.io/org/luanti-hosting-agent:1.2.0; empty if it cannot tell.
	AgentImage string `json:"agent_image,omitempty"`
	// Update describes a self-update that failed or is in progress.
	Update     *UpdateStatus      `json:"update,omitempty"`
	DiskFree   int64              `json:"disk_free"`
	Containers []ManagedContainer `json:"containers"`

	// TunnelCertFingerprint is the SHA-256 of the agent's tunnel certificate,
	// reported once it exists. The manager passes it on to the relay.
	TunnelCertFingerprint string `json:"tunnel_cert_fingerprint,omitempty"`
	// Tunnel is the agent's own view of its relay connection. Informational:
	// the manager shows the relay's view.
	Tunnel *TunnelInfo `json:"tunnel,omitempty"`
}

type TunnelInfo struct {
	Connected bool  `json:"connected"`
	Since     int64 `json:"since,omitempty"`
}

type ManagedContainer struct {
	ServerID string `json:"server_id"`
	Role     string `json:"role"` // engine | ui
	Name     string `json:"name"`
	Image    string `json:"image"`
	State    string `json:"state"`
}

type HeartbeatResponse struct {
	DesiredRevision int64 `json:"desired_revision"`
}

// GET {BasePath}/desired-state

type ServerPresence string

const (
	ServerPresent ServerPresence = "PRESENT"
	ServerAbsent  ServerPresence = "ABSENT"
)

type DesiredState struct {
	Revision int64 `json:"revision"`
	// Relay is the relay every node is behind. It is absent only until the
	// relay has registered and its address and certificate are known; until
	// then the node's servers run but nobody can reach them.
	Relay   *DesiredRelay   `json:"relay,omitempty"`
	Servers []DesiredServer `json:"servers"`
}

type DesiredRelay struct {
	Endpoint        string `json:"endpoint"`         // host:tunnel_port
	CertFingerprint string `json:"cert_fingerprint"` // the relay's tunnel certificate, pinned by the agent
}

type DesiredServer struct {
	ID   string `json:"id"`
	FQDN string `json:"fqdn"`
	// Port is the server's public UDP port on the relay. The engine listens
	// on the same port inside its container, so announcements carry the
	// right one; nothing is published on the node.
	Port          int            `json:"port"`
	EngineVersion string         `json:"engine_version"`
	UIVersion     string         `json:"ui_version"`
	JWTKey        string         `json:"jwt_key"`
	MtuiModKey    string         `json:"mtui_mod_key"`
	Admin         string         `json:"admin"`
	State         ServerPresence `json:"state"`
	PurgeData     bool           `json:"purge_data"`
}

// POST {BasePath}/status

type ServerState string

const (
	ServerSetup    ServerState = "SETUP"
	ServerStarting ServerState = "STARTING"
	ServerRunning  ServerState = "RUNNING"
	ServerError    ServerState = "ERROR"
	ServerRemoved  ServerState = "REMOVED"
)

type StatusReport struct {
	RevisionApplied int64          `json:"revision_applied"`
	Servers         []ServerStatus `json:"servers"`
}

type ServerStatus struct {
	ID      string          `json:"id"`
	State   ServerState     `json:"state"`
	Message string          `json:"message,omitempty"`
	Engine  *ContainerState `json:"engine,omitempty"`
	UI      *ContainerState `json:"ui,omitempty"`
}

type ContainerState struct {
	State    string `json:"state"`
	Restarts int    `json:"restarts"`
	Image    string `json:"image"`
}

// ErrorResponse is the body of every non-2xx answer.
type ErrorResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// AuthorizationHeader builds the bearer value agents send after registering.
func AuthorizationHeader(agentID, secret string) string {
	return "Bearer " + agentID + ":" + secret
}
