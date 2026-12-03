package types

type NodeState string

const (
	NodeStateCreated  NodeState = "CREATED"
	NodeStateOnline   NodeState = "ONLINE"
	NodeStateOffline  NodeState = "OFFLINE"
	NodeStateDisabled NodeState = "DISABLED"
)

type Node struct {
	ID                    string    `json:"id" gorm:"primarykey;column:id"`
	Name                  string    `json:"name" gorm:"column:name"`
	Alias                 string    `json:"alias" gorm:"column:alias"`
	State                 NodeState `json:"state" gorm:"column:state"`
	TokenHash             string    `json:"-" gorm:"column:token_hash"`
	RegistrationTokenHash string    `json:"-" gorm:"column:registration_token_hash"`
	RegistrationExpires   int64     `json:"registration_expires" gorm:"column:registration_expires"`
	IPv4                  string    `json:"ipv4" gorm:"column:ipv4"`
	IPv6                  string    `json:"ipv6" gorm:"column:ipv6"`
	AgentVersion          string    `json:"agent_version" gorm:"column:agent_version"`
	DockerVersion         string    `json:"docker_version" gorm:"column:docker_version"`
	LastSeen              int64     `json:"last_seen" gorm:"column:last_seen"`
	MaxServers            int       `json:"max_servers" gorm:"column:max_servers"`
	PortRangeStart        int       `json:"port_range_start" gorm:"column:port_range_start"`
	PortRangeEnd          int       `json:"port_range_end" gorm:"column:port_range_end"`
	DesiredRevision       int64     `json:"desired_revision" gorm:"column:desired_revision"`
	RevisionApplied       int64     `json:"revision_applied" gorm:"column:revision_applied"`
	Created               int64     `json:"created" gorm:"column:created"`

	// RelayID is the relay the node is behind; nil means players reach it directly
	RelayID               *string `json:"relay_id" gorm:"column:relay_id"`
	TunnelCertFingerprint string  `json:"tunnel_cert_fingerprint" gorm:"column:tunnel_cert_fingerprint"`
	// tunnel status as last reported by the relay
	TunnelConnected bool  `json:"tunnel_connected" gorm:"column:tunnel_connected"`
	TunnelSince     int64 `json:"tunnel_since" gorm:"column:tunnel_since"`
	TunnelRxBytes   int64 `json:"tunnel_rx_bytes" gorm:"column:tunnel_rx_bytes"`
	TunnelTxBytes   int64 `json:"tunnel_tx_bytes" gorm:"column:tunnel_tx_bytes"`
}

func (*Node) TableName() string {
	return "node"
}
