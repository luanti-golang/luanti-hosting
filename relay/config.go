package relay

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/portlist"
	"github.com/luanti-hosting/luanti-hosting/relay/traefik"
)

type Config struct {
	ManagerURL string
	RelayID    string
	RelayToken string
	DataDir    string
	// PublicIPv4 and PublicIPv6 override the discovered addresses.
	PublicIPv4 string
	PublicIPv6 string
	// IPDiscovery asks the manager, once over IPv4 and once over IPv6, which
	// address it sees the relay at, for each family not set above.
	IPDiscovery bool
	// IPDiscoveryInterval is how often discovery repeats; 0 means only once.
	IPDiscoveryInterval time.Duration
	// TunnelPort is the endpoint the relay opens at start; the desired state's
	// tunnel_port takes over once it arrives.
	TunnelPort int
	// PublishedUDPPorts, when not nil, are the only game ports reachable from
	// outside: a relay on a docker network publishes ports instead of using
	// the host network. A route on another port is an error.
	PublishedUDPPorts []int
	// PublishedTunnelPort, when not 0, is the only tunnel port reachable from
	// outside; another one in the desired state is an error.
	PublishedTunnelPort int
	// HTTPListen is the plain HTTP listener Traefik forwards to.
	HTTPListen string
	// TraefikListen serves Traefik's dynamic configuration.
	TraefikListen string
	// Traefik is what goes into the dynamic configuration: entrypoint, cert
	// resolver and the URL Traefik reaches HTTPListen at.
	Traefik traefik.Options
	// TraefikFile, if set, is where the relay also writes the dynamic
	// configuration, for an existing Traefik's file provider.
	TraefikFile string

	PollInterval      time.Duration
	HeartbeatInterval time.Duration
	// UpdateInterval is how often the relay asks for the version to run.
	UpdateInterval time.Duration
}

const (
	DefaultTunnelPort    = 7400
	DefaultHTTPListen    = "127.0.0.1:7480"
	DefaultTraefikListen = "127.0.0.1:7481"

	DefaultIPDiscoveryInterval = 5 * time.Minute
)

func ConfigFromEnv() (*Config, error) {
	cfg := &Config{
		ManagerURL:          os.Getenv("MANAGER_URL"),
		RelayID:             os.Getenv("RELAY_ID"),
		RelayToken:          os.Getenv("RELAY_TOKEN"),
		DataDir:             envOr("DATA_DIR", "/data"),
		PublicIPv4:          os.Getenv("PUBLIC_IPV4"),
		PublicIPv6:          os.Getenv("PUBLIC_IPV6"),
		IPDiscovery:         true,
		IPDiscoveryInterval: DefaultIPDiscoveryInterval,
		TunnelPort:          DefaultTunnelPort,
		HTTPListen:          envOr("HTTP_LISTEN", DefaultHTTPListen),
		TraefikListen:       envOr("TRAEFIK_LISTEN", DefaultTraefikListen),
		TraefikFile:         os.Getenv("TRAEFIK_FILE"),
		PollInterval:        10 * time.Second,
		HeartbeatInterval:   15 * time.Second,
		UpdateInterval:      time.Minute,
	}
	var errs []error
	if v := os.Getenv("TUNNEL_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			errs = append(errs, errors.New("TUNNEL_PORT must be a port number"))
		}
		cfg.TunnelPort = p
	}
	if v, ok := os.LookupEnv("PUBLISHED_UDP_PORTS"); ok {
		ports, err := portlist.Parse(v, 0)
		if err != nil {
			errs = append(errs, errors.New("PUBLISHED_UDP_PORTS: "+err.Error()))
		}
		cfg.PublishedUDPPorts = append([]int{}, ports...) // set but empty: nothing published
	}
	if v := os.Getenv("PUBLISHED_TUNNEL_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			errs = append(errs, errors.New("PUBLISHED_TUNNEL_PORT must be a port number"))
		}
		cfg.PublishedTunnelPort = p
	}
	if v := os.Getenv("IP_DISCOVERY"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, errors.New("IP_DISCOVERY must be true or false"))
		}
		cfg.IPDiscovery = b
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, errors.New("POLL_INTERVAL must be a positive duration"))
		}
		cfg.PollInterval = d
	}
	cfg.Traefik = traefik.Options{
		EntryPoint:   envOr("TRAEFIK_ENTRYPOINT", traefik.DefaultEntryPoint),
		CertResolver: traefik.DefaultCertResolver,
		BackendURL:   envOr("TRAEFIK_BACKEND_URL", "http://"+cfg.HTTPListen),
	}
	// set but empty means no resolver
	if v, ok := os.LookupEnv("TRAEFIK_CERTRESOLVER"); ok {
		cfg.Traefik.CertResolver = v
	}
	if u, err := url.Parse(cfg.Traefik.BackendURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("TRAEFIK_BACKEND_URL must be an http(s) URL"))
	}
	if !validName(cfg.Traefik.EntryPoint) {
		errs = append(errs, errors.New("TRAEFIK_ENTRYPOINT must be a Traefik entrypoint name"))
	}
	if cfg.Traefik.CertResolver != "" && !validName(cfg.Traefik.CertResolver) {
		errs = append(errs, errors.New("TRAEFIK_CERTRESOLVER must be a Traefik resolver name"))
	}
	if f := cfg.TraefikFile; f != "" {
		// Traefik's file provider reads only these; the JSON the relay writes is valid YAML
		if ext := strings.ToLower(filepath.Ext(f)); ext != ".yml" && ext != ".yaml" {
			errs = append(errs, errors.New("TRAEFIK_FILE must end in .yml or .yaml"))
		}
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

// validName accepts names usable in Traefik's static and dynamic config.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
