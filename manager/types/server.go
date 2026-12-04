package types

type ServerState string

const (
	ServerStateCreated      ServerState = "CREATED"
	ServerStateProvisioning ServerState = "PROVISIONING"
	ServerStateSetup        ServerState = "SETUP" // waiting for a game to be installed in mtui
	ServerStateRunning      ServerState = "RUNNING"
	ServerStateError        ServerState = "ERROR"
	ServerStateRemoving     ServerState = "REMOVING"
	ServerStateRemoved      ServerState = "REMOVED"
)

type Server struct {
	ID      string `json:"id" gorm:"primarykey;column:id"`
	UserID  string `json:"user_id" gorm:"column:user_id"`
	NodeID  string `json:"node_id" gorm:"column:node_id"`
	Name    string `json:"name" gorm:"column:name"`
	DNSName string `json:"dns_name" gorm:"column:dns_name"`
	// Port is the public UDP port on the server's relay; the engine listens
	// on it inside its container too
	Port          int         `json:"port" gorm:"column:port"`
	EngineVersion string      `json:"engine_version" gorm:"column:engine_version"`
	UIVersion     string      `json:"ui_version" gorm:"column:ui_version"`
	JWTKey        string      `json:"-" gorm:"column:jwt_key"`
	MtuiModKey    string      `json:"-" gorm:"column:mtui_mod_key"`
	Admin         string      `json:"admin" gorm:"column:admin"`
	State         ServerState `json:"state" gorm:"column:state"`
	StatusMessage string      `json:"status_message" gorm:"column:status_message"`
	Created       int64       `json:"created" gorm:"column:created"`
	PurgeData     bool        `json:"purge_data" gorm:"column:purge_data"`

	// last status report from the agent
	EngineState    string `json:"engine_state" gorm:"column:engine_state"`
	EngineRestarts int    `json:"engine_restarts" gorm:"column:engine_restarts"`
	EngineImage    string `json:"engine_image" gorm:"column:engine_image"`
	UIState        string `json:"ui_state" gorm:"column:ui_state"`
	UIImage        string `json:"ui_image" gorm:"column:ui_image"`
	StatusUpdated  int64  `json:"status_updated" gorm:"column:status_updated"`

	// RelayID copies the node's relay, so the unique port constraint can
	// live on this table.
	RelayID      string `json:"relay_id" gorm:"column:relay_id"`
	RelayState   string `json:"relay_state" gorm:"column:relay_state"` // route status the relay last reported
	RelayMessage string `json:"relay_message" gorm:"column:relay_message"`
}

func (*Server) TableName() string {
	return "server"
}
