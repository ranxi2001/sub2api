package repository

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestSubsitePricingMigrations(t *testing.T) {
	for file, clauses := range map[string][]string{
		"445_group_subsite_distribution.sql": {
			"ALTER TABLE groups",
			"ADD COLUMN IF NOT EXISTS subsite_distributable BOOLEAN NOT NULL DEFAULT false",
			"ADD COLUMN IF NOT EXISTS subsite_min_rate_multiplier NUMERIC(12,6) NULL",
		},
		"446_subsite_markup_rate.sql": {
			"ALTER TABLE subsites",
			"ADD COLUMN IF NOT EXISTS markup_rate NUMERIC(12,6) NOT NULL DEFAULT 0",
			"CHECK (markup_rate >= 0)",
		},
		"447_subsite_group_markup_override.sql": {
			"ALTER TABLE subsite_groups",
			"ADD COLUMN IF NOT EXISTS markup_override NUMERIC(12,6) NULL",
			"COMMENT ON COLUMN subsite_groups.purchase_multiplier IS 'Deprecated:",
		},
		"448_subsite_user_group_rates.sql": {
			"CREATE TABLE IF NOT EXISTS subsite_user_group_rates",
			"subsite_id BIGINT NOT NULL REFERENCES subsites(id)",
			"user_id BIGINT NOT NULL REFERENCES users(id)",
			"group_id BIGINT NOT NULL REFERENCES groups(id)",
			"rate_multiplier NUMERIC(12,6) NOT NULL",
			"PRIMARY KEY (subsite_id, user_id, group_id)",
		},
	} {
		t.Run(file, func(t *testing.T) {
			data, err := migrations.FS.ReadFile(file)
			require.NoError(t, err)
			notx, err := validateMigrationExecutionMode(file, string(data))
			require.NoError(t, err)
			require.False(t, notx)
			source := strings.Join(strings.Fields(string(data)), " ")
			require.NotContains(t, strings.ToUpper(source), "DROP ")
			for _, clause := range clauses {
				require.Contains(t, source, clause)
			}
		})
	}
}
