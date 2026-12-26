package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSubsiteDefaultGroupAuthorizationMigration(t *testing.T) {
	content, err := FS.ReadFile("455_subsite_default_group_authorization.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "INSERT INTO subsite_groups (subsite_id, group_id, enabled) SELECT s.id, g.id, TRUE FROM subsites s CROSS JOIN groups g")
	require.Contains(t, sql, "WHERE s.status <> 'closed' AND g.deleted_at IS NULL AND g.is_exclusive IS NOT TRUE ON CONFLICT (subsite_id, group_id) DO NOTHING;")
	require.Contains(t, sql, "DELETE FROM subsite_groups sg USING groups g WHERE sg.group_id = g.id AND g.is_exclusive;")
}
