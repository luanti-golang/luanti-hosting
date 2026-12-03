package types_test

import (
	"testing"

	"github.com/luanti-hosting/luanti-hosting/manager/types"
	"github.com/stretchr/testify/assert"
)

func TestConfigValidate(t *testing.T) {
	t.Setenv("BASEURL", "http://localhost:8080")
	t.Setenv("JWT_KEY", "0123456789abcdef")
	t.Setenv("ADMIN_USERS", " alice, bob ,")
	t.Setenv("DNS_PROVIDER", "")

	cfg := types.NewConfig()
	assert.NoError(t, cfg.Validate())
	assert.Equal(t, types.DNSProviderNone, cfg.DNSProvider)
	assert.True(t, cfg.IsAdminUser("bob"))
	assert.False(t, cfg.IsAdminUser("carol"))
	assert.False(t, cfg.GithubOAuth.Enabled())
}

func TestConfigValidateErrors(t *testing.T) {
	t.Setenv("BASEURL", "")
	t.Setenv("JWT_KEY", "short")
	t.Setenv("DNS_PROVIDER", "hetzner")
	t.Setenv("HETZNER_DNS_TOKEN", "")

	err := types.NewConfig().Validate()
	assert.ErrorContains(t, err, "BASEURL")
	assert.ErrorContains(t, err, "JWT_KEY")
	assert.ErrorContains(t, err, "HETZNER_DNS_TOKEN")
}

func TestConfigDomainSuffix(t *testing.T) {
	t.Setenv("BASEURL", "http://localhost:8080")
	t.Setenv("JWT_KEY", "0123456789abcdef")
	t.Setenv("DNS_PROVIDER", "hetzner")
	t.Setenv("HETZNER_DNS_TOKEN", "token")
	t.Setenv("HETZNER_ZONE_NAME", "example.org")

	t.Setenv("SERVER_DOMAIN_SUFFIX", "Luanti.Example.org.")
	cfg := types.NewConfig()
	assert.Equal(t, ".luanti.example.org", cfg.ServerDomainSuffix)
	assert.NoError(t, cfg.Validate())

	t.Setenv("SERVER_DOMAIN_SUFFIX", ".luanti.other.org")
	assert.ErrorContains(t, types.NewConfig().Validate(), "SERVER_DOMAIN_SUFFIX")
	t.Setenv("SERVER_DOMAIN_SUFFIX", ".notexample.org")
	assert.ErrorContains(t, types.NewConfig().Validate(), "SERVER_DOMAIN_SUFFIX")
}
