package service

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

type previewRepo struct {
	PluginRepository
	existing *PluginInstallation
}

func (r previewRepo) GetByKey(_ context.Context, _ string) (*PluginInstallation, error) {
	if r.existing == nil {
		return nil, sql.ErrNoRows
	}
	return r.existing, nil
}

func TestPluginPreviewInspectionAndIsolation(t *testing.T) {
	root := t.TempDir()
	cfg := testPluginConfig(root, true)
	manager := NewPluginManager(previewRepo{}, nil, cfg, PluginHostInfo{Version: "0.1.179"}, nil)
	archive := buildTestPluginArchive(t, nil, "")
	preview, err := manager.Preview(context.Background(), bytes.NewReader(archive))
	require.NoError(t, err)
	require.Equal(t, "com.example.openai-transport", preview.Manifest.ID)
	require.Equal(t, PluginSignatureUnsigned, preview.SignatureStatus)
	require.Len(t, preview.ArtifactSHA256, 64)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)
	manager.repo = previewRepo{existing: &PluginInstallation{Version: "0.9.0", State: PluginStateEnabled}}
	preview, err = manager.Preview(context.Background(), bytes.NewReader(archive))
	require.NoError(t, err)
	require.Equal(t, "0.9.0", preview.ExistingVersion)
	require.True(t, preview.Conflict)
	manifest := testPluginManifest(map[string][]byte{"bin/plugin": []byte("binary"), "ui/index.html": []byte("<html></html>")})
	manifest.Files["bin/plugin"] = string(bytes.Repeat([]byte("0"), 64))
	_, err = manager.Preview(context.Background(), bytes.NewReader(buildPluginArchive(t, manifest, nil, "", nil)))
	require.ErrorContains(t, err, "哈希不匹配")
	entries, err = os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)
}

// The shared manifest inspector normalizes whitespace, but installation resolves
// the archive's actual names. Preview must not report such a package as valid.
func TestPluginPreviewRejectsUnresolvableArchiveName(t *testing.T) {
	root := t.TempDir()
	cfg := testPluginConfig(root, true)
	manager := NewPluginManager(previewRepo{}, nil, cfg, PluginHostInfo{Version: "0.1.179"}, nil)
	manifest := testPluginManifest(nil)
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	writeZipEntry(t, writer, "manifest.json", raw)
	writeZipEntry(t, writer, " bin/plugin ", []byte("binary"))
	writeZipEntry(t, writer, "ui/index.html", []byte("<html></html>"))
	require.NoError(t, writer.Close())
	_, err = manager.Preview(context.Background(), bytes.NewReader(buffer.Bytes()))
	require.ErrorContains(t, err, "缺少插件文件")
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)
	_, err = manager.installer.Install(context.Background(), bytes.NewReader(buffer.Bytes()), nil)
	require.ErrorContains(t, err, "缺少插件文件")
}
