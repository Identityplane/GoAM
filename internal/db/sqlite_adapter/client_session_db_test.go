package sqlite_adapter

import (
	"testing"

	"github.com/Identityplane/GoAM/pkg/db"

	"github.com/stretchr/testify/require"
)

func TestClientSessionCRUD(t *testing.T) {
	// Use the production connection pool. Each independent :memory: connection
	// would otherwise have its own schema in the concurrent redemption test.
	sqldb, err := Init(Config{Driver: "sqlite", DSN: ":memory:"})
	require.NoError(t, err)
	t.Cleanup(func() { sqldb.Close() })
	require.NoError(t, RunMigrations(sqldb))
	clientSessionDB, err := NewClientSessionDB(sqldb)
	require.NoError(t, err)

	db.TemplateTestClientSessionCRUD(t, clientSessionDB)
}
