package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"gorm.io/gorm"
)

type AuditLogRepository struct {
	g *gorm.DB
}

func (r *AuditLogRepository) Insert(l *types.AuditLog) error {
	if l.ID == "" {
		l.ID = uuid.NewString()
	}
	if l.Timestamp == 0 {
		l.Timestamp = time.Now().Unix()
	}
	return r.g.Create(l).Error
}

func (r *AuditLogRepository) Search(s *types.AuditLogSearch) ([]*types.AuditLog, error) {
	q := r.g.Where("timestamp >= ? and timestamp <= ?", s.FromTimestamp, s.ToTimestamp)
	if s.Type != nil {
		q = q.Where("type = ?", *s.Type)
	}
	if s.UserID != nil {
		q = q.Where("user_id = ?", *s.UserID)
	}
	if s.NodeID != nil {
		q = q.Where("node_id = ?", *s.NodeID)
	}
	if s.ServerID != nil {
		q = q.Where("server_id = ?", *s.ServerID)
	}

	if s.RelayID != nil {
		q = q.Where("relay_id = ?", *s.RelayID)
	}

	limit := s.Limit
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	return FindMulti[types.AuditLog](q.Order("timestamp desc").Limit(limit))
}
