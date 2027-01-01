package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuotaDeltaHardeningMigrationAddsEpochAndDisposition(t *testing.T) {
	content, err := FS.ReadFile("480_api_key_quota_delta_hardening.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")
	for _, fragment := range []string{
		"ADD COLUMN IF NOT EXISTS quota_reset_epoch BIGINT NOT NULL DEFAULT 0",
		"ADD COLUMN IF NOT EXISTS quota_epoch BIGINT",
		"ADD COLUMN IF NOT EXISTS source_kind TEXT",
		"ADD COLUMN IF NOT EXISTS source_ref TEXT",
		"ADD COLUMN IF NOT EXISTS parent_ref TEXT",
		"ADD COLUMN IF NOT EXISTS status TEXT",
		"ADD COLUMN IF NOT EXISTS attempts INT",
		"discarded_stale_epoch",
		"orphaned_missing_key",
	} {
		require.Contains(t, sql, fragment)
	}
}
