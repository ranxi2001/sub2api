//go:build integration

package repository

import (
	"context"
	"database/sql"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestUpstreamKeyAuthUpgradePreservesProductionAccounts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	db := newMigrationCheckDatabase(t)
	production := fstest.MapFS{}
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "463_" {
			continue
		}
		raw, err := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, err)
		production[entry.Name()] = &fstest.MapFile{Data: raw, Mode: 0444}
	}
	require.NoError(t, applyMigrationsFS(ctx, db, production))

	var journalBefore string
	const oldJournal = `SELECT json_agg(s ORDER BY filename)::text FROM schema_migrations s WHERE filename < '463_'`
	require.NoError(t, db.QueryRowContext(ctx, oldJournal).Scan(&journalBefore))
	var oldProviderID, accountID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO mature_providers
		(name,site_type,base_url,auth_mode,account,user_id,credential_cipher,max_concurrency)
		VALUES ('legacy','newapi','https://legacy.example.test','password','fixture-admin','17','fixture-ciphertext',300)
		RETURNING id`).Scan(&oldProviderID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO accounts (name,platform,type,concurrency,credentials)
		VALUES ('legacy-member','openai','apikey',300,'{"base_url":"https://legacy.example.test"}') RETURNING id`).Scan(&accountID))
	_, err = db.ExecContext(ctx, "INSERT INTO provider_accounts(account_id,provider_id) VALUES($1,$2)", accountID, oldProviderID)
	require.NoError(t, err)

	for range 2 {
		require.NoError(t, ApplyMigrations(ctx, db))
		var journalAfter string
		require.NoError(t, db.QueryRowContext(ctx, oldJournal).Scan(&journalAfter))
		require.Equal(t, journalBefore, journalAfter)
		var authMode, siteType, oldAccount, oldUserID, chosenGroup string
		var ciphertextPreserved bool
		var providerLimit, memberLimit int
		var hold, observation []byte
		var chosenRate sql.NullFloat64
		require.NoError(t, db.QueryRowContext(ctx, `SELECT p.auth_mode,p.site_type,p.account,p.user_id,p.credential_cipher='fixture-ciphertext',
			p.max_concurrency,a.concurrency,p.hold,m.observation,m.chosen_group,m.chosen_rate
			FROM provider_accounts m JOIN mature_providers p ON p.id=m.provider_id JOIN accounts a ON a.id=m.account_id
			WHERE m.account_id=$1 AND m.provider_id=$2`, accountID, oldProviderID).Scan(
			&authMode, &siteType, &oldAccount, &oldUserID, &ciphertextPreserved, &providerLimit, &memberLimit, &hold, &observation, &chosenGroup, &chosenRate))
		require.Equal(t, "password", authMode)
		require.Equal(t, "newapi", siteType)
		require.Equal(t, "fixture-admin", oldAccount)
		require.Equal(t, "17", oldUserID)
		require.True(t, ciphertextPreserved)
		require.Equal(t, 300, providerLimit)
		require.Equal(t, 300, memberLimit)
		require.Nil(t, hold)
		require.Nil(t, observation)
		require.Empty(t, chosenGroup)
		require.False(t, chosenRate.Valid)
	}

	insert := func(name, siteType, mode string) error {
		_, err := db.ExecContext(ctx, `INSERT INTO mature_providers (name,site_type,base_url,auth_mode)
			VALUES ($1,$2,'https://upgrade.example.test',$3)`, name, siteType, mode)
		return err
	}
	require.NoError(t, insert("new-key", "other", "key"))
	require.NoError(t, insert("old-token", "newapi", "token"))
	require.NoError(t, insert("old-probe", "sub2api", "key_probe"))
	require.ErrorContains(t, insert("invalid-mode", "other", "unknown"), "mature_providers_auth_mode_check")
	require.ErrorContains(t, insert("invalid-site", "unknown", "key"), "mature_providers_site_type_check")
}
