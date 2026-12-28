package migrations

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProviderAccountMigrations(t *testing.T) {
	for _, tc := range []struct {
		file    string
		clauses []string
	}{
		{"456_mature_providers_max_concurrency.sql", []string{
			"ALTER TABLE mature_providers ADD COLUMN IF NOT EXISTS max_concurrency INTEGER",
			"CHECK (max_concurrency BETWEEN 1 AND 1000000)",
		}},
		{"457_provider_accounts.sql", []string{
			"CREATE TABLE IF NOT EXISTS provider_accounts",
			"account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE",
			"provider_id BIGINT REFERENCES mature_providers(id) ON DELETE SET NULL",
		}},
		{"463_upstream_key_auth.sql", []string{
			"CHECK (auth_mode IN ('token', 'password', 'key_probe', 'key'))",
			"CHECK (site_type IN ('sub2api', 'newapi', 'other'))",
			"ADD COLUMN hold JSONB",
			"ADD COLUMN observation JSONB",
			"ADD COLUMN chosen_group TEXT NOT NULL DEFAULT ''",
			"ADD COLUMN chosen_rate NUMERIC(20,8)",
			"ADD COLUMN chosen_key_digest TEXT NOT NULL DEFAULT ''",
		}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			prefix, _, _ := strings.Cut(tc.file, "_")
			files, err := fs.Glob(FS, prefix+"_*.sql")
			require.NoError(t, err)
			require.Equal(t, []string{tc.file}, files)
			data, err := FS.ReadFile(tc.file)
			require.NoError(t, err)
			sql := strings.Join(strings.Fields(string(data)), " ")
			for _, clause := range tc.clauses {
				require.Contains(t, sql, clause)
			}
		})
	}
}
