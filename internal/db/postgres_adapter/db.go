package postgres_adapter

import (
	"context"
	"embed"
	"fmt"
	"strings"
	"testing"

	"github.com/Identityplane/GoAM/internal/logger"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

type Config struct {
	Driver string // "postgres" or "pgx"
	DSN    string
}

type DB struct {
}

func Init(cfg Config) (*pgxpool.Pool, error) {
	log := logger.GetGoamLogger()

	poolConfig, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("error parsing pgx pool config: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		return nil, fmt.Errorf("error creating pgx pool: %w", err)
	}

	// Test the connection
	if err := pool.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("ping: %w", err)
	}

	// Excetute statement to check database oid and log it
	rows, err := pool.Query(context.Background(), `
		SELECT oid, datname 
		FROM pg_database 
		WHERE datname = current_database();
	`)
	if err != nil {
		return nil, fmt.Errorf("check database: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var oid uint32
		var datname string
		if err := rows.Scan(&oid, &datname); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		log.Debug().
			Str("database", datname).
			Uint32("oid", oid).
			Msg("database info")
	}

	log.Debug().
		Int32("min_pool_size", poolConfig.MinConns).
		Int32("max_pool_size", poolConfig.MaxConns).
		Msg("initialized connection pool")
	return pool, nil
}

func setupTestDB(t *testing.T) (*pgxpool.Pool, error) {

	if testing.Short() {
		t.Skip("skipping test with testcontainers in short mode")
		return nil, nil
	}

	ctx := context.Background()
	req := testcontainers.ContainerRequest{
		Image:        "postgres:15",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "goiam",
			"POSTGRES_PASSWORD": "secret123",
			"POSTGRES_DB":       "goiamdb",
		},
		// The initial bootstrap server only accepts Unix socket connections.
		// Wait for the final server before running migrations over TCP.
		WaitingFor: wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
	}

	postgresContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = postgresContainer.Terminate(ctx) })

	// Get the container's host and port
	host, err := postgresContainer.Host(ctx)
	require.NoError(t, err)
	port, err := postgresContainer.MappedPort(ctx, "5432")
	require.NoError(t, err)

	// Create the connection string
	dsn := fmt.Sprintf("postgres://goiam:secret123@%s:%s/goiamdb?sslmode=disable", host, port.Port())

	// Connect to the database
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)

	// Run migrations
	err = RunMigrations(pool)
	require.NoError(t, err)

	return pool, nil
}

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Uses embed fs to load migrations and run them over the database connection in order
func RunMigrations(db *pgxpool.Pool) error {
	log := logger.GetGoamLogger()

	// Open migrations folder
	migrations, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("failed to read migrations: %w", err)
	}

	// go over all files in migrations folder
	for _, migration := range migrations {
		// read file
		migrationFile, err := migrationsFS.ReadFile("migrations/" + migration.Name())
		if err != nil {
			return fmt.Errorf("failed to read migration: %w", err)
		}

		// Only expecute up migrations
		if strings.Contains(migration.Name(), "up.sql") {
			// Log name of migration
			log.Debug().
				Str("migration", migration.Name()).
				Msg("running migration")

			// run migration
			_, err = db.Exec(context.Background(), string(migrationFile))
			if err != nil {
				return fmt.Errorf("failed to run migration: %w", err)
			}
		}
	}

	return nil
}
