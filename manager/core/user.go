package core

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/luanti-golang/oauth"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"golang.org/x/crypto/bcrypt"
)

const MinPasswordLength = 8

// ErrInvalidCredentials is returned for every failed local login, so callers
// cannot tell a missing user from a wrong password.
var ErrInvalidCredentials = errors.New("invalid username or password")

// dummyHash is compared against when the user does not exist, so a failed login
// takes the same time either way.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-password"), bcrypt.DefaultCost)

func (c *Core) CreateUser(name, externalID, hash string, t types.UserType) (*types.User, error) {
	u := &types.User{
		Name:       name,
		ExternalID: externalID,
		Hash:       hash,
		Type:       t,
		Role:       types.UserRoleUser,
	}
	if err := c.repos.UserRepo.Insert(u); err != nil {
		return nil, fmt.Errorf("insert user: %w", err)
	}
	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogUserCreated, UserID: &u.ID, Message: string(t)})
	return u, nil
}

// LoginLocal checks a local user's password.
func (c *Core) LoginLocal(name, password string) (*types.User, error) {
	u, err := c.repos.UserRepo.GetByName(name)
	if err != nil {
		return nil, err
	}
	if u == nil || u.Type != types.UserTypeLocal || u.Hash == "" {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword([]byte(u.Hash), []byte(password)) != nil {
		return nil, ErrInvalidCredentials
	}
	return u, nil
}

// OnLogin runs for every successful login and session refresh: it updates
// lastlogin and promotes users listed in ADMIN_USERS. Demotion is manual, so
// removing a name from ADMIN_USERS does not lock anyone out by accident.
func (c *Core) OnLogin(u *types.User, ip string, fresh bool) error {
	u.LastLogin = time.Now().Unix()
	if u.Role != types.UserRoleAdmin && c.cfg.IsAdminUser(u.Name) {
		u.Role = types.UserRoleAdmin
	}
	if err := c.repos.UserRepo.Update(u); err != nil {
		return fmt.Errorf("update user on login: %w", err)
	}
	if fresh {
		c.AddAuditLog(&types.AuditLog{Type: types.AuditLogUserLoggedIn, UserID: &u.ID, Message: ip})
	}
	return nil
}

// LoginOAuth finds the user for an oauth identity or registers a new one.
func (c *Core) LoginOAuth(info *oauth.OauthUserInfo) (*types.User, error) {
	t := types.UserType(info.Provider)
	u, err := c.repos.UserRepo.GetByTypeAndExternalID(t, info.ExternalID)
	if err != nil || u != nil {
		return u, err
	}

	name, err := c.freeName(info.Name)
	if err != nil {
		return nil, err
	}
	return c.CreateUser(name, info.ExternalID, "", t)
}

var invalidNameChars = regexp.MustCompile(`[^a-zA-Z0-9_.-]`)

// freeName turns a provider user name into a valid, unused local name,
// adding a _2, _3, ... suffix when the name is taken by another account.
func (c *Core) freeName(base string) (string, error) {
	base = invalidNameChars.ReplaceAllString(base, "_")
	if len(base) > 60 {
		base = base[:60]
	}
	if base == "" {
		base = "user"
	}

	for i := 1; i <= 50; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s_%d", base, i)
		}
		existing, err := c.repos.UserRepo.GetByName(name)
		if err != nil {
			return "", err
		}
		if existing == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("no free user name found for %q", base)
}
