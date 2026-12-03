package web

import (
	"fmt"
	"net/http"

	"github.com/dchest/captcha"
	"github.com/gorilla/mux"
	"github.com/luanti-golang/oauth"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/manager/core"
	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/luanti-hosting/luanti-hosting/manager/types"
)

type Api struct {
	repos   *db.Repositories
	cfg     *types.Config
	core    *core.Core
	version string
	// provider name in the url ("github") -> oauth handler
	oauth map[string]*oauth.OauthHandler
	// captcha verification, replaceable in tests
	verifyCaptcha core.CaptchaVerifier
}

func NewApi(repos *db.Repositories, cfg *types.Config, version string) *Api {
	a := &Api{
		repos:         repos,
		cfg:           cfg,
		core:          core.New(repos, cfg),
		version:       version,
		oauth:         map[string]*oauth.OauthHandler{},
		verifyCaptcha: captcha.VerifyString,
	}

	for name, p := range map[string]struct {
		provider oauth.ProviderType
		cfg      *types.OAuthConfig
	}{
		"github":  {oauth.ProviderTypeGithub, cfg.GithubOAuth},
		"discord": {oauth.ProviderTypeDiscord, cfg.DiscordOAuth},
		"cdb":     {oauth.ProviderTypeCDB, cfg.CDBOAuth},
	} {
		if !p.cfg.Enabled() {
			continue
		}
		a.oauth[name] = oauth.NewHandler(a.OAuthCallback, &oauth.OAuthConfig{
			Provider:    p.provider,
			ClientID:    p.cfg.ClientID,
			Secret:      p.cfg.Secret,
			CallbackURL: fmt.Sprintf("%s/oauth_callback/%s", cfg.BaseURL, name),
		})
	}
	return a
}

// Router builds all routes. static serves the frontend and gets every path the
// API does not handle; nil leaves it out (tests).
func (a *Api) Router(static http.Handler) *mux.Router {
	r := mux.NewRouter()
	r.Use(LoggingMiddleware)
	r.HandleFunc("/healthz", a.Healthz).Methods(http.MethodGet)

	// public
	api := r.PathPrefix("/api").Subrouter()
	api.HandleFunc("/info", a.GetInfo).Methods(http.MethodGet)
	api.HandleFunc("/login", a.GetLogin).Methods(http.MethodGet)
	api.HandleFunc("/login", a.Login).Methods(http.MethodPost)
	api.HandleFunc("/login", a.Logout).Methods(http.MethodDelete)
	api.HandleFunc("/register", a.Register).Methods(http.MethodPost)
	api.HandleFunc("/captcha", a.CreateCaptcha).Methods(http.MethodGet)
	api.PathPrefix("/captcha/").Handler(captcha.Server(240, 80)).Methods(http.MethodGet)
	api.HandleFunc("/oauth/{provider}/login", a.OAuthLogin).Methods(http.MethodGet)
	r.HandleFunc("/oauth_callback/{provider}", a.OAuthCallbackHandler).Methods(http.MethodGet)

	// logged-in users
	user := api.NewRoute().Subrouter()
	user.Use(a.RequireLogin)
	user.HandleFunc("/profile", a.GetProfile).Methods(http.MethodGet)

	// admins
	admin := api.PathPrefix("/admin").Subrouter()
	admin.Use(a.RequireRole(types.UserRoleAdmin))
	admin.HandleFunc("/users", a.GetUsers).Methods(http.MethodGet)

	// unknown /api paths are 404 json, not the SPA
	api.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		SendError(w, http.StatusNotFound, fmt.Errorf("not found"))
	})

	if static != nil {
		r.PathPrefix("/").Handler(static)
	}
	return r
}

func (a *Api) Healthz(w http.ResponseWriter, _ *http.Request) {
	SendJSON(w, map[string]any{
		"status":           "ok",
		"version":          a.version,
		"protocol_version": agentapi.ProtocolVersion,
	})
}

func (a *Api) GetInfo(w http.ResponseWriter, _ *http.Request) {
	SendJSON(w, &types.Info{
		BaseURL:      a.cfg.BaseURL,
		Version:      a.version,
		GithubLogin:  a.oauth["github"] != nil,
		DiscordLogin: a.oauth["discord"] != nil,
		CDBLogin:     a.oauth["cdb"] != nil,
	})
}
