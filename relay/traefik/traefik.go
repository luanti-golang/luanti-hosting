// Package traefik produces Traefik's dynamic configuration for the relay's HTTP
// routes. Traefik reads it from the HTTP endpoint (the bundled Traefik polls
// it) or from a file in a directory watched by an existing Traefik's file
// provider. Traefik terminates TLS and sends every routed request to the
// relay's plain HTTP listener.
package traefik

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
)

const (
	// Path is where Traefik's HTTP provider fetches the configuration; the
	// generated compose file points --providers.http.endpoint here.
	Path = "/traefik/config"
	// DefaultEntryPoint and DefaultCertResolver match the bundled Traefik.
	DefaultEntryPoint   = "websecure"
	DefaultCertResolver = "le"
	serviceName         = "relay"
)

// Options are the parts of the configuration that depend on the Traefik in
// front of the relay.
type Options struct {
	EntryPoint string
	// CertResolver is the ACME resolver for the routers' certificates. Empty
	// enables TLS without a resolver: Traefik serves a matching certificate
	// it already has (e.g. a wildcard) or its default one.
	CertResolver string
	// BackendURL is where Traefik reaches the relay's HTTP listener.
	BackendURL string
}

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
	CertResolver string `json:"certResolver,omitempty"`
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
// name, all pointing at the relay's HTTP listener.
func Generate(routes []agentapi.HTTPRoute, o Options) *Config {
	cfg := &Config{HTTP: HTTPConfig{Routers: map[string]Router{}}}
	for _, r := range routes {
		fqdn := strings.ToLower(strings.TrimSuffix(r.FQDN, "."))
		if !hostnameRegex.MatchString(fqdn) {
			continue // would break the rule syntax
		}
		cfg.HTTP.Routers["server-"+routerName(r.ServerID)] = Router{
			Rule:        "Host(`" + fqdn + "`)",
			EntryPoints: []string{o.EntryPoint},
			Service:     serviceName,
			TLS:         &TLS{CertResolver: o.CertResolver},
		}
	}
	if len(cfg.HTTP.Routers) > 0 {
		cfg.HTTP.Services = map[string]Service{serviceName: {LoadBalancer: LoadBalancer{
			Servers:        []LBServer{{URL: o.BackendURL}},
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

// Provider serves the current configuration on Path and, when file is set,
// keeps it in that file.
type Provider struct {
	opts Options
	file string

	mu      sync.RWMutex
	cfg     []byte
	written []byte // content of file after the last successful write
}

// NewProvider starts with an empty configuration. file, if not empty, is
// first written by SetRoutes, so a restarting relay leaves the routers of its
// last run in place until it has its desired state.
func NewProvider(o Options, file string) *Provider {
	p := &Provider{opts: o, file: file}
	p.cfg, _ = json.Marshal(Generate(nil, o))
	return p
}

// SetRoutes replaces the configuration. A failed write of the file is
// returned and tried again on the next call.
func (p *Provider) SetRoutes(routes []agentapi.HTTPRoute) error {
	b, _ := json.Marshal(Generate(routes, p.opts))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = b
	if p.file == "" || bytes.Equal(b, p.written) {
		return nil
	}
	if err := writeFile(p.file, b); err != nil {
		p.written = nil
		return fmt.Errorf("writing the traefik config file: %w", err)
	}
	p.written = b
	return nil
}

// writeFile replaces path atomically, so Traefik never reads half a file. The
// temporary file is hidden and has no .yml suffix, which Traefik's file
// provider skips.
func writeFile(path string, b []byte) error {
	dir, name := filepath.Split(path)
	f, err := os.CreateTemp(dir, "."+name+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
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
