package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUserSupportTicketBannedMigration(t *testing.T) {
	content, err := FS.ReadFile("442_user_support_ticket_banned.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "ALTER TABLE users ADD COLUMN IF NOT EXISTS support_ticket_banned BOOLEAN NOT NULL DEFAULT FALSE")
}
