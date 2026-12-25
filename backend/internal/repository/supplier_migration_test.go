package repository

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestSupplierPortalMigration(t *testing.T) {
	const file = "450_supplier_portal.sql"
	data, err := migrations.FS.ReadFile(file)
	require.NoError(t, err)
	notx, err := validateMigrationExecutionMode(file, string(data))
	require.NoError(t, err)
	require.False(t, notx)
	source := strings.Join(strings.Fields(string(data)), " ")
	for _, clause := range []string{
		"CREATE TABLE IF NOT EXISTS suppliers",
		"ALTER TABLE users ADD COLUMN IF NOT EXISTS supplier_id BIGINT NULL",
		"ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_id BIGINT NULL",
		"supplier_review_status VARCHAR(32) NOT NULL DEFAULT 'none'",
		"supplier_declared_rate DOUBLE PRECISION NULL",
		"supply_allow_distillation_group BOOLEAN NOT NULL DEFAULT FALSE",
		"supply_forbid_distillation BOOLEAN NOT NULL DEFAULT FALSE",
		"supply_forbid_coding_annotation BOOLEAN NOT NULL DEFAULT FALSE",
		"CREATE TABLE IF NOT EXISTS supplier_rate_changes",
	} {
		require.Contains(t, source, clause)
	}
}
