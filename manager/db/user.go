package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"gorm.io/gorm"
)

type UserRepository struct {
	g *gorm.DB
}

func (r *UserRepository) Insert(u *types.User) error {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.Created == 0 {
		u.Created = time.Now().Unix()
	}
	return r.g.Create(u).Error
}

func (r *UserRepository) Update(u *types.User) error {
	return r.g.Model(u).Select("*").Updates(u).Error
}

func (r *UserRepository) GetByID(id string) (*types.User, error) {
	return FindSingle[types.User](r.g.Where("id = ?", id))
}

func (r *UserRepository) GetByName(name string) (*types.User, error) {
	return FindSingle[types.User](r.g.Where("name = ?", name))
}

func (r *UserRepository) GetByTypeAndExternalID(t types.UserType, externalID string) (*types.User, error) {
	return FindSingle[types.User](r.g.Where("type = ? and external_id = ?", t, externalID))
}

func (r *UserRepository) GetAll() ([]*types.User, error) {
	return FindMulti[types.User](r.g.Order("lastlogin desc"))
}

func (r *UserRepository) Delete(id string) error {
	return r.g.Delete(&types.User{ID: id}).Error
}
