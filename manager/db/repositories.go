package db

import "gorm.io/gorm"

type Repositories struct {
	UserRepo     *UserRepository
	NodeRepo     *NodeRepository
	ServerRepo   *ServerRepository
	RelayRepo    *RelayRepository
	AuditLogRepo *AuditLogRepository
	SettingRepo  *SettingRepository
	g            *gorm.DB
}

func NewRepositories(g *gorm.DB) *Repositories {
	return &Repositories{
		UserRepo:     &UserRepository{g: g},
		NodeRepo:     &NodeRepository{g: g},
		ServerRepo:   &ServerRepository{g: g},
		RelayRepo:    &RelayRepository{g: g},
		AuditLogRepo: &AuditLogRepository{g: g},
		SettingRepo:  &SettingRepository{g: g},
		g:            g,
	}
}

// Transaction runs fn with repositories bound to one database transaction.
// It commits when fn returns nil and rolls back otherwise. Changes to a node's
// servers and the matching desired_revision increment go through here.
func (r *Repositories) Transaction(fn func(tx *Repositories) error) error {
	return r.g.Transaction(func(tx *gorm.DB) error {
		return fn(NewRepositories(tx))
	})
}
