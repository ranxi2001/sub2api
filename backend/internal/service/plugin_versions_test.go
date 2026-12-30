//go:build unit

package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPluginRollbackRevalidatesArchivedArtifact(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	const publisher = "version-test"

	for _, tc := range []struct {
		name        string
		artifact    string
		trust       bool
		installed   string
		wantedError string
	}{
		{name: "trusted signature", artifact: "trusted", trust: true, installed: PluginStateDisabled},
		{name: "revoked trusted publisher", artifact: "trusted", installed: PluginStateDisabled, wantedError: "复验历史插件包失败"},
		{name: "unsigned", artifact: "unsigned", trust: true, installed: PluginStateDisabled, wantedError: "不允许安装未签名插件"},
		{name: "different version", artifact: "different version", trust: true, installed: PluginStateDisabled, wantedError: "历史版本记录不一致"},
		{name: "active", artifact: "trusted", trust: true, installed: PluginStateEnabled, wantedError: "请先停用插件"},
		{name: "starting", artifact: "trusted", trust: true, installed: PluginStateStarting, wantedError: "请先停用插件"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testPluginConfig(t.TempDir(), false)
			if tc.trust {
				cfg.Plugins.TrustedPublishers[publisher] = base64.StdEncoding.EncodeToString(public)
			}
			manifest := testPluginManifest(nil)
			if tc.artifact == "different version" {
				manifest.Version = "0.2.3"
			}
			signer := private
			if tc.artifact == "unsigned" {
				signer = nil
			}
			repo := &pluginRollbackRepository{
				current:  PluginInstallation{ID: 7, PluginKey: testPluginManifest(nil).ID, Version: "0.2.0", State: tc.installed},
				artifact: buildPluginArchive(t, manifest, signer, publisher, nil),
			}
			manager := NewPluginManager(repo, nil, cfg, PluginHostInfo{Version: "0.1.179"}, nil)
			restored, err := manager.Rollback(context.Background(), 7, 9, nil)
			if tc.wantedError != "" {
				require.ErrorContains(t, err, tc.wantedError)
				require.Equal(t, "0.2.0", repo.current.Version)
				require.Nil(t, restored)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "0.1.0", restored.Version)
			require.Equal(t, PluginSignatureTrusted, restored.SignatureStatus)
			require.Equal(t, PluginStateDisabled, restored.State)
			require.False(t, restored.Bindings[0].Enabled)
		})
	}
}

type pluginRollbackRepository struct {
	PluginRepository
	current  PluginInstallation
	artifact []byte
}

func (r *pluginRollbackRepository) GetByID(context.Context, int64) (*PluginInstallation, error) {
	old := r.current
	return &old, nil
}

func (r *pluginRollbackRepository) GetVersionArtifact(context.Context, int64, int64) (string, []byte, error) {
	return "0.1.0", r.artifact, nil
}

func (r *pluginRollbackRepository) RollbackInstall(_ context.Context, id, _ int64, _ time.Time, pkg *PluginInstallation, bindings []PluginBinding) (*PluginInstallation, error) {
	r.current = *pkg
	r.current.ID = id
	r.current.Bindings = bindings
	return &r.current, nil
}
