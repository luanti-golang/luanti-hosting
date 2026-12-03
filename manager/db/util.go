package db

import "gorm.io/gorm"

// FindSingle returns the first match, or nil without an error if there is none.
func FindSingle[T any](g *gorm.DB) (*T, error) {
	list := make([]*T, 0, 1)
	if err := g.Limit(1).Find(&list).Error; err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func FindMulti[T any](g *gorm.DB) ([]*T, error) {
	list := make([]*T, 0)
	err := g.Find(&list).Error
	return list, err
}
