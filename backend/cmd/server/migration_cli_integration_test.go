//go:build integration

package main

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestMigrationCLIPostgresWithoutBusinessDependencies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pg, err := tcpostgres.Run(ctx, "postgres:18.1-alpine3.23", tcpostgres.WithDatabase("migration_cli"), tcpostgres.WithUsername("fixture"), tcpostgres.WithPassword("fixture-password"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pg.Terminate(context.Background())) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	env := []string{"DATABASE_HOST=" + u.Hostname(), "DATABASE_PORT=" + u.Port(), "DATABASE_USER=fixture", "DATABASE_PASSWORD=fixture-password", "DATABASE_DBNAME=migration_cli", "DATABASE_SSLMODE=disable"}
	// The helper enables AUTO_SETUP, provides invalid Redis/JWT config and sets
	// migration_mode=validate. Explicit apply must override the startup policy.
	code, output := runMigrationCLIWithEnv(t, env, "-check-migrations")
	require.Equal(t, 1, code, output)
	require.Contains(t, output, "schema_migrations")
	for _, command := range []string{"-migrate-only", "-check-migrations", "-migrate-only"} {
		code, output = runMigrationCLIWithEnv(t, env, command)
		require.Equal(t, 0, code, output)
		require.Contains(t, output, "Database migrations")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var users, secrets int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&users))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM security_secrets").Scan(&secrets))
	require.Zero(t, users, "migration command must not bootstrap an administrator")
	require.Zero(t, secrets, "migration command must not bootstrap JWT secrets")
}
