package types

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

type OAuthConfig struct {
	ClientID string
	Secret   string
}

// Enabled reports whether the provider has credentials and should be offered.
func (c *OAuthConfig) Enabled() bool {
	return c.ClientID != "" && c.Secret != ""
}

type DNSProvider string

const (
	DNSProviderNone    DNSProvider = "none"
	DNSProviderHetzner DNSProvider = "hetzner"
)

type Config struct {
	BaseURL      string
	JWTKey       string
	CookieName   string
	CookieSecure bool
	Webdev       bool
	AdminUsers   []string
	TrustProxy   bool // trust X-Forwarded-For (manager behind a reverse proxy)

	// only admins may create servers (SERVER_CREATE_ADMIN_ONLY=true)
	ServerCreateAdminOnly bool

	GithubOAuth  *OAuthConfig
	DiscordOAuth *OAuthConfig
	CDBOAuth     *OAuthConfig

	DNSProvider        DNSProvider
	HetznerDNSToken    string
	HetznerZoneName    string
	ServerDomainSuffix string // e.g. ".luanti.example"

	AgentImage string
	RelayImage string
	ACMEEmail  string // default for the generated relay compose file

	// image tags preselected when creating a server
	DefaultEngineVersion string
	DefaultUIVersion     string
}

func NewConfig() *Config {
	return &Config{
		BaseURL:      os.Getenv("BASEURL"),
		JWTKey:       os.Getenv("JWT_KEY"),
		CookieName:   "luanti-hosting",
		CookieSecure: os.Getenv("COOKIE_SECURE") != "false",
		Webdev:       os.Getenv("WEBDEV") == "true",
		AdminUsers:   splitList(os.Getenv("ADMIN_USERS")),
		TrustProxy:   os.Getenv("TRUST_PROXY") == "true",

		ServerCreateAdminOnly: os.Getenv("SERVER_CREATE_ADMIN_ONLY") == "true",

		GithubOAuth:  &OAuthConfig{ClientID: os.Getenv("GITHUB_CLIENTID"), Secret: os.Getenv("GITHUB_SECRET")},
		DiscordOAuth: &OAuthConfig{ClientID: os.Getenv("DISCORD_CLIENTID"), Secret: os.Getenv("DISCORD_SECRET")},
		CDBOAuth:     &OAuthConfig{ClientID: os.Getenv("CDB_CLIENTID"), Secret: os.Getenv("CDB_SECRET")},

		DNSProvider:        DNSProvider(envOr("DNS_PROVIDER", string(DNSProviderNone))),
		HetznerDNSToken:    os.Getenv("HETZNER_DNS_TOKEN"),
		HetznerZoneName:    os.Getenv("HETZNER_ZONE_NAME"),
		ServerDomainSuffix: normalizeSuffix(os.Getenv("SERVER_DOMAIN_SUFFIX")),

		AgentImage: envOr("AGENT_IMAGE", "ghcr.io/luanti-golang/luanti-hosting-agent:latest"),
		RelayImage: envOr("RELAY_IMAGE", "ghcr.io/luanti-golang/luanti-hosting-relay:latest"),
		ACMEEmail:  os.Getenv("ACME_EMAIL"),

		DefaultEngineVersion: envOr("DEFAULT_ENGINE_VERSION", "latest"),
		DefaultUIVersion:     envOr("DEFAULT_UI_VERSION", "latest"),
	}
}

// Validate returns all configuration problems at once.
func (c *Config) Validate() error {
	var errs []error
	if c.BaseURL == "" {
		errs = append(errs, errors.New("BASEURL is required"))
	}
	if len(c.JWTKey) < 16 {
		errs = append(errs, errors.New("JWT_KEY is required (at least 16 characters)"))
	}
	switch c.DNSProvider {
	case DNSProviderNone:
	case DNSProviderHetzner:
		if c.HetznerDNSToken == "" || c.HetznerZoneName == "" {
			errs = append(errs, errors.New("DNS_PROVIDER=hetzner needs HETZNER_DNS_TOKEN and HETZNER_ZONE_NAME"))
		}
		zone := "." + strings.Trim(strings.ToLower(c.HetznerZoneName), ".")
		if c.ServerDomainSuffix != zone && !strings.HasSuffix(c.ServerDomainSuffix, zone) {
			errs = append(errs, fmt.Errorf("SERVER_DOMAIN_SUFFIX must lie inside the zone %q", c.HetznerZoneName))
		}
	default:
		errs = append(errs, fmt.Errorf("unknown DNS_PROVIDER %q (hetzner|none)", c.DNSProvider))
	}
	return errors.Join(errs...)
}

// IsAdminUser reports whether a user name is listed in ADMIN_USERS.
func (c *Config) IsAdminUser(name string) bool {
	for _, n := range c.AdminUsers {
		if n == name {
			return true
		}
	}
	return false
}

// normalizeSuffix turns "luanti.example." into ".luanti.example".
func normalizeSuffix(s string) string {
	s = strings.Trim(strings.ToLower(strings.TrimSpace(s)), ".")
	if s == "" {
		return ""
	}
	return "." + s
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
