//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPluginVersionHistoryRepository(t *testing.T) {
	ctx := context.Background()
	r := NewPluginRepository(integrationDB)
	key := fmt.Sprintf("test.version-history-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM sub2api_plugin_installations WHERE plugin_key = $1", key)
	})
	newPackage := func(version string, data []byte) *service.PluginInstallation {
		return &service.PluginInstallation{
			PluginKey: key, Name: key, Version: version, ArtifactData: data,
			ArtifactPath: "/tmp/" + version + ".s2plugin",
			InstallPath:  "/tmp/" + version, BinaryPath: "/tmp/" + version + "/plugin",
			BinarySHA256: strings.Repeat("a", 64), SignatureStatus: service.PluginSignatureTrusted,
			State:    service.PluginStateDisabled,
			Manifest: service.PluginManifest{ID: key, Version: version},
		}
	}
	bindings := []service.PluginBinding{{
		Capability: service.PluginCapabilityOpenAIOAuthOutbound, Platform: service.PlatformOpenAI,
		AccountType: service.AccountTypeOAuth, RolloutPercent: 100,
	}}
	legacyPackage := newPackage("0.9.0", nil)
	legacy, err := r.Install(ctx, legacyPackage, bindings)
	require.NoError(t, err)
	firstPackage := newPackage("1.0.0", []byte("fixture-original"))
	first, err := r.Install(ctx, firstPackage, bindings)
	require.NoError(t, err)
	require.Equal(t, legacy.ID, first.ID)
	versions, err := r.ListVersions(ctx, first.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	require.True(t, versions[0].Current)
	require.Equal(t, "1.0.0", versions[0].Version)
	require.NoError(t, r.UpdateConfig(ctx, first.ID, "fixture-encrypted-config", first.BinarySHA256, first.InstalledAt))

	secondPackage := newPackage("2.0.0", []byte("fixture-second"))
	invalidBindings := append(append([]service.PluginBinding(nil), bindings...), bindings...)
	_, err = r.Install(ctx, secondPackage, invalidBindings)
	require.Error(t, err)
	versions, err = r.ListVersions(ctx, first.ID)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	require.Equal(t, "1.0.0", versions[0].Version)

	second, err := r.Install(ctx, secondPackage, bindings)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, "fixture-encrypted-config", second.ConfigEncrypted)
	require.ErrorIs(t, r.BeginEnable(ctx, first.ID, first.BinarySHA256, first.State, first.InstalledAt), service.ErrPluginStateChanged)
	versions, err = r.ListVersions(ctx, second.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	require.Equal(t, "2.0.0", versions[0].Version)
	require.Equal(t, "1.0.0", versions[1].Version)
	firstHistoryID := versions[1].ID
	version, originalArtifact, err := r.GetVersionArtifact(ctx, second.ID, firstHistoryID)
	require.NoError(t, err)
	require.Equal(t, "1.0.0", version)
	require.Equal(t, []byte("fixture-original"), originalArtifact)

	require.NoError(t, r.BeginEnable(ctx, second.ID, second.BinarySHA256, second.State, second.InstalledAt))
	_, err = r.RollbackInstall(ctx, second.ID, firstHistoryID, second.InstalledAt, firstPackage, bindings)
	require.ErrorIs(t, err, service.ErrPluginStateChanged)
	require.NoError(t, r.UpdateState(ctx, second.ID, service.PluginStateDisabled, "", nil, second.BinarySHA256, service.PluginStateStarting, second.InstalledAt))

	var retries sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		retries.Go(func() {
			_, err := r.RollbackInstall(ctx, second.ID, firstHistoryID, second.InstalledAt, firstPackage, bindings)
			results <- err
		})
	}
	retries.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
			continue
		}
		require.ErrorIs(t, err, service.ErrPluginStateChanged)
	}
	require.Equal(t, 1, succeeded)
	restored, err := r.GetByID(ctx, second.ID)
	require.NoError(t, err)
	require.Equal(t, "1.0.0", restored.Version)
	require.Equal(t, service.PluginStateDisabled, restored.State)
	require.Equal(t, "fixture-encrypted-config", restored.ConfigEncrypted)
	require.Len(t, restored.Bindings, 1)
	require.False(t, restored.Bindings[0].Enabled)
	versions, err = r.ListVersions(ctx, restored.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	require.Equal(t, "2.0.0", versions[1].Version)
	require.NotEqual(t, firstHistoryID, versions[1].ID)
	_, _, err = r.GetVersionArtifact(ctx, restored.ID, firstHistoryID)
	require.ErrorIs(t, err, service.ErrPluginVersionNotFound)
	require.ErrorIs(t, r.Delete(ctx, restored.ID, second.BinarySHA256, second.InstalledAt), service.ErrPluginStateChanged)
	require.NoError(t, r.Delete(ctx, restored.ID, restored.BinarySHA256, restored.InstalledAt))
	_, _, err = r.GetVersionArtifact(ctx, restored.ID, versions[1].ID)
	require.ErrorIs(t, err, service.ErrPluginVersionNotFound)
	_, err = r.ListVersions(ctx, restored.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
}
