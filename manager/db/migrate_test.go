package db_test

import (
	"testing"

	"github.com/luanti-hosting/luanti-hosting/manager/testutil"
)

// TestMigrate checks that all migrations apply (SetupRepos migrates) and that a
// second run is a no-op.
func TestMigrate(t *testing.T) {
	testutil.SetupRepos(t)
	testutil.SetupRepos(t)
}
