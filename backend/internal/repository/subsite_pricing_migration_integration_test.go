//go:build integration

package repository

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/migrations"
)

func TestSubsitePricingMigrationUpgrade(t *testing.T) {
	tx := testTx(t)
	_, err := tx.Exec(`
		CREATE TEMP TABLE groups (id BIGINT PRIMARY KEY);
		CREATE TEMP TABLE users (id BIGINT PRIMARY KEY);
		CREATE TEMP TABLE subsites (id BIGINT PRIMARY KEY);
		CREATE TEMP TABLE subsite_groups (purchase_multiplier NUMERIC(12,6) NOT NULL);
		SET LOCAL search_path TO pg_temp;
		INSERT INTO groups VALUES (1);
		INSERT INTO users VALUES (2);
		INSERT INTO subsites VALUES (3);
		INSERT INTO subsite_groups VALUES (1.25)`)
	require.NoError(t, err)
	for range 2 {
		for _, file := range []string{
			"445_group_subsite_distribution.sql",
			"446_subsite_markup_rate.sql",
			"447_subsite_group_markup_override.sql",
			"448_subsite_user_group_rates.sql",
		} {
			data, err := migrations.FS.ReadFile(file)
			require.NoError(t, err)
			_, err = tx.Exec(string(data))
			require.NoError(t, err, file)
		}
	}
	var defaultsOK bool
	require.NoError(t, tx.QueryRow(`SELECT NOT subsite_distributable AND subsite_min_rate_multiplier IS NULL
		AND markup_rate = 0 AND markup_override IS NULL AND purchase_multiplier = 1.25
		FROM groups CROSS JOIN subsites CROSS JOIN subsite_groups`).Scan(&defaultsOK))
	require.True(t, defaultsOK)
	_, err = tx.Exec(`INSERT INTO subsite_user_group_rates VALUES (3,2,1,1.5)
		ON CONFLICT (subsite_id,user_id,group_id) DO NOTHING`)
	require.NoError(t, err)
	_, err = tx.Exec(`UPDATE subsites SET markup_rate = -0.000001`)
	var violation interface{ SQLState() string }
	require.ErrorAs(t, err, &violation)
	require.Equal(t, "23514", violation.SQLState())
}
