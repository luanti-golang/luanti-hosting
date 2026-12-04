package traefik_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relay/traefik"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerate(t *testing.T) {
	cfg := traefik.Generate([]agentapi.HTTPRoute{
		{ServerID: "3f1c0a2e-0000-4000-8000-000000000001", FQDN: "World.luanti.example.", NodeID: "n1"},
		{ServerID: "evil", FQDN: "x`) || Host(`y", NodeID: "n1"},
	}, defaults)

	b, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.JSONEq(t, `{"http": {
		"routers": {"server-3f1c0a2e-0000-4000-8000-000000000001": {
			"rule": "Host(`+"`world.luanti.example`"+`)",
			"entryPoints": ["websecure"],
			"service": "relay",
			"tls": {"certResolver": "le"}
		}},
		"services": {"relay": {"loadBalancer": {"servers": [{"url": "http://127.0.0.1:7480"}], "passHostHeader": true}}}
	}}`, string(b))

	empty, err := json.Marshal(traefik.Generate(nil, defaults))
	require.NoError(t, err)
	assert.JSONEq(t, `{"http": {}}`, string(empty))

	// an existing Traefik with its own entrypoint and no resolver
	b, err = json.Marshal(traefik.Generate([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "a.example.org"}},
		traefik.Options{EntryPoint: "https", BackendURL: "http://host.docker.internal:7480"}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"http": {
		"routers": {"server-s1": {
			"rule": "Host(`+"`a.example.org`"+`)",
			"entryPoints": ["https"],
			"service": "relay",
			"tls": {}
		}},
		"services": {"relay": {"loadBalancer": {"servers": [{"url": "http://host.docker.internal:7480"}], "passHostHeader": true}}}
	}}`, string(b))
}

var defaults = traefik.Options{
	EntryPoint: traefik.DefaultEntryPoint, CertResolver: traefik.DefaultCertResolver,
	BackendURL: "http://127.0.0.1:7480",
}

func TestProviderFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "luanti-relay.yml")
	p := traefik.NewProvider(defaults, file)
	_, err := os.Stat(file)
	assert.True(t, os.IsNotExist(err), "nothing is written before the first routes")

	read := func() *traefik.Config {
		b, err := os.ReadFile(file)
		require.NoError(t, err)
		cfg := &traefik.Config{}
		require.NoError(t, json.Unmarshal(b, cfg))
		return cfg
	}
	require.NoError(t, p.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "a.example.org"}}))
	assert.Equal(t, "Host(`a.example.org`)", read().HTTP.Routers["server-s1"].Rule)
	st, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), st.Mode().Perm())

	require.NoError(t, p.SetRoutes(nil))
	assert.Empty(t, read().HTTP.Routers)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary files left")

	// a failed write is reported and tried again, even with unchanged routes
	routes := []agentapi.HTTPRoute{{ServerID: "s2", FQDN: "b.example.org"}}
	require.NoError(t, os.Chmod(dir, 0o500))
	if os.Geteuid() != 0 { // root ignores the permission
		assert.ErrorContains(t, p.SetRoutes(routes), "writing the traefik config file")
	}
	require.NoError(t, os.Chmod(dir, 0o700))
	require.NoError(t, p.SetRoutes(routes))
	assert.Contains(t, read().HTTP.Routers, "server-s2")
}

func TestProvider(t *testing.T) {
	p := traefik.NewProvider(defaults, "")
	srv := httptest.NewServer(p)
	defer srv.Close()

	fetch := func(path string) (int, *traefik.Config) {
		resp, err := srv.Client().Get(srv.URL + path)
		require.NoError(t, err)
		defer resp.Body.Close()
		cfg := &traefik.Config{}
		if resp.StatusCode == 200 {
			assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
			require.NoError(t, json.NewDecoder(resp.Body).Decode(cfg))
		}
		return resp.StatusCode, cfg
	}

	code, cfg := fetch(traefik.Path)
	assert.Equal(t, 200, code)
	assert.Empty(t, cfg.HTTP.Routers)

	require.NoError(t, p.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "a.example.org"}}))
	_, cfg = fetch(traefik.Path)
	assert.Equal(t, "Host(`a.example.org`)", cfg.HTTP.Routers["server-s1"].Rule)

	code, _ = fetch("/other")
	assert.Equal(t, 404, code)
}
