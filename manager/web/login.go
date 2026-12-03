package web

import (
	"errors"
	"net/http"

	"github.com/dchest/captcha"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

// GetLogin returns the current claims and refreshes the session. It re-reads
// the user, so role changes and deleted users take effect here.
func (a *Api) GetLogin(w http.ResponseWriter, r *http.Request) {
	claims, err := a.GetClaims(r)
	if err != nil {
		a.RemoveClaims(w)
		SendError(w, http.StatusUnauthorized, errUnauthorized)
		return
	}
	u, err := a.repos.UserRepo.GetByID(claims.UserID)
	if err != nil {
		SendError(w, http.StatusInternalServerError, err)
		return
	}
	if u == nil {
		a.RemoveClaims(w)
		SendError(w, http.StatusUnauthorized, errUnauthorized)
		return
	}
	c, err := a.startSession(w, r, u, false)
	Send(w, c, err)
}

func (a *Api) Login(w http.ResponseWriter, r *http.Request) {
	lr := &types.LoginRequest{}
	if !decodeJSON(w, r, lr) {
		return
	}
	u, err := a.core.LoginLocal(lr.Username, lr.Password)
	if errors.Is(err, core.ErrInvalidCredentials) {
		SendError(w, http.StatusUnauthorized, err)
		return
	}
	if err != nil {
		SendError(w, http.StatusInternalServerError, err)
		return
	}
	c, err := a.startSession(w, r, u, true)
	Send(w, c, err)
}

func (a *Api) Logout(w http.ResponseWriter, _ *http.Request) {
	a.RemoveClaims(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *Api) Register(w http.ResponseWriter, r *http.Request) {
	rr := &types.RegisterRequest{}
	if !decodeJSON(w, r, rr) {
		return
	}
	_, resp, err := a.core.RegisterLocal(rr, a.verifyCaptcha)
	Send(w, resp, err)
}

// CreateCaptcha returns a new captcha id; the image is at /api/captcha/{id}.png.
func (a *Api) CreateCaptcha(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(captcha.New()))
}

func (a *Api) GetProfile(w http.ResponseWriter, r *http.Request) {
	u, err := a.repos.UserRepo.GetByID(ClaimsFrom(r).UserID)
	if err == nil && u == nil {
		SendError(w, http.StatusNotFound, errors.New("user not found"))
		return
	}
	Send(w, u, err)
}

func (a *Api) GetUsers(w http.ResponseWriter, _ *http.Request) {
	list, err := a.repos.UserRepo.GetAll()
	Send(w, list, err)
}
