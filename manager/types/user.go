package types

type UserType string

const (
	UserTypeLocal   UserType = "LOCAL"
	UserTypeGithub  UserType = "GITHUB"
	UserTypeDiscord UserType = "DISCORD"
	UserTypeCDB     UserType = "CDB"
)

type UserRole string

const (
	UserRoleUser  UserRole = "USER"
	UserRoleAdmin UserRole = "ADMIN"
)

type User struct {
	ID         string   `json:"id" gorm:"primarykey;column:id"`
	Name       string   `json:"name" gorm:"column:name"`
	Hash       string   `json:"-" gorm:"column:hash"`
	Type       UserType `json:"type" gorm:"column:type"`
	ExternalID string   `json:"-" gorm:"column:external_id"`
	Role       UserRole `json:"role" gorm:"column:role"`
	Mail       string   `json:"mail" gorm:"column:mail"`
	Created    int64    `json:"created" gorm:"column:created"`
	LastLogin  int64    `json:"lastlogin" gorm:"column:lastlogin"`
}

func (*User) TableName() string {
	return "public.user"
}
