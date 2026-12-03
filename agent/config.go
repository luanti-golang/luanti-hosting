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

	EngineImage  string // image repository; the server's engine_version is the tag
	UIImage      string // image repository; the server's ui_version is the tag
	MtuiFeatures string // ENABLE_FEATURES passed to mtui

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

// DefaultMtuiFeatures leaves out mtui's shell: every server's mtui sits on
// the shared luanti network, so a shell there could reach other servers.
const DefaultMtuiFeatures = "api,luashell,modmanagement,minetest_config,signup"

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
		EngineImage:       envOr("ENGINE_IMAGE", "ghcr.io/luanti-org/luanti"),
		UIImage:           envOr("UI_IMAGE", "ghcr.io/minetest-go/mtui"),
		MtuiFeatures:      envOr("MTUI_FEATURES", DefaultMtuiFeatures),
		Proxy:             map[string]string{},
	}
	for _, k := range ProxyVars {
		if v := os.Getenv(k); v != "" {
			cfg.Proxy[k] = v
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
