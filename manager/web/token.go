package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

// SessionDuration is how long a session lasts without a refresh. The frontend
// refreshes it on every app start through GET /api/login.
const SessionDuration = 7 * 24 * time.Hour

var errUnauthorized = errors.New("unauthorized")

// sessionCookie is SameSite=Lax rather than Strict: the oauth callback is a
// top-level redirect from the provider, and a Strict cookie set there would not
// be sent on the following navigation into the app.
func (a *Api) sessionCookie(value string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     a.cfg.CookieName,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (a *Api) SetClaims(w http.ResponseWriter, c *types.Claims) error {
	if c.ExpiresAt == nil {
		return errors.New("session claims need an expiry")
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(a.cfg.JWTKey))
	if err != nil {
		return err
	}
	http.SetCookie(w, a.sessionCookie(token, c.ExpiresAt.Time))
	return nil
}

func (a *Api) RemoveClaims(w http.ResponseWriter) {
	http.SetCookie(w, a.sessionCookie("", time.Unix(0, 0)))
}

// GetClaims parses and verifies the session cookie. Any problem is errUnauthorized.
func (a *Api) GetClaims(r *http.Request) (*types.Claims, error) {
	cookie, err := r.Cookie(a.cfg.CookieName)
	if err != nil || cookie.Value == "" {
		return nil, errUnauthorized
	}
	claims := &types.Claims{}
	_, err = jwt.ParseWithClaims(cookie.Value, claims, func(*jwt.Token) (any, error) {
		return []byte(a.cfg.JWTKey), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, errUnauthorized
	}
	return claims, nil
}

// startSession runs the login hook and sets a fresh session cookie.
func (a *Api) startSession(w http.ResponseWriter, r *http.Request, u *types.User, fresh bool) (*types.Claims, error) {
	if err := a.core.OnLogin(u, clientIP(r), fresh); err != nil {
		return nil, err
	}
	c := &types.Claims{
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(SessionDuration))},
		UserID:           u.ID,
		Name:             u.Name,
		Role:             u.Role,
	}
	return c, a.SetClaims(w, c)
}
