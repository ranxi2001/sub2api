package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSupportTicketPunishmentMigration(t *testing.T) {
	content, err := FS.ReadFile("443_support_ticket_punishment.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "ADD COLUMN IF NOT EXISTS support_ticket_temp_banned_until TIMESTAMPTZ")
	require.Contains(t, sql, "ADD COLUMN IF NOT EXISTS support_ticket_penalty_stage INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS support_ticket_violations")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS support_ticket_penalty_events")
}
