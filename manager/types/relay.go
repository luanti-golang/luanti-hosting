package types

type RelayState string

const (
	RelayStateCreated  RelayState = "CREATED"
	RelayStateOnline   RelayState = "ONLINE"
	RelayStateOffline  RelayState = "OFFLINE"
	RelayStateDisabled RelayState = "DISABLED"
)

// Route states a relay reports per server.
const (
	RelayRouteOK    = "OK"
	RelayRouteError = "ERROR"
)

type Relay struct {
	ID                    string     `json:"id" gorm:"primarykey;column:id"`
	Name                  string     `json:"name" gorm:"column:name"`
	Alias                 string     `json:"alias" gorm:"column:alias"`
	State                 RelayState `json:"state" gorm:"column:state"`
	TokenHash             string     `json:"-" gorm:"column:token_hash"`
	RegistrationTokenHash string     `json:"-" gorm:"column:registration_token_hash"`
	RegistrationExpires   int64      `json:"registration_expires" gorm:"column:registration_expires"`
	PublicIPv4            string     `json:"public_ipv4" gorm:"column:public_ipv4"`
	PublicIPv6            string     `json:"public_ipv6" gorm:"column:public_ipv6"`
	RelayVersion          string     `json:"relay_version" gorm:"column:relay_version"`
	LastSeen              int64      `json:"last_seen" gorm:"column:last_seen"`
	TunnelPort            int        `json:"tunnel_port" gorm:"column:tunnel_port"`
	TunnelCertFingerprint string     `json:"tunnel_cert_fingerprint" gorm:"column:tunnel_cert_fingerprint"`
	PortRangeStart        int        `json:"port_range_start" gorm:"column:port_range_start"`
	PortRangeEnd          int        `json:"port_range_end" gorm:"column:port_range_end"`
	DesiredRevision       int64      `json:"desired_revision" gorm:"column:desired_revision"`
	RevisionApplied       int64      `json:"revision_applied" gorm:"column:revision_applied"`
	Created               int64      `json:"created" gorm:"column:created"`

	// RelayImage is the image the relay runs, as its updater reported it.
	RelayImage           string `json:"relay_image" gorm:"column:relay_image"`
	RelayVersionOverride string `json:"relay_version_override" gorm:"column:relay_version_override"`
	UpdateState          string `json:"update_state" gorm:"column:update_state"`
	UpdateMessage        string `json:"update_message" gorm:"column:update_message"`
}

func (*Relay) TableName() string {
	return "relay"
}
