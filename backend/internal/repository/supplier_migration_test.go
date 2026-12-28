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

func TestSupplierControlsMigration(t *testing.T) {
	const file = "454_supplier_controls.sql"
	data, err := migrations.FS.ReadFile(file)
	require.NoError(t, err)
	_, err = validateMigrationExecutionMode(file, string(data))
	require.NoError(t, err)
	source := strings.Join(strings.Fields(string(data)), " ")
	for _, clause := range []string{"supplier_check_binding", "supplier_binding_forbidden", "NOT a.supply_allow_distillation_group", "a.supply_forbid_coding_annotation", "supplier_unbind", "supplier_guard_schedule", "supplier_review_status <> 'approved'", "supplier_record_rate", "OLD.supplier_review_status='approved'", "supply_distillation", "supply_coding_annotation"} {
		require.Contains(t, source, clause)
	}
}

func TestSupplierRateAcceptanceCatalogMigration(t *testing.T) {
	const file = "465_supplier_rate_acceptance_catalog.sql"
	data, err := migrations.FS.ReadFile(file)
	require.NoError(t, err)
	_, err = validateMigrationExecutionMode(file, string(data))
	require.NoError(t, err)
	source := strings.Join(strings.Fields(string(data)), " ")
	for _, clause := range []string{
		"CREATE TABLE IF NOT EXISTS supplier_rate_products",
		"supplier_product_id BIGINT REFERENCES supplier_rate_products(id)",
		"supplier_rate_accepted BOOLEAN NOT NULL DEFAULT FALSE",
		"UPDATE accounts SET schedulable=false,supplier_rate_accepted=false",
		"supplier_rate_acceptance_guard",
		"NOT NEW.supplier_rate_accepted",
	} {
		require.Contains(t, source, clause)
	}
}
