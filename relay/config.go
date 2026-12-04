package relay

import (
	"errors"
	"os"
	"strconv"
	"time"
)

type Config struct {
	ManagerURL string
	RelayID    string
	RelayToken string
	DataDir    string
	PublicIPv4 string
	PublicIPv6 string
	// TunnelPort is the endpoint the relay opens at start; the desired state's
	// tunnel_port takes over once it arrives.
	TunnelPort int
	// HTTPListen is the plain HTTP listener Traefik forwards to.
	HTTPListen string
	// TraefikListen serves Traefik's dynamic configuration.
	TraefikListen string

	PollInterval      time.Duration
	HeartbeatInterval time.Duration
	// UpdateInterval is how often the relay asks for the version to run.
	UpdateInterval time.Duration
}

const (
	DefaultTunnelPort    = 7400
	DefaultHTTPListen    = "127.0.0.1:7480"
	DefaultTraefikListen = "127.0.0.1:7481"
)

func ConfigFromEnv() (*Config, error) {
	cfg := &Config{
		ManagerURL:        os.Getenv("MANAGER_URL"),
		RelayID:           os.Getenv("RELAY_ID"),
		RelayToken:        os.Getenv("RELAY_TOKEN"),
		DataDir:           envOr("DATA_DIR", "/data"),
		PublicIPv4:        os.Getenv("PUBLIC_IPV4"),
		PublicIPv6:        os.Getenv("PUBLIC_IPV6"),
		TunnelPort:        DefaultTunnelPort,
		HTTPListen:        envOr("HTTP_LISTEN", DefaultHTTPListen),
		TraefikListen:     envOr("TRAEFIK_LISTEN", DefaultTraefikListen),
		PollInterval:      10 * time.Second,
		HeartbeatInterval: 15 * time.Second,
		UpdateInterval:    time.Minute,
	}
	var errs []error
	if v := os.Getenv("TUNNEL_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			errs = append(errs, errors.New("TUNNEL_PORT must be a port number"))
		}
		cfg.TunnelPort = p
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, errors.New("POLL_INTERVAL must be a positive duration"))
		}
		cfg.PollInterval = d
	}
	if cfg.ManagerURL == "" {
		errs = append(errs, errors.New("MANAGER_URL is required"))
	}
	if cfg.RelayID == "" {
		errs = append(errs, errors.New("RELAY_ID is required"))
	}
	return cfg, errors.Join(errs...)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
