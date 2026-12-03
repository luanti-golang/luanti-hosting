package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"gorm.io/gorm"
)

type ServerRepository struct {
	g *gorm.DB
}

func (r *ServerRepository) Insert(s *types.Server) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.Created == 0 {
		s.Created = time.Now().Unix()
	}
	return r.g.Create(s).Error
}

func (r *ServerRepository) Update(s *types.Server) error {
	return r.g.Model(s).Select("*").Updates(s).Error
}

func (r *ServerRepository) GetByID(id string) (*types.Server, error) {
	return FindSingle[types.Server](r.g.Where("id = ?", id))
}

func (r *ServerRepository) GetByDNSName(name string) (*types.Server, error) {
	return FindSingle[types.Server](r.g.Where("dns_name = ?", name))
}

func (r *ServerRepository) GetByUserID(userID string) ([]*types.Server, error) {
	return FindMulti[types.Server](r.g.Where("user_id = ?", userID).Order("created"))
}

func (r *ServerRepository) GetByNodeID(nodeID string) ([]*types.Server, error) {
	return FindMulti[types.Server](r.g.Where("node_id = ?", nodeID).Order("created"))
}

func (r *ServerRepository) GetAll() ([]*types.Server, error) {
	return FindMulti[types.Server](r.g.Order("created"))
}

func (r *ServerRepository) CountByNodeID(nodeID string) (int64, error) {
	var c int64
	return c, r.g.Model(&types.Server{}).Where("node_id = ?", nodeID).Count(&c).Error
}

// UsedPorts returns the ports taken on a node, in ascending order.
func (r *ServerRepository) UsedPorts(nodeID string) ([]int, error) {
	ports := make([]int, 0)
	err := r.g.Model(&types.Server{}).Where("node_id = ?", nodeID).Order("port").Pluck("port", &ports).Error
	return ports, err
}

func (r *ServerRepository) Delete(id string) error {
	return r.g.Delete(&types.Server{ID: id}).Error
}
