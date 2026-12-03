// Package traefik serves Traefik's dynamic configuration for the relay's HTTP
// routes. Traefik's HTTP provider polls it; Traefik terminates TLS and sends
// every routed request to the relay's plain HTTP listener.
package traefik

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
)

const (
	// Path is where Traefik's HTTP provider fetches the configuration; the
	// generated compose file points --providers.http.endpoint here.
	Path         = "/traefik/config"
	EntryPoint   = "websecure"
	CertResolver = "le"
	serviceName  = "relay"
)

// Config is the part of Traefik's dynamic configuration the relay writes.
type Config struct {
	HTTP HTTPConfig `json:"http"`
}

type HTTPConfig struct {
	Routers  map[string]Router  `json:"routers,omitempty"`
	Services map[string]Service `json:"services,omitempty"`
}

type Router struct {
	Rule        string   `json:"rule"`
	EntryPoints []string `json:"entryPoints"`
	Service     string   `json:"service"`
	TLS         *TLS     `json:"tls,omitempty"`
}

type TLS struct {
	CertResolver string `json:"certResolver"`
}

type Service struct {
	LoadBalancer LoadBalancer `json:"loadBalancer"`
}

type LoadBalancer struct {
	Servers        []LBServer `json:"servers"`
	PassHostHeader bool       `json:"passHostHeader"`
}

type LBServer struct {
	URL string `json:"url"`
}

var hostnameRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// Generate builds the configuration: one router per route with a valid host
// name, all pointing at the relay's HTTP listener at backendURL.
func Generate(routes []agentapi.HTTPRoute, backendURL string) *Config {
	cfg := &Config{HTTP: HTTPConfig{Routers: map[string]Router{}}}
	for _, r := range routes {
		fqdn := strings.ToLower(strings.TrimSuffix(r.FQDN, "."))
		if !hostnameRegex.MatchString(fqdn) {
			continue // would break the rule syntax
		}
		cfg.HTTP.Routers["server-"+routerName(r.ServerID)] = Router{
			Rule:        "Host(`" + fqdn + "`)",
			EntryPoints: []string{EntryPoint},
			Service:     serviceName,
			TLS:         &TLS{CertResolver: CertResolver},
		}
	}
	if len(cfg.HTTP.Routers) > 0 {
		cfg.HTTP.Services = map[string]Service{serviceName: {LoadBalancer: LoadBalancer{
			Servers:        []LBServer{{URL: backendURL}},
			PassHostHeader: true,
		}}}
	}
	return cfg
}

// routerName keeps only characters Traefik accepts in names.
func routerName(id string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, id)
}

// Provider serves the current configuration on Path.
type Provider struct {
	backendURL string

	mu  sync.RWMutex
	cfg []byte
}

func NewProvider(backendURL string) *Provider {
	p := &Provider{backendURL: backendURL}
	p.SetRoutes(nil)
	return p
}

func (p *Provider) SetRoutes(routes []agentapi.HTTPRoute) {
	b, _ := json.Marshal(Generate(routes, p.backendURL))
	p.mu.Lock()
	p.cfg = b
	p.mu.Unlock()
}

func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != Path {
		http.NotFound(w, r)
		return
	}
	p.mu.RLock()
	b := p.cfg
	p.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}
