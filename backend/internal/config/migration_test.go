package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadForMigrationsIgnoresBusinessConfiguration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`database:
  host: file-host
  migration_mode: validate
redis:
  port: not-a-number
oidc:
  enabled: true
jwt:
  secret: short
`), 0600))
	t.Setenv("CONFIG_FILE", file)
	t.Setenv("DATABASE_HOST", "env-host")
	t.Setenv("DATABASE_MIGRATION_MODE", " APPLY ")
	t.Setenv("TZ", "UTC")
	cfg, err := LoadForMigrations()
	require.NoError(t, err)
	require.Equal(t, "env-host", cfg.Database.Host)
	require.Equal(t, DatabaseMigrationModeApply, cfg.Database.MigrationMode)
	require.Equal(t, "UTC", cfg.Timezone)
	t.Setenv("DATABASE_MIGRATION_MODE", "")
	cfg, err = LoadForMigrations()
	require.NoError(t, err)
	require.Equal(t, DatabaseMigrationModeValidate, cfg.Database.MigrationMode)
}

func TestDatabaseMigrationMode(t *testing.T) {
	for _, tt := range []struct {
		input, want string
		valid       bool
	}{
		{"", "apply", true}, {"apply", "apply", true}, {" VALIDATE ", "validate", true}, {"skip", "", false},
	} {
		t.Run(tt.input, func(t *testing.T) {
			d := DatabaseConfig{MigrationMode: tt.input}
			err := d.ValidateMigrationMode()
			if !tt.valid {
				require.ErrorContains(t, err, "database.migration_mode")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, d.MigrationMode)
		})
	}
}

func TestLoadForMigrationsErrorsDoNotExposeValues(t *testing.T) {
	for _, body := range []string{"database: [broken-fixture-secret", "database:\n  port: fixture-secret\n"} {
		file := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(file, []byte(body), 0600))
		t.Setenv("CONFIG_FILE", file)
		_, err := LoadForMigrations()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "fixture-secret")
	}
}
