package updater_test

import (
	"os"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/relay/updater"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedFiles(t *testing.T) {
	dir := t.TempDir()
	assert.Nil(t, updater.ReadStatus(dir), "no updater yet")

	require.NoError(t, updater.WriteDesired(dir, "1.2.0"))
	st1, err := os.Stat(updater.DesiredPath(dir))
	require.NoError(t, err)
	// the same version again leaves the file alone
	require.NoError(t, updater.WriteDesired(dir, "1.2.0"))
	st2, err := os.Stat(updater.DesiredPath(dir))
	require.NoError(t, err)
	assert.Equal(t, st1.ModTime(), st2.ModTime())
	b, err := os.ReadFile(updater.DesiredPath(dir))
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":"1.2.0"}`, string(b))

	require.NoError(t, os.WriteFile(updater.StatusPath(dir), []byte(`{"image":"r:1.1","time":1}`), 0o600))
	assert.Equal(t, "r:1.1", updater.ReadStatus(dir).Image)
}
