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

func (r *ServerRepository) GetByRelayID(relayID string) ([]*types.Server, error) {
	return FindMulti[types.Server](r.g.Where("relay_id = ?", relayID).Order("created"))
}

func (r *ServerRepository) CountByRelayID(relayID string) (int64, error) {
	var c int64
	return c, r.g.Model(&types.Server{}).Where("relay_id = ?", relayID).Count(&c).Error
}

// UsedRelayPorts returns the relay ports taken on a relay, in ascending order.
func (r *ServerRepository) UsedRelayPorts(relayID string) ([]int, error) {
	ports := make([]int, 0)
	err := r.g.Model(&types.Server{}).Where("relay_id = ?", relayID).Order("relay_port").Pluck("relay_port", &ports).Error
	return ports, err
}

// UpdateColumns writes only the given columns, so status reports and user
// edits don't overwrite each other's fields.
func (r *ServerRepository) UpdateColumns(id string, cols map[string]any) error {
	return r.g.Model(&types.Server{}).Where("id = ?", id).Updates(cols).Error
}

// UpdateStatus writes an agent's status report unless the server is being
// removed meanwhile, and reports whether a row was updated.
func (r *ServerRepository) UpdateStatus(id string, cols map[string]any) (bool, error) {
	res := r.g.Model(&types.Server{}).Where("id = ? and state <> ?", id, types.ServerStateRemoving).Updates(cols)
	return res.RowsAffected > 0, res.Error
}

// DeleteRemoving deletes a server that is in state REMOVING and reports
// whether it did.
func (r *ServerRepository) DeleteRemoving(id string) (bool, error) {
	res := r.g.Where("id = ? and state = ?", id, types.ServerStateRemoving).Delete(&types.Server{})
	return res.RowsAffected > 0, res.Error
}

func (r *ServerRepository) Delete(id string) error {
	return r.g.Delete(&types.Server{ID: id}).Error
}
