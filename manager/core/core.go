// Package core holds the manager's business logic, independent of HTTP.
package core

import (
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/dns"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/sirupsen/logrus"
)

type Core struct {
	repos *db.Repositories
	cfg   *types.Config
	dns   dns.Provider
	// wakes the DNS reconcile after changes to nodes or servers
	dnsTrigger chan struct{}
	// the manager's own version: the image tag it was built as
	version string
}

func New(repos *db.Repositories, cfg *types.Config) *Core {
	p, err := dns.New(cfg)
	if err != nil {
		// Config.Validate rejects unknown providers before we get here
		logrus.WithError(err).Error("dns provider, falling back to none")
		p = dns.None{}
	}
	return &Core{repos: repos, cfg: cfg, dns: p, dnsTrigger: make(chan struct{}, 1)}
}

// SetVersion sets the manager's own version, as built into the binary.
func (c *Core) SetVersion(v string) { c.version = v }

// SetDNSProvider replaces the DNS provider, e.g. with dns.Memory in tests.
func (c *Core) SetDNSProvider(p dns.Provider) { c.dns = p }

// AddAuditLog stores an audit entry. Failures are logged, never returned:
// an audit problem must not break the action it records.
func (c *Core) AddAuditLog(l *types.AuditLog) {
	if err := c.repos.AuditLogRepo.Insert(l); err != nil {
		logrus.WithError(err).WithField("type", l.Type).Error("audit log insert failed")
	}
}
