// Package testutil holds helpers shared by the manager's tests.
package testutil

import (
	"os"
	"testing"

	"github.com/luanti-hosting/luanti-hosting/manager/db"
	"github.com/stretchr/testify/require"
)

// SetupRepos connects to the database from the PG* variables, migrates it and
// empties all tables. It skips the test when PGHOST is not set, so plain
// `go test ./...` works without postgres. Run DB tests with `-p 1`: packages
// share one database.
func SetupRepos(t *testing.T) *db.Repositories {
	t.Helper()
	if os.Getenv("PGHOST") == "" {
		t.Skip("PGHOST not set, skipping database test")
	}

	sqlDB, g, err := db.Init(db.DSNFromEnv())
	require.NoError(t, err)
	t.Cleanup(func() { sqlDB.Close() })

	require.NoError(t, db.Migrate(sqlDB))
	require.NoError(t, g.Exec(`truncate audit_log, server, node, relay, setting, public.user cascade`).Error)

	return db.NewRepositories(g)
}
