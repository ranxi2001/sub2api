//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestQQProviderMigrationPreservesPreviewAndProductionConstraints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	image := os.Getenv("SUB2API_TEST_POSTGRES_IMAGE")
	if image == "" {
		image = "postgres:18.1-alpine3.23"
	}
	pg, err := tcpostgres.Run(ctx, image, tcpostgres.WithDatabase("qq_migration_test"),
		tcpostgres.WithUsername("fixture"), tcpostgres.WithPassword("synthetic"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pg.Terminate(context.Background())) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	legacy, err := FS.ReadFile("239_add_qq_provider_type.sql")
	require.NoError(t, err)
	forward, err := FS.ReadFile("409_reconcile_qq_provider_type.sql")
	require.NoError(t, err)

	for _, scenario := range []string{"production", "preview 239 applied", "missing constraints", "extended providers"} {
		t.Run(scenario, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = tx.Rollback() })
			targets := []struct{ table, column, constraint string }{
				{"users", "signup_source", "users_signup_source_check"},
				{"auth_identities", "provider_type", "auth_identities_provider_type_check"},
				{"auth_identity_channels", "provider_type", "auth_identity_channels_provider_type_check"},
				{"pending_auth_sessions", "provider_type", "pending_auth_sessions_provider_type_check"},
			}
			for _, target := range targets {
				_, err = tx.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s (%s TEXT NOT NULL)", target.table, target.column))
				require.NoError(t, err)
				if scenario != "missing constraints" {
					providers := "'email', 'linuxdo', 'wechat', 'oidc', 'github', 'google', 'dingtalk'"
					if scenario == "extended providers" {
						providers += ", 'future_provider'"
					}
					_, err = tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s IN (%s))", target.table, target.constraint, target.column, providers))
					require.NoError(t, err)
				}
				_, err = tx.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES ('email')", target.table, target.column))
				require.NoError(t, err)
			}
			constraintOID := func(table, name string) int64 {
				var oid int64
				require.NoError(t, tx.QueryRowContext(ctx, "SELECT oid::bigint FROM pg_constraint WHERE conrelid = $1::regclass AND conname = $2", table, name).Scan(&oid))
				return oid
			}
			before := map[string]int64{}
			if scenario == "preview 239 applied" {
				_, err = tx.ExecContext(ctx, string(legacy))
				require.NoError(t, err)
				for _, target := range targets {
					before[target.table] = constraintOID(target.table, target.constraint)
				}
			}
			_, err = tx.ExecContext(ctx, string(forward))
			require.NoError(t, err)
			for _, target := range targets {
				oid := constraintOID(target.table, target.constraint)
				if scenario == "preview 239 applied" {
					require.Equal(t, before[target.table], oid, "QQ-aware constraints should not be recreated")
				}
				before[target.table] = oid
				providers := []string{"email", "linuxdo", "wechat", "oidc", "github", "google", "dingtalk", "qq"}
				if scenario == "extended providers" {
					providers = append(providers, "future_provider")
				}
				for _, provider := range providers {
					_, err = tx.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES ($1)", target.table, target.column), provider)
					require.NoError(t, err)
				}
				_, err = tx.ExecContext(ctx, "SAVEPOINT invalid_provider")
				require.NoError(t, err)
				_, err = tx.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES ('unsupported')", target.table, target.column))
				require.Error(t, err)
				_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT invalid_provider")
				require.NoError(t, err)
			}
			_, err = tx.ExecContext(ctx, string(forward))
			require.NoError(t, err)
			for _, target := range targets {
				require.Equal(t, before[target.table], constraintOID(target.table, target.constraint), "replay should avoid redundant DDL")
				var count int
				err = tx.QueryRowContext(ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = 'email'", target.table, target.column)).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 2, count, "historical rows must survive")
			}
		})
	}
}
