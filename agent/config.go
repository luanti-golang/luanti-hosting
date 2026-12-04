package agent

import (
	"errors"
	"os"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent/tunnel"
	"github.com/luanti-hosting/luanti-hosting/agentapi"
)

type Config struct {
	ManagerURL   string
	AgentID      string
	AgentToken   string
	DataDir      string
	PollInterval time.Duration
	// HeartbeatInterval is fixed in production; tests shorten it.
	HeartbeatInterval time.Duration

	EngineImage   string // image repository; the server's engine_version is the tag
	UIImage       string // image repository; the server's ui_version is the tag
	MtuiFeatures  string // ENABLE_FEATURES passed to mtui
	ProvisionGame string // PROVISION_GAME passed to mtui: git url of the game it installs

	// Container is the agent's own container (name or id), which it attaches
	// to the luanti network to reach engines and mtuis by name. Empty skips
	// that, e.g. in tests that run the agent outside docker.
	Container string
	// TunnelTarget overrides where the tunnel reaches a server; for tests.
	TunnelTarget func(s *agentapi.DesiredServer) tunnel.Target
	// TunnelTimings adjusts the tunnel client's timings; for tests.
	TunnelTimings func(*tunnel.Client)

	// SelfUpdate lets the agent replace its own container when the manager
	// names a new version (SELF_UPDATE=false turns it off).
	SelfUpdate     bool
	UpdateInterval time.Duration

	// Proxy holds the host's proxy variables (http_proxy, HTTPS_PROXY, ...),
	// passed on to the containers the agent starts.
	Proxy map[string]string
}

// ProxyVars are the proxy variables propagated to the containers, in both
// cases: curl only reads the lower case http_proxy, other tools the upper case.
var ProxyVars = []string{
	"http_proxy", "HTTP_PROXY",
	"https_proxy", "HTTPS_PROXY",
	"no_proxy", "NO_PROXY",
}

const (
	DefaultMtuiFeatures  = "api,shell,luashell,minetest_config,modmanagement,signup,chat,minetest_web"
	DefaultProvisionGame = "https://github.com/luanti-org/minetest_game"
)

func ConfigFromEnv() (*Config, error) {
	cfg := &Config{
		ManagerURL:        os.Getenv("MANAGER_URL"),
		AgentID:           os.Getenv("AGENT_ID"),
		AgentToken:        os.Getenv("AGENT_TOKEN"),
		DataDir:           envOr("DATA_DIR", "/data"),
		Container:         os.Getenv("AGENT_CONTAINER"),
		PollInterval:      10 * time.Second,
		HeartbeatInterval: 15 * time.Second,
		EngineImage:       envOr("ENGINE_IMAGE", "ghcr.io/luanti-org/luanti"),
		UIImage:           envOr("UI_IMAGE", "ghcr.io/luanti-golang/mtui"),
		MtuiFeatures:      envOr("MTUI_FEATURES", DefaultMtuiFeatures),
		ProvisionGame:     envOr("PROVISION_GAME", DefaultProvisionGame),
		Proxy:             map[string]string{},
		SelfUpdate:        os.Getenv("SELF_UPDATE") != "false",
		UpdateInterval:    time.Minute,
	}
	for _, k := range ProxyVars {
		if v := os.Getenv(k); v != "" {
			cfg.Proxy[k] = v
		}
	}
	if cfg.Container == "" {
		// docker sets a container's hostname to its short id
		if h, err := os.Hostname(); err == nil {
			cfg.Container = h
		}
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
