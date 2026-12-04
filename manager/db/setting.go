package db

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Setting keys
const (
	SettingAgentVersion = "agent_version"
	SettingRelayVersion = "relay_version"
)

type setting struct {
	Key   string `gorm:"primarykey;column:key"`
	Value string `gorm:"column:value"`
}

func (*setting) TableName() string { return "setting" }

// SettingRepository stores manager-wide settings changed at runtime.
type SettingRepository struct {
	g *gorm.DB
}

// Get returns a setting's value, or "" if it was never set.
func (r *SettingRepository) Get(key string) (string, error) {
	s, err := FindSingle[setting](r.g.Where("key = ?", key))
	if err != nil || s == nil {
		return "", err
	}
	return s.Value, nil
}

func (r *SettingRepository) Set(key, value string) error {
	return r.g.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&setting{Key: key, Value: value}).Error
}
