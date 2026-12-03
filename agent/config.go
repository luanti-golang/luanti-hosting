package agent

import (
	"errors"
	"os"
	"time"
)

type Config struct {
	ManagerURL   string
	AgentID      string
	AgentToken   string
	DataDir      string
	PublicIPv4   string
	PublicIPv6   string
	PollInterval time.Duration
	// HeartbeatInterval is fixed in production; tests shorten it.
	HeartbeatInterval time.Duration
}

func ConfigFromEnv() (*Config, error) {
	cfg := &Config{
		ManagerURL:        os.Getenv("MANAGER_URL"),
		AgentID:           os.Getenv("AGENT_ID"),
		AgentToken:        os.Getenv("AGENT_TOKEN"),
		DataDir:           envOr("DATA_DIR", "/data"),
		PublicIPv4:        os.Getenv("PUBLIC_IPV4"),
		PublicIPv6:        os.Getenv("PUBLIC_IPV6"),
		PollInterval:      10 * time.Second,
		HeartbeatInterval: 15 * time.Second,
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, errors.New("invalid POLL_INTERVAL: " + err.Error())
		}
		if d <= 0 {
			return nil, errors.New("POLL_INTERVAL must be positive")
		}
		cfg.PollInterval = d
	}

	var missing []error
	if cfg.ManagerURL == "" {
		missing = append(missing, errors.New("MANAGER_URL is required"))
	}
	if cfg.AgentID == "" {
		missing = append(missing, errors.New("AGENT_ID is required"))
	}
	return cfg, errors.Join(missing...)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
