package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/luanti-hosting/luanti-hosting/manager/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testConfig() *types.Config {
	return &types.Config{
		BaseURL:      "http://localhost",
		JWTKey:       "0123456789abcdef",
		CookieName:   "luanti-hosting",
		AdminUsers:   []string{"boss"},
		GithubOAuth:  &types.OAuthConfig{ClientID: "id", Secret: "secret"},
		DiscordOAuth: &types.OAuthConfig{},
		CDBOAuth:     &types.OAuthConfig{},
	}
}

type client struct {
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
}

func newClient(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, srv: srv, c: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *client) do(method, path string, body any, out any) int {
	var buf bytes.Buffer
	if body != nil {
		require.NoError(c.t, json.NewEncoder(&buf).Encode(body))
	}
	req, err := http.NewRequest(method, c.srv.URL+path, &buf)
	require.NoError(c.t, err)
	resp, err := c.c.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	if out != nil && resp.StatusCode < 300 {
		require.NoError(c.t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp.StatusCode
}

func TestPublicRoutes(t *testing.T) {
	// no database needed
	srv := httptest.NewServer(web.NewApi(nil, testConfig(), "test").Router(nil))
	defer srv.Close()
	c := newClient(t, srv)

	health := map[string]any{}
	assert.Equal(t, 200, c.do("GET", "/healthz", nil, &health))
	assert.Equal(t, float64(agentapi.ProtocolVersion), health["protocol_version"])

	info := &types.Info{}
	assert.Equal(t, 200, c.do("GET", "/api/info", nil, info))
	assert.True(t, info.GithubLogin)
	assert.False(t, info.DiscordLogin)

	assert.Equal(t, 401, c.do("GET", "/api/login", nil, nil))
	assert.Equal(t, 401, c.do("GET", "/api/profile", nil, nil))
	assert.Equal(t, 401, c.do("GET", "/api/admin/users", nil, nil))
	assert.Equal(t, 404, c.do("GET", "/api/does-not-exist", nil, nil))
	assert.Equal(t, 404, c.do("GET", "/api/oauth/discord/login", nil, nil), "disabled provider")
}

func TestOAuthState(t *testing.T) {
	srv := httptest.NewServer(web.NewApi(nil, testConfig(), "test").Router(nil))
	defer srv.Close()
	c := newClient(t, srv)

	// login redirects to the provider with a state
	req, _ := http.NewRequest("GET", srv.URL+"/api/oauth/github/login", nil)
	resp, err := c.c.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Location"), "https://github.com/login/oauth/authorize?client_id=id&state=")

	// a callback with a wrong or missing state is rejected before the code is used
	assert.Equal(t, 400, c.do("GET", "/oauth_callback/github?code=x&state=forged", nil, nil))
	fresh := newClient(t, srv)
	assert.Equal(t, 400, fresh.do("GET", "/oauth_callback/github?code=x&state=forged", nil, nil))
}

func TestLocalLoginFlow(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()
	c := newClient(t, srv)

	// register
	rresp := &types.RegisterResponse{}
	assert.Equal(t, 200, c.do("POST", "/api/register", &types.RegisterRequest{Name: "alice", Password: "short"}, rresp))
	assert.True(t, rresp.ErrPasswordTooShort)
	assert.Equal(t, 200, c.do("POST", "/api/register", &types.RegisterRequest{Name: "alice", Password: "correct horse"}, rresp))
	assert.True(t, rresp.Success)

	// wrong password / unknown user look the same
	assert.Equal(t, 401, c.do("POST", "/api/login", &types.LoginRequest{Username: "alice", Password: "nope"}, nil))
	assert.Equal(t, 401, c.do("POST", "/api/login", &types.LoginRequest{Username: "nobody", Password: "nope"}, nil))
	assert.Equal(t, 400, c.do("POST", "/api/login", "not an object", nil))

	// login
	claims := &types.Claims{}
	assert.Equal(t, 200, c.do("POST", "/api/login", &types.LoginRequest{Username: "alice", Password: "correct horse"}, claims))
	assert.Equal(t, "alice", claims.Name)
	assert.Equal(t, types.UserRoleUser, claims.Role)

	// session works and refreshes
	assert.Equal(t, 200, c.do("GET", "/api/login", nil, claims))
	profile := map[string]any{}
	assert.Equal(t, 200, c.do("GET", "/api/profile", nil, &profile))
	assert.Equal(t, "alice", profile["name"])
	assert.NotContains(t, profile, "hash")
	assert.Equal(t, 403, c.do("GET", "/api/admin/users", nil, nil))

	// logout
	assert.Equal(t, 204, c.do("DELETE", "/api/login", nil, nil))
	assert.Equal(t, 401, c.do("GET", "/api/profile", nil, nil))
}

func TestAdminUsersPromotion(t *testing.T) {
	repos := testutil.SetupRepos(t)
	api := web.NewApi(repos, testConfig(), "test")
	api.SetCaptchaVerifier(func(string, string) bool { return true })
	srv := httptest.NewServer(api.Router(nil))
	defer srv.Close()
	c := newClient(t, srv)

	require.Equal(t, 200, c.do("POST", "/api/register", &types.RegisterRequest{Name: "boss", Password: "correct horse"}, nil))
	claims := &types.Claims{}
	require.Equal(t, 200, c.do("POST", "/api/login", &types.LoginRequest{Username: "boss", Password: "correct horse"}, claims))
	assert.Equal(t, types.UserRoleAdmin, claims.Role)

	users := []map[string]any{}
	assert.Equal(t, 200, c.do("GET", "/api/admin/users", nil, &users))
	assert.Len(t, users, 1)

	// demoting in the database takes effect at once, although the token still says ADMIN
	u, err := repos.UserRepo.GetByName("boss")
	require.NoError(t, err)
	u.Role = types.UserRoleUser
	require.NoError(t, repos.UserRepo.Update(u))
	assert.Equal(t, 403, c.do("GET", "/api/admin/users", nil, nil))
}

func TestTamperedSession(t *testing.T) {
	srv := httptest.NewServer(web.NewApi(nil, testConfig(), "test").Router(nil))
	defer srv.Close()

	status := func(cfg *types.Config, expires time.Time) int {
		rec := httptest.NewRecorder()
		require.NoError(t, web.NewApi(nil, cfg, "test").SetClaims(rec, &types.Claims{
			RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(expires)},
			UserID:           "x",
			Role:             types.UserRoleAdmin,
		}))
		req, _ := http.NewRequest("GET", srv.URL+"/api/profile", nil)
		for _, ck := range rec.Result().Cookies() {
			// the cookie jar would drop an expired cookie; send the token regardless
			req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode
	}

	// a token signed with another key is rejected
	other := testConfig()
	other.JWTKey = "another-key-0123456"
	assert.Equal(t, 401, status(other, time.Now().Add(time.Hour)))

	// an expired token is rejected
	assert.Equal(t, 401, status(testConfig(), time.Now().Add(-time.Minute)))

	// claims without expiry are refused when signing
	assert.Error(t, web.NewApi(nil, testConfig(), "test").SetClaims(httptest.NewRecorder(), &types.Claims{UserID: "x"}))
}
