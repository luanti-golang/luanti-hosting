package types

import "github.com/golang-jwt/jwt/v5"

// Claims is the payload of the session JWT stored in the login cookie.
type Claims struct {
	jwt.RegisteredClaims
	UserID string   `json:"user_id"`
	Name   string   `json:"name"`
	Role   UserRole `json:"role"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type RegisterRequest struct {
	Name          string `json:"name"`
	Password      string `json:"password"`
	CaptchaID     string `json:"captcha_id"`
	CaptchaAnswer string `json:"captcha_answer"`
}

type RegisterResponse struct {
	Success             bool `json:"success"`
	ErrInvalidUsername  bool `json:"error_invalid_username"`
	ErrUsernameTaken    bool `json:"error_username_taken"`
	ErrPasswordTooShort bool `json:"error_password_too_short"`
	ErrCaptcha          bool `json:"error_captcha"`
}

// Info is the public, unauthenticated app info the frontend loads on start.
type Info struct {
	BaseURL      string `json:"baseurl"`
	Version      string `json:"version"`
	GithubLogin  bool   `json:"github_login"`
	DiscordLogin bool   `json:"discord_login"`
	CDBLogin     bool   `json:"cdb_login"`

	// defaults for the create-server form
	DefaultEngineVersion string `json:"default_engine_version"`
	DefaultUIVersion     string `json:"default_ui_version"`

	// only admins may create servers
	ServerCreateAdminOnly bool `json:"server_create_admin_only"`
}
