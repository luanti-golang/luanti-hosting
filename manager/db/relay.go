package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RelayRepository struct {
	g *gorm.DB
}

func (r *RelayRepository) Insert(rl *types.Relay) error {
	if rl.ID == "" {
		rl.ID = uuid.NewString()
	}
	if rl.Created == 0 {
		rl.Created = time.Now().Unix()
	}
	return r.g.Create(rl).Error
}

func (r *RelayRepository) GetByID(id string) (*types.Relay, error) {
	return FindSingle[types.Relay](r.g.Where("id = ?", id))
}

// LockByID reads a relay and locks its row until the transaction ends, which
// serializes relay port allocation. Always lock the node before the relay.
func (r *RelayRepository) LockByID(id string) (*types.Relay, error) {
	return FindSingle[types.Relay](r.g.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id))
}

func (r *RelayRepository) GetByName(name string) (*types.Relay, error) {
	return FindSingle[types.Relay](r.g.Where("name = ?", name))
}

func (r *RelayRepository) GetAll() ([]*types.Relay, error) {
	return FindMulti[types.Relay](r.g.Order("name"))
}

// IncrementRevision bumps the relay's desired_revision and returns the new value.
// Call it inside Repositories.Transaction together with the change it announces.
func (r *RelayRepository) IncrementRevision(id string) (int64, error) {
	var rev int64
	err := r.g.Raw("update relay set desired_revision = desired_revision + 1 where id = ? returning desired_revision", id).
		Scan(&rev).Error
	return rev, err
}

// MarkOffline sets every ONLINE relay whose last heartbeat is older than `before`
// to OFFLINE and returns the affected relays.
func (r *RelayRepository) MarkOffline(before int64) ([]*types.Relay, error) {
	list := make([]*types.Relay, 0)
	err := r.g.Raw("update relay set state = ? where state = ? and last_seen < ? returning *",
		types.RelayStateOffline, types.RelayStateOnline, before).Scan(&list).Error
	return list, err
}

func (r *RelayRepository) Delete(id string) error {
	return r.g.Delete(&types.Relay{ID: id}).Error
}

// UpdateColumns writes only the given columns, so concurrent writers (heartbeat
// vs. admin edits) don't overwrite each other's fields.
func (r *RelayRepository) UpdateColumns(id string, cols map[string]any) error {
	return r.g.Model(&types.Relay{}).Where("id = ?", id).Updates(cols).Error
}

// RecordHeartbeat writes the heartbeat columns unless the relay was disabled or
// its secret revoked since it authenticated. It reports whether a row was updated.
func (r *RelayRepository) RecordHeartbeat(id string, cols map[string]any) (bool, error) {
	res := r.g.Model(&types.Relay{}).
		Where("id = ? and state <> ? and token_hash <> ''", id, types.RelayStateDisabled).
		Updates(cols)
	return res.RowsAffected > 0, res.Error
}
