package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/sirupsen/logrus"
)

type ctxKey int

const claimsKey ctxKey = 1

// ClaimsFrom returns the session claims RequireLogin/RequireRole put into the request.
func ClaimsFrom(r *http.Request) *types.Claims {
	c, _ := r.Context().Value(claimsKey).(*types.Claims)
	return c
}

// RequireLogin rejects requests without a valid session cookie.
func (a *Api) RequireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, err := a.GetClaims(r)
		if err != nil {
			SendError(w, http.StatusUnauthorized, errUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsKey, claims)))
	})
}

// RequireRole rejects requests without a valid session or whose user does not
// have the role. The role is read from the database, not from the token, so a
// demoted or deleted admin loses access immediately instead of when the
// session expires.
func (a *Api) RequireRole(role types.UserRole) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return a.RequireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := ClaimsFrom(r)
			if claims.Role != role {
				SendError(w, http.StatusForbidden, fmt.Errorf("forbidden, missing role %s", role))
				return
			}
			u, err := a.repos.UserRepo.GetByID(claims.UserID)
			if err != nil {
				SendError(w, http.StatusInternalServerError, err)
				return
			}
			if u == nil || u.Role != role {
				SendError(w, http.StatusForbidden, fmt.Errorf("forbidden, missing role %s", role))
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" {
			return
		}
		logrus.WithFields(logrus.Fields{
			"method": r.Method,
			"path":   r.URL.Path,
			"status": rec.status,
			"remote": clientIP(r),
		}).Debug("http request")
	})
}

// remoteIP is the address a request came from, as stored for a node (it ends
// up in DNS). X-Forwarded-For counts only with TRUST_PROXY=true, i.e. when
// the manager runs behind a reverse proxy that sets it; otherwise any client
// could pick its own address.
func (a *Api) remoteIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		return clientIP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientIP returns the first X-Forwarded-For entry when set (behind a reverse
// proxy), otherwise the connection's address. Use it for logs only, never for
// access decisions: the header is client-controlled without a proxy.
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
