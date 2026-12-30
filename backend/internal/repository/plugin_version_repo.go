package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *pluginRepository) ListVersions(ctx context.Context, pluginID int64) ([]service.PluginVersion, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT 0 AS id, version, signature_status, installed_at, TRUE AS is_current
		  FROM sub2api_plugin_installations WHERE id = $1
		UNION ALL
		SELECT id, version, signature_status, installed_at, FALSE AS is_current
		  FROM sub2api_plugin_version_history WHERE plugin_id = $1
		ORDER BY is_current DESC
	`, pluginID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	versions := make([]service.PluginVersion, 0, 2)
	for rows.Next() {
		var version service.PluginVersion
		if err := rows.Scan(&version.ID, &version.Version, &version.SignatureStatus, &version.InstalledAt, &version.Current); err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, sql.ErrNoRows
	}
	return versions, nil
}

func (r *pluginRepository) GetVersionArtifact(ctx context.Context, pluginID, versionID int64) (string, []byte, error) {
	var version string
	var artifact []byte
	err := r.db.QueryRowContext(ctx, `
		SELECT version, artifact_data FROM sub2api_plugin_version_history WHERE plugin_id = $1 AND id = $2
	`, pluginID, versionID).Scan(&version, &artifact)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, service.ErrPluginVersionNotFound
	}
	return version, artifact, err
}

type pluginRollbackTarget struct {
	pluginID            int64
	versionID           int64
	expectedInstalledAt time.Time
}

func (r *pluginRepository) RollbackInstall(ctx context.Context, pluginID, versionID int64, expectedInstalledAt time.Time, plugin *service.PluginInstallation, bindings []service.PluginBinding) (*service.PluginInstallation, error) {
	return r.installVersion(ctx, plugin, bindings, pluginRollbackTarget{pluginID, versionID, expectedInstalledAt})
}

// Lock the installation so archival, state checks and replacement serialize
// with other writers. For an absent installation the upsert must insert, since
// a concurrent first install has not been locked or archived here.
func preparePluginVersion(ctx context.Context, tx *sql.Tx, pkg *service.PluginInstallation, target pluginRollbackTarget) (int64, error) {
	var currentID int64
	var currentVersion string
	var installedAt time.Time
	err := tx.QueryRowContext(ctx, `
		SELECT id, version, installed_at FROM sub2api_plugin_installations WHERE plugin_key = $1 FOR UPDATE
	`, pkg.PluginKey).Scan(&currentID, &currentVersion, &installedAt)
	if errors.Is(err, sql.ErrNoRows) && target.versionID == 0 {
		return 0, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrPluginStateChanged
	}
	if err != nil {
		return 0, err
	}
	if target.versionID != 0 {
		if currentID != target.pluginID || !installedAt.Equal(target.expectedInstalledAt) {
			return 0, service.ErrPluginStateChanged
		}
		var matches bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM sub2api_plugin_version_history WHERE plugin_id = $1 AND id = $2 AND version = $3)
		`, target.pluginID, target.versionID, pkg.Version).Scan(&matches); err != nil {
			return 0, err
		}
		if !matches {
			return 0, service.ErrPluginVersionNotFound
		}
	}
	if currentVersion == pkg.Version {
		return currentID, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sub2api_plugin_version_history WHERE plugin_id = $1`, currentID); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO sub2api_plugin_version_history (plugin_id, version, artifact_data, signature_status, installed_at)
		SELECT id, version, artifact_data, signature_status, installed_at
		  FROM sub2api_plugin_installations WHERE id = $1 AND octet_length(artifact_data) > 0
	`, currentID)
	return currentID, err
}
