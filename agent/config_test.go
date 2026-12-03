package agent_test

import (
	"testing"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agent"
	"github.com/stretchr/testify/assert"
)

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("MANAGER_URL", "https://hosting.example")
	t.Setenv("AGENT_ID", "abc")
	t.Setenv("POLL_INTERVAL", "3s")

	cfg, err := agent.ConfigFromEnv()
	assert.NoError(t, err)
	assert.Equal(t, "/data", cfg.DataDir)
	assert.Equal(t, 3*time.Second, cfg.PollInterval)
}

func TestConfigFromEnvMissing(t *testing.T) {
	t.Setenv("MANAGER_URL", "")
	t.Setenv("AGENT_ID", "")

	_, err := agent.ConfigFromEnv()
	assert.ErrorContains(t, err, "MANAGER_URL")
	assert.ErrorContains(t, err, "AGENT_ID")
}

func TestConfigFromEnvProxy(t *testing.T) {
	t.Setenv("MANAGER_URL", "https://hosting.example")
	t.Setenv("AGENT_ID", "abc")
	for _, k := range agent.ProxyVars {
		t.Setenv(k, "")
	}
	t.Setenv("https_proxy", "http://proxy:3128")
	t.Setenv("HTTP_PROXY", "http://proxy:3128")

	cfg, err := agent.ConfigFromEnv()
	assert.NoError(t, err)
	assert.Equal(t, map[string]string{
		"https_proxy": "http://proxy:3128",
		"HTTP_PROXY":  "http://proxy:3128",
	}, cfg.Proxy)
}
