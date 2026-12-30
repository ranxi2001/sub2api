package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// PluginPreview describes a point-in-time inspection; installation repeats all checks.
type PluginPreview struct {
	Manifest        PluginManifest      `json:"manifest"`
	Compatibility   PluginCompatibility `json:"compatibility"`
	SignatureStatus string              `json:"signature_status"`
	PublisherKeyID  string              `json:"publisher_key_id,omitempty"`
	ArtifactSHA256  string              `json:"artifact_sha256"`
	ExistingVersion string              `json:"existing_version,omitempty"`
	Conflict        bool                `json:"conflict"`
}

func (m *PluginManager) Preview(ctx context.Context, reader io.Reader) (*PluginPreview, error) {
	if m == nil || m.installer == nil || m.cfg == nil {
		return nil, errors.New("插件安装器未配置")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(reader, m.cfg.Plugins.MaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > m.cfg.Plugins.MaxUploadBytes {
		return nil, errors.New("插件包超过大小限制")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("插件包不是有效的 ZIP: %w", err)
	}
	manifest, _, signature, err := m.installer.inspectArchive(archive)
	if err != nil {
		return nil, err
	}
	var total int64
	verified := make(map[string]bool, len(manifest.Files))
	for _, file := range archive.File {
		path := strings.ReplaceAll(file.Name, "\\", "/")
		expected, ok := manifest.Files[path]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		input, err := file.Open()
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, io.LimitReader(input, m.cfg.Plugins.MaxUncompressedBytes-total+1))
		closeErr := input.Close()
		total += n
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if total > m.cfg.Plugins.MaxUncompressedBytes {
			return nil, errors.New("插件包实际解压体积超过限制")
		}
		if hex.EncodeToString(h.Sum(nil)) != expected {
			return nil, fmt.Errorf("插件文件哈希不匹配: %s", path)
		}
		verified[path] = true
	}
	for path := range manifest.Files {
		if !verified[path] {
			return nil, fmt.Errorf("缺少插件文件: %s", path)
		}
	}
	sum := sha256.Sum256(data)
	result := &PluginPreview{Manifest: manifest, Compatibility: EvaluatePluginCompatibility(manifest, m.hostInfo), SignatureStatus: signature, ArtifactSHA256: hex.EncodeToString(sum[:])}
	for _, file := range archive.File {
		if file.Name == pluginSignatureFilename {
			raw, err := readPluginZipFile(file, 64*1024)
			if err != nil {
				return nil, err
			}
			var sig PluginSignature
			if err := json.Unmarshal(raw, &sig); err != nil {
				return nil, err
			}
			result.PublisherKeyID = sig.KeyID
		}
	}
	existing, err := m.repo.GetByKey(ctx, manifest.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		result.ExistingVersion = existing.Version
		result.Conflict = existing.State == PluginStateEnabled || hasEnabledOpenAIBinding(existing.Bindings)
	}
	return result, nil
}
