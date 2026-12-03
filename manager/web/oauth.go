package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/mux"
	"github.com/luanti-golang/oauth"
)

const oauthStateCookie = "luanti-hosting-oauth-state"

// OAuthLogin starts an oauth login: it sets a random state in a short-lived
// cookie and redirects to the provider with that state. The callback only
// accepts the login when the state comes back unchanged, which stops another
// site from logging a visitor into the attacker's account (login CSRF).
func (a *Api) OAuthLogin(w http.ResponseWriter, r *http.Request) {
	h := a.oauth[mux.Vars(r)["provider"]]
	if h == nil {
		SendError(w, http.StatusNotFound, errors.New("unknown oauth provider"))
		return
	}

	buf := make([]byte, 16)
	rand.Read(buf)
	state := hex.EncodeToString(buf)

	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie,
		Value:    state,
		Path:     "/oauth_callback/",
		MaxAge:   int((10 * time.Minute).Seconds()),
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, h.LoginURL()+"&state="+url.QueryEscape(state), http.StatusFound)
}

// OAuthCallbackHandler checks the state, then lets the oauth library exchange
// the code and call OAuthCallback with the user info.
func (a *Api) OAuthCallbackHandler(w http.ResponseWriter, r *http.Request) {
	h := a.oauth[mux.Vars(r)["provider"]]
	if h == nil {
		SendError(w, http.StatusNotFound, errors.New("unknown oauth provider"))
		return
	}

	cookie, err := r.Cookie(oauthStateCookie)
	state := r.URL.Query().Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		SendError(w, http.StatusBadRequest, errors.New("invalid oauth state, please start the login again"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Path: "/oauth_callback/", MaxAge: -1})

	h.ServeHTTP(w, r)
}

func (a *Api) OAuthCallback(w http.ResponseWriter, r *http.Request, info *oauth.OauthUserInfo) error {
	u, err := a.core.LoginOAuth(info)
	if err != nil {
		return err
	}
	if _, err = a.startSession(w, r, u, true); err != nil {
		return err
	}
	http.Redirect(w, r, a.cfg.BaseURL+"/#/profile", http.StatusSeeOther)
	return nil
}
