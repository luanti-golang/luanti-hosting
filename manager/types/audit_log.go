package types

type AuditLogType string

const (
	AuditLogUserCreated  AuditLogType = "user_created"
	AuditLogUserLoggedIn AuditLogType = "user_logged_in"

	AuditLogNodeCreated        AuditLogType = "node_created"
	AuditLogNodeRegistered     AuditLogType = "node_registered"
	AuditLogNodeTokenRotated   AuditLogType = "node_token_rotated"
	AuditLogNodeStateChanged   AuditLogType = "node_state_changed"
	AuditLogNodeRemoved        AuditLogType = "node_removed"
	AuditLogNodeRelayChanged   AuditLogType = "node_relay_changed"
	AuditLogRelayCreated       AuditLogType = "relay_created"
	AuditLogRelayRegistered    AuditLogType = "relay_registered"
	AuditLogRelayTokenRotated  AuditLogType = "relay_token_rotated"
	AuditLogRelayStateChanged  AuditLogType = "relay_state_changed"
	AuditLogRelayUpdated       AuditLogType = "relay_updated"
	AuditLogRelayRemoved       AuditLogType = "relay_removed"
	AuditLogServerCreated      AuditLogType = "server_created"
	AuditLogServerUpdated      AuditLogType = "server_updated"
	AuditLogServerStateChanged AuditLogType = "server_state_changed"
	AuditLogServerRemoved      AuditLogType = "server_removed"
	AuditLogServerMtuiLogin    AuditLogType = "server_mtui_login"
	AuditLogUpdateSettings     AuditLogType = "update_settings"
	AuditLogNodeUpdated        AuditLogType = "node_updated"
)

type AuditLog struct {
	ID        string       `json:"id" gorm:"primarykey;column:id"`
	Type      AuditLogType `json:"type" gorm:"column:type"`
	UserID    *string      `json:"user_id" gorm:"column:user_id"`
	NodeID    *string      `json:"node_id" gorm:"column:node_id"`
	ServerID  *string      `json:"server_id" gorm:"column:server_id"`
	RelayID   *string      `json:"relay_id" gorm:"column:relay_id"`
	Message   string       `json:"message" gorm:"column:message"`
	Timestamp int64        `json:"timestamp" gorm:"column:timestamp"`
}

func (*AuditLog) TableName() string {
	return "audit_log"
}

type AuditLogSearch struct {
	FromTimestamp int64         `json:"from_timestamp"`
	ToTimestamp   int64         `json:"to_timestamp"`
	Type          *AuditLogType `json:"type"`
	UserID        *string       `json:"user_id"`
	NodeID        *string       `json:"node_id"`
	ServerID      *string       `json:"server_id"`
	RelayID       *string       `json:"relay_id"`
	Limit         int           `json:"limit"`
}
