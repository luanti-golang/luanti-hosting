package core

import (
	"errors"
	"net/url"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

// ErrNoMtuiURL: mtui is reachable only by a domain name (see ServerAddress).
var ErrNoMtuiURL = errors.New("mtui needs a domain name")

// MtuiLoginLifetime is how long a link from MtuiLoginURL can be used, once.
// mtui accepts at most 5 minutes; this one leaves room for slow redirects.
const MtuiLoginLifetime = 2 * time.Minute

// mtuiLoginClaims is what mtui's /api/loginadmin/{username}?token= expects:
// a HS256 jwt signed with the server's jwt_key, single-use through its jti.
type mtuiLoginClaims struct {
	jwt.RegisteredClaims
	Purpose string `json:"purpose"`
}

// MtuiLoginURL returns a link that logs the browser into the server's mtui as
// its admin, creating that account if needed. The link carries a short-lived,
// single-use token instead of the jwt_key, which never leaves the manager.
func (c *Core) MtuiLoginURL(s *types.Server, actorID string) (string, error) {
	if s.State == types.ServerStateRemoving {
		return "", ErrServerRemoving
	}
	fqdn := c.ServerFQDN(s)
	if fqdn == "" {
		return "", ErrNoMtuiURL
	}

	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &mtuiLoginClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   s.Admin,
			ID:        newToken()[:32],
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(MtuiLoginLifetime)),
		},
		Purpose: "loginadmin",
	}).SignedString([]byte(s.JWTKey))
	if err != nil {
		return "", err
	}

	c.AddAuditLog(&types.AuditLog{Type: types.AuditLogServerMtuiLogin, UserID: &actorID, NodeID: &s.NodeID, ServerID: &s.ID,
		Message: "as " + s.Admin})

	u := url.URL{
		Scheme:   "https",
		Host:     fqdn,
		Path:     "/api/loginadmin/" + s.Admin,
		RawQuery: url.Values{"token": {token}}.Encode(),
	}
	return u.String(), nil
}
