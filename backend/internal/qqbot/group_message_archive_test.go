package qqbot

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestArchiveSettings(t *testing.T) {
	var c Config
	require.NoError(t, json.Unmarshal([]byte(`{}`), &c))
	require.False(t, c.ArchiveEnabled)
	require.Equal(t, 30, c.ArchiveRetentionDays)
	require.NoError(t, json.Unmarshal([]byte(`{"archive_enabled":true,"archive_retention_days":0}`), &c))
	out, err := mergeConfigSection(DefaultConfig(), c, "groups")
	require.NoError(t, err)
	require.True(t, out.ArchiveEnabled)
	require.Zero(t, out.ArchiveRetentionDays)
}
