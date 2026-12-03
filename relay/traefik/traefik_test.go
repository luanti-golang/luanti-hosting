package traefik_test

import (
	"encoding/json"
	"net/http/httptest"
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
	}, "http://127.0.0.1:7480")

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

	empty, err := json.Marshal(traefik.Generate(nil, "http://127.0.0.1:7480"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"http": {}}`, string(empty))
}

func TestProvider(t *testing.T) {
	p := traefik.NewProvider("http://127.0.0.1:7480")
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

	p.SetRoutes([]agentapi.HTTPRoute{{ServerID: "s1", FQDN: "a.example.org"}})
	_, cfg = fetch(traefik.Path)
	assert.Equal(t, "Host(`a.example.org`)", cfg.HTTP.Routers["server-s1"].Rule)

	code, _ = fetch("/other")
	assert.Equal(t, 404, code)
}
