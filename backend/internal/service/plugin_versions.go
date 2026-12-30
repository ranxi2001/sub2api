package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrPluginVersionNotFound = apperrors.NotFound("PLUGIN_VERSION_NOT_FOUND", "插件版本不存在或已被替换")
	errPluginVersionConflict = apperrors.Conflict("PLUGIN_VERSION_CONFLICT", "插件状态或可回滚版本已变化，请刷新后重试")
)

// PluginVersion describes a current or retained package without exposing its bytes.
type PluginVersion struct {
	ID              int64     `json:"id"`
	Version         string    `json:"version"`
	SignatureStatus string    `json:"signature_status"`
	InstalledAt     time.Time `json:"installed_at"`
	Current         bool      `json:"current"`
}

func (m *PluginManager) ListVersions(ctx context.Context, pluginID int64) ([]PluginVersion, error) {
	versions, err := m.repo.ListVersions(ctx, pluginID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.NotFound("PLUGIN_NOT_FOUND", "插件不存在")
	}
	return versions, err
}

func (m *PluginManager) Rollback(ctx context.Context, pluginID, versionID int64, installedBy *int64) (*PluginInstallation, error) {
	m.operationMu.Lock()
	defer m.operationMu.Unlock()

	current, err := m.repo.GetByID(ctx, pluginID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.NotFound("PLUGIN_NOT_FOUND", "插件不存在")
	}
	if err != nil {
		return nil, err
	}
	if current.State == PluginStateEnabled || current.State == PluginStateStarting || hasEnabledOpenAIBinding(current.Bindings) {
		return nil, apperrors.Conflict("PLUGIN_ACTIVE", "请先停用插件，再回滚版本")
	}
	version, artifact, err := m.repo.GetVersionArtifact(ctx, pluginID, versionID)
	if err != nil {
		return nil, err
	}
	pkg, err := m.installer.Install(ctx, bytes.NewReader(artifact), installedBy)
	if err != nil {
		return nil, apperrors.BadRequest("PLUGIN_ROLLBACK_PACKAGE_INVALID", fmt.Sprintf("复验历史插件包失败: %v", err))
	}
	if pkg.PluginKey != current.PluginKey || pkg.Version != version {
		if cleanupErr := m.cleanupInstallationFiles(pkg); cleanupErr != nil {
			slog.Warn("plugin_rollback_candidate_cleanup_failed", "plugin_id", pluginID, "error", cleanupErr)
		}
		return nil, apperrors.BadRequest("PLUGIN_ROLLBACK_PACKAGE_INVALID", "数据库插件包与历史版本记录不一致")
	}
	result, err := m.saveInstalledPackage(ctx, pkg, current, versionID)
	if errors.Is(err, ErrPluginStateChanged) || errors.Is(err, ErrPluginVersionNotFound) {
		return nil, errPluginVersionConflict
	}
	return result, err
}

// saveInstalledPackage is shared by upload and rollback, including local cleanup.
// A historical restore goes through the same archive verifier before reaching it.
func (m *PluginManager) saveInstalledPackage(ctx context.Context, pkg, previous *PluginInstallation, versionID int64) (*PluginInstallation, error) {
	bindings := make([]PluginBinding, 0, len(pkg.Manifest.Capabilities))
	for _, capability := range pkg.Manifest.SortedCapabilities() {
		bindings = append(bindings, PluginBinding{
			Capability:     capability.ID,
			Platform:       capability.Platform,
			AccountType:    capability.AccountType,
			RolloutPercent: 100,
		})
	}
	var installed *PluginInstallation
	var err error
	if versionID == 0 {
		installed, err = m.repo.Install(ctx, pkg, bindings)
	} else {
		installed, err = m.repo.RollbackInstall(ctx, previous.ID, versionID, previous.InstalledAt, pkg, bindings)
	}
	if err != nil {
		return nil, errors.Join(err, m.cleanupInstallationFiles(pkg))
	}
	installed.Compatibility = pkg.Compatibility
	local := mergeLocalInstallation(pkg, installed)
	m.mu.Lock()
	localPrevious := m.localInstallations[installed.ID]
	m.localInstallations[installed.ID] = local
	runtime := m.removeRuntimeLocked(installed.ID)
	m.mu.Unlock()
	if runtime != nil {
		runtime.drain(10 * time.Second)
	}
	if previous != nil {
		if cleanupErr := m.cleanupInstallationFiles(previous); cleanupErr != nil {
			slog.Warn("plugin_previous_install_cleanup_failed", "plugin_id", previous.ID, "error", cleanupErr)
		}
	}
	if localPrevious != nil && (previous == nil || localPrevious.InstallPath != previous.InstallPath) {
		if cleanupErr := m.cleanupInstallationFiles(localPrevious); cleanupErr != nil {
			slog.Warn("plugin_previous_local_install_cleanup_failed", "plugin_id", installed.ID, "error", cleanupErr)
		}
	}
	return installed, nil
}
