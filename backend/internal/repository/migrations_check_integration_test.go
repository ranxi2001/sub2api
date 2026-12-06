//go:build integration

package repository

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func newMigrationCheckDatabase(t *testing.T) *sql.DB {
	t.Helper()
	u, err := url.Parse(integrationPostgresDSN)
	require.NoError(t, err)
	name := "migration_check_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = integrationDB.Exec("CREATE DATABASE " + pq.QuoteIdentifier(name))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec("DROP DATABASE " + pq.QuoteIdentifier(name))
		require.NoError(t, err)
	})
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// The shared integration harness applies the complete embedded set, including
// indexes introduced by the other PRs. Validate that real history unchanged.
func TestMigrationCheckCompleteCombinedSchema(t *testing.T) {
	var before, after string
	const journal = "SELECT json_agg(s ORDER BY filename)::text FROM schema_migrations s"
	require.NoError(t, integrationDB.QueryRow(journal).Scan(&before))
	require.NoError(t, CheckMigrations(t.Context(), integrationDB))
	require.NoError(t, integrationDB.QueryRow(journal).Scan(&after))
	require.Equal(t, before, after)
	var indexExists bool
	require.NoError(t, integrationDB.QueryRow("SELECT to_regclass('idx_accounts_upstream_cost_guard_scan') IS NOT NULL").Scan(&indexExists))
	require.True(t, indexExists)
}

func TestMigrationCheckPostgresReadOnlyAndRecovery(t *testing.T) {
	db := newMigrationCheckDatabase(t)
	ctx := context.Background()
	fsys := fstest.MapFS{"001_fixture.sql": &fstest.MapFile{Data: []byte("CREATE TABLE fixture (id bigint);")}}
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "read schema_migrations")
	var tables int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables))
	require.Zero(t, tables, "check must not create schema_migrations or Atlas tables")
	require.NoError(t, applyMigrationsFS(ctx, db, fsys))
	require.NoError(t, checkMigrationsFS(ctx, db, fsys))

	// Pending and checksum errors must retain the exact journal contents.
	var historyBefore string
	require.NoError(t, db.QueryRow("SELECT json_agg(s ORDER BY filename)::text FROM schema_migrations s").Scan(&historyBefore))
	fsys["002_pending.sql"] = &fstest.MapFile{Data: []byte("ALTER TABLE fixture ADD COLUMN label text;")}
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "002_pending.sql")
	fsys["001_fixture.sql"] = &fstest.MapFile{Data: []byte("SELECT 2;")}
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "checksum mismatch")
	var historyAfter string
	require.NoError(t, db.QueryRow("SELECT json_agg(s ORDER BY filename)::text FROM schema_migrations s").Scan(&historyAfter))
	require.Equal(t, historyBefore, historyAfter)
	fsys["001_fixture.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE fixture (id bigint);")}
	require.NoError(t, applyMigrationsFS(ctx, db, fsys))
	require.NoError(t, checkMigrationsFS(ctx, db, fsys))
	_, err := db.Exec("INSERT INTO schema_migrations(filename, checksum) VALUES ('999_future.sql', 'future')")
	require.NoError(t, err)
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "unknown applied migration(s): 999_future.sql")
	_, err = db.Exec("DELETE FROM schema_migrations WHERE filename='999_future.sql'")
	require.NoError(t, err)

	// A view with a write-producing read proves the transaction itself forbids
	// writes; this catches regressions even if the application still issues SELECT.
	_, err = db.Exec(`DROP TABLE schema_migrations;
 CREATE SEQUENCE forbidden_write;
 CREATE VIEW schema_migrations AS SELECT '001_fixture.sql'::text AS filename, nextval('forbidden_write')::text AS checksum;`)
	require.NoError(t, err)
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "read-only transaction")
	var called bool
	require.NoError(t, db.QueryRow("SELECT is_called FROM forbidden_write").Scan(&called))
	require.False(t, called)
}

func TestMigrationCheckPostgresLocksAndApplyFailure(t *testing.T) {
	db := newMigrationCheckDatabase(t)
	ctx := context.Background()
	fsys := fstest.MapFS{"001_fixture.sql": &fstest.MapFile{Data: []byte("CREATE TABLE fixture(id bigint);")}}
	lock, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = lock.Close() }()
	require.NoError(t, pgAdvisoryLock(ctx, lock))
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "migration is in progress")
	bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	require.ErrorContains(t, applyMigrationsFS(bounded, db, fsys), "acquire migrations lock")
	require.NoError(t, pgAdvisoryUnlock(ctx, lock))
	require.NoError(t, applyMigrationsFS(ctx, db, fsys))
	require.NoError(t, checkMigrationsFS(ctx, db, fsys))
	// A failed transactional migration rolls back and releases the session lock.
	fsys["002_failure.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE rolled_back(id bigint); SELECT 1/0;")}
	require.ErrorContains(t, applyMigrationsFS(ctx, db, fsys), "002_failure.sql")
	var exists bool
	require.NoError(t, db.QueryRow("SELECT to_regclass('rolled_back') IS NOT NULL").Scan(&exists))
	require.False(t, exists)
	fsys["002_failure.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE rolled_back(id bigint);")}
	fsys["003_index_notx.sql"] = &fstest.MapFile{Data: []byte("CREATE INDEX CONCURRENTLY IF NOT EXISTS fixture_id_idx ON fixture(id);")}
	require.NoError(t, applyMigrationsFS(ctx, db, fsys))
	require.NoError(t, checkMigrationsFS(ctx, db, fsys))
}

func TestMigrationCheckPostgresVerifiedRenames(t *testing.T) {
	db := newMigrationCheckDatabase(t)
	ctx := context.Background()
	_, err := db.Exec(schemaMigrationsTableDDL)
	require.NoError(t, err)
	const name = "152_scheduler_outbox_dedup_key.sql"
	rename := renamedMigrations[name]
	data, err := migrations.FS.ReadFile(name)
	require.NoError(t, err)
	fsys := fstest.MapFS{name: &fstest.MapFile{Data: data}}
	_, err = db.Exec("INSERT INTO schema_migrations(filename, checksum) VALUES ($1,$2)", rename.previousName, rename.checksum)
	require.NoError(t, err)
	require.NoError(t, checkMigrationsFS(ctx, db, fsys))
	// There is no scheduler_outbox table: validation must not replay DDL.
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&count))
	require.Equal(t, 1, count)
	fsys[name].Data = []byte("SELECT 1;")
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "renamed file")
	fsys[name].Data = data
	_, err = db.Exec("UPDATE schema_migrations SET checksum='drift'")
	require.NoError(t, err)
	require.ErrorContains(t, checkMigrationsFS(ctx, db, fsys), "previous name")
}
