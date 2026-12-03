package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"gorm.io/gorm"
)

type NodeRepository struct {
	g *gorm.DB
}

func (r *NodeRepository) Insert(n *types.Node) error {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	if n.Created == 0 {
		n.Created = time.Now().Unix()
	}
	return r.g.Create(n).Error
}

// Update writes all columns except desired_revision, which only changes through
// IncrementRevision, so a stale node struct can never roll a revision back.
func (r *NodeRepository) Update(n *types.Node) error {
	return r.g.Model(n).Select("*").Omit("desired_revision").Updates(n).Error
}

func (r *NodeRepository) GetByID(id string) (*types.Node, error) {
	return FindSingle[types.Node](r.g.Where("id = ?", id))
}

func (r *NodeRepository) GetByName(name string) (*types.Node, error) {
	return FindSingle[types.Node](r.g.Where("name = ?", name))
}

func (r *NodeRepository) GetAll() ([]*types.Node, error) {
	return FindMulti[types.Node](r.g.Order("name"))
}

func (r *NodeRepository) GetByState(state types.NodeState) ([]*types.Node, error) {
	return FindMulti[types.Node](r.g.Where("state = ?", state).Order("name"))
}

// IncrementRevision bumps the node's desired_revision and returns the new value.
// Call it inside Repositories.Transaction together with the change it announces.
func (r *NodeRepository) IncrementRevision(id string) (int64, error) {
	var rev int64
	err := r.g.Raw("update node set desired_revision = desired_revision + 1 where id = ? returning desired_revision", id).
		Scan(&rev).Error
	return rev, err
}

// MarkOffline sets every ONLINE node whose last heartbeat is older than `before` to OFFLINE
// and returns the affected nodes.
func (r *NodeRepository) MarkOffline(before int64) ([]*types.Node, error) {
	list := make([]*types.Node, 0)
	err := r.g.Raw("update node set state = ? where state = ? and last_seen < ? returning *",
		types.NodeStateOffline, types.NodeStateOnline, before).Scan(&list).Error
	return list, err
}

func (r *NodeRepository) Delete(id string) error {
	return r.g.Delete(&types.Node{ID: id}).Error
}
