package core_test

import (
	"testing"

	"github.com/luanti-golang/oauth"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func captchaOK(string, string) bool   { return true }
func captchaFail(string, string) bool { return false }

func TestValidateName(t *testing.T) {
	assert.True(t, core.ValidateName("alice_1.x-y"))
	assert.False(t, core.ValidateName(""))
	assert.False(t, core.ValidateName("a b"))
	assert.False(t, core.ValidateName("ä"))
}

func TestRegisterAndLoginLocal(t *testing.T) {
	repos := testutil.SetupRepos(t)
	c := core.New(repos, &types.Config{AdminUsers: []string{"boss"}})

	// validation errors are collected
	_, resp, err := c.RegisterLocal(&types.RegisterRequest{Name: "bad name", Password: "short"}, captchaFail)
	require.NoError(t, err)
	assert.False(t, resp.Success)
	assert.True(t, resp.ErrInvalidUsername)
	assert.True(t, resp.ErrPasswordTooShort)
	assert.True(t, resp.ErrCaptcha)

	u, resp, err := c.RegisterLocal(&types.RegisterRequest{Name: "alice", Password: "correct horse"}, captchaOK)
	require.NoError(t, err)
	require.True(t, resp.Success)
	assert.Equal(t, types.UserRoleUser, u.Role)

	_, resp, err = c.RegisterLocal(&types.RegisterRequest{Name: "alice", Password: "correct horse"}, captchaOK)
	require.NoError(t, err)
	assert.True(t, resp.ErrUsernameTaken)

	// login
	got, err := c.LoginLocal("alice", "correct horse")
	require.NoError(t, err)
	assert.Equal(t, u.ID, got.ID)

	_, err = c.LoginLocal("alice", "wrong")
	assert.ErrorIs(t, err, core.ErrInvalidCredentials)
	_, err = c.LoginLocal("nobody", "whatever")
	assert.ErrorIs(t, err, core.ErrInvalidCredentials)
}

func TestOnLoginPromotesAdminUsers(t *testing.T) {
	repos := testutil.SetupRepos(t)
	c := core.New(repos, &types.Config{AdminUsers: []string{"boss"}})

	boss, err := c.CreateUser("boss", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	assert.Equal(t, types.UserRoleUser, boss.Role)

	require.NoError(t, c.OnLogin(boss, "127.0.0.1", true))
	stored, err := repos.UserRepo.GetByID(boss.ID)
	require.NoError(t, err)
	assert.Equal(t, types.UserRoleAdmin, stored.Role)
	assert.NotZero(t, stored.LastLogin)

	other, err := c.CreateUser("other", "", "", types.UserTypeLocal)
	require.NoError(t, err)
	require.NoError(t, c.OnLogin(other, "127.0.0.1", true))
	assert.Equal(t, types.UserRoleUser, other.Role)
}

func TestLoginOAuth(t *testing.T) {
	repos := testutil.SetupRepos(t)
	c := core.New(repos, &types.Config{})

	// a local "alice" exists already
	_, err := c.CreateUser("alice", "", "hash", types.UserTypeLocal)
	require.NoError(t, err)

	gh := &oauth.OauthUserInfo{Provider: oauth.ProviderTypeGithub, Name: "alice", ExternalID: "42"}
	u, err := c.LoginOAuth(gh)
	require.NoError(t, err)
	assert.Equal(t, "alice_2", u.Name)
	assert.Equal(t, types.UserTypeGithub, u.Type)

	// same identity logs into the same account
	again, err := c.LoginOAuth(gh)
	require.NoError(t, err)
	assert.Equal(t, u.ID, again.ID)

	// another provider with the same name gets the next suffix
	d, err := c.LoginOAuth(&oauth.OauthUserInfo{Provider: oauth.ProviderTypeDiscord, Name: "alice", ExternalID: "42"})
	require.NoError(t, err)
	assert.Equal(t, "alice_3", d.Name)

	// invalid characters are replaced
	cdb, err := c.LoginOAuth(&oauth.OauthUserInfo{Provider: oauth.ProviderTypeCDB, Name: "Ünï cödé", ExternalID: "x"})
	require.NoError(t, err)
	assert.True(t, core.ValidateName(cdb.Name), cdb.Name)
}
