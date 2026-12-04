package agentapi_test

import (
	"testing"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/stretchr/testify/assert"
)

func TestImageReferences(t *testing.T) {
	digest := "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, c := range []struct{ ref, repo, version string }{
		{"ghcr.io/org/agent:1.2.0", "ghcr.io/org/agent", "1.2.0"},
		{"ghcr.io/org/agent", "ghcr.io/org/agent", ""},
		{"localhost:5000/agent", "localhost:5000/agent", ""},
		{"localhost:5000/agent:dev", "localhost:5000/agent", "dev"},
		{"ghcr.io/org/agent@" + digest, "ghcr.io/org/agent", digest},
		{"ghcr.io/org/agent:1.2.0@" + digest, "ghcr.io/org/agent", digest},
	} {
		assert.Equal(t, c.repo, agentapi.ImageRepository(c.ref), c.ref)
		assert.Equal(t, c.version, agentapi.ImageVersion(c.ref), c.ref)
	}
	assert.Equal(t, "r/a:1.0", agentapi.ImageRef("r/a", "1.0"))
	assert.Equal(t, "r/a@"+digest, agentapi.ImageRef("r/a", digest))

	assert.True(t, agentapi.ValidUpdateVersion("1.2.0"))
	assert.True(t, agentapi.ValidUpdateVersion("sha-abc1234"))
	assert.True(t, agentapi.ValidUpdateVersion(digest))
	assert.False(t, agentapi.ValidUpdateVersion(""))
	assert.False(t, agentapi.ValidUpdateVersion("1.0/../x"))
	assert.False(t, agentapi.ValidUpdateVersion("-rm"))
	assert.False(t, agentapi.ValidUpdateVersion("sha256:short"))
}
