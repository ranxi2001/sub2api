package main

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMigrationCLIHelper(t *testing.T) {
	if os.Getenv("SUB2API_MIGRATION_CLI_HELPER") != "1" {
		return
	}
	split := 0
	for i, arg := range os.Args {
		if arg == "--" {
			split = i + 1
			break
		}
	}
	os.Args = append([]string{"sub2api"}, os.Args[split:]...)
	flag.CommandLine = flag.NewFlagSet("sub2api", flag.ExitOnError)
	main()
	os.Exit(0)
}

func TestMigrationCLIRejectsConflictsBeforeConnecting(t *testing.T) {
	for _, args := range [][]string{
		{"-migrate-only", "-check-migrations"}, {"-migrate-only", "-setup"}, {"-check-migrations", "-version"},
		{"-migrate-only", "-migrate-mihomo=/tmp/fixture"}, {"-check-migrations", "-check-managed-mihomo=/tmp/fixture"}, {"-check-migrations", "unexpected"},
	} {
		t.Run(args[1], func(t *testing.T) {
			code, output := runMigrationCLI(t, args...)
			require.Equal(t, 2, code, output)
			require.NotContains(t, output, "First run detected")
		})
	}
}

func TestMigrationCLIFailsWithoutStartingSetupOrRedis(t *testing.T) {
	for _, flag := range []string{"-migrate-only", "-check-migrations"} {
		t.Run(flag, func(t *testing.T) {
			code, output := runMigrationCLI(t, flag)
			require.Equal(t, 1, code, output)
			require.Contains(t, output, "connect database")
			require.NotContains(t, output, "First run detected")
			require.NotContains(t, output, "Auto setup")
			require.NotContains(t, output, "fixture-secret")
		})
	}
}

func runMigrationCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	return runMigrationCLIWithEnv(t, nil, args...)
}

func runMigrationCLIWithEnv(t *testing.T, extraEnv []string, args ...string) (int, string) {
	t.Helper()
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte("redis:\n  port: invalid\njwt:\n  secret: short\n"), 0600))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	executable, err := os.Executable()
	require.NoError(t, err)
	command := exec.CommandContext(ctx, executable, append([]string{"-test.run=^TestMigrationCLIHelper$", "--"}, args...)...)
	command.Env = append(os.Environ(), "SUB2API_MIGRATION_CLI_HELPER=1", "CONFIG_FILE="+configFile, "DATA_DIR="+dir,
		"DATABASE_HOST=127.0.0.1", "DATABASE_PORT=1", "DATABASE_PASSWORD=fixture-secret", "DATABASE_MIGRATION_MODE=validate", "AUTO_SETUP=true", "TZ=UTC")
	command.Env = append(command.Env, extraEnv...)
	output, err := command.CombinedOutput()
	require.NoError(t, ctx.Err(), string(output))
	if err == nil {
		return 0, string(output)
	}
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, string(output))
	return exit.ExitCode(), string(output)
}

func TestSetupRejectsValidateModeBeforePromptOrWrites(t *testing.T) {
	code, output := runMigrationCLI(t, "-setup")
	require.Equal(t, 2, code, output)
	require.Contains(t, output, "-setup cannot run with database.migration_mode=validate")
}
