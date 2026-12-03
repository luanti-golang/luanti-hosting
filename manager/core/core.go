// Package core holds the manager's business logic, independent of HTTP.
package core

import (
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/sirupsen/logrus"
)

type Core struct {
	repos *db.Repositories
	cfg   *types.Config
}

func New(repos *db.Repositories, cfg *types.Config) *Core {
	return &Core{repos: repos, cfg: cfg}
}

// AddAuditLog stores an audit entry. Failures are logged, never returned:
// an audit problem must not break the action it records.
func (c *Core) AddAuditLog(l *types.AuditLog) {
	if err := c.repos.AuditLogRepo.Insert(l); err != nil {
		logrus.WithError(err).WithField("type", l.Type).Error("audit log insert failed")
	}
}
