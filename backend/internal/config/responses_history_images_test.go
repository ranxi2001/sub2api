package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func setupResponsesHistoryImagesFile(t *testing.T, yaml string) {
	t.Helper()
	resetViperWithJWTSecret(t)
	for _, key := range []string{"MODE", "WARN_MIB", "COMPACT_MIB", "MAX_MIB", "API_KEY_IDS", "ENABLE_DEEPSEEK", "OMIT_OLD_IMAGES"} {
		t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_"+key, "")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	t.Setenv("CONFIG_FILE", path)
}

func TestResponsesHistoryImagesDefaults(t *testing.T) {
	setupResponsesHistoryImagesFile(t, "gateway: {}\n")
	cfg, err := Load()
	require.NoError(t, err)
	got := cfg.Gateway.ResponsesHistoryImages
	require.Equal(t, "off", got.Mode)
	require.Equal(t, 60, got.WarnMiB)
	require.Equal(t, 80, got.CompactMiB)
	require.Equal(t, 96, got.MaxMiB)
	require.Empty(t, got.APIKeyIDs)
	require.False(t, got.EnableDeepSeek)
	require.False(t, got.OmitOldImages)
	require.False(t, got.AppliesToAPIKey(101))
}

func TestResponsesHistoryImagesLoadFromFile(t *testing.T) {
	setupResponsesHistoryImagesFile(t, `gateway:
  responses_history_images:
    mode: compact
    enable_deepseek: true
    omit_old_images: true
    warn_mib: 32
    compact_mib: 64
    max_mib: 128
    api_key_ids: ["101", "9007199254740993"]
`)
	cfg, err := Load()
	require.NoError(t, err)
	got := cfg.Gateway.ResponsesHistoryImages
	require.Equal(t, ResponsesHistoryImagesConfig{
		Mode: "compact", EnableDeepSeek: true, OmitOldImages: true, WarnMiB: 32, CompactMiB: 64, MaxMiB: 128,
		APIKeyIDs: []int64{101, 9007199254740993},
	}, got)
	require.True(t, got.AppliesToAPIKey(101))
	require.True(t, got.AppliesToAPIKey(9007199254740993))
	require.False(t, got.AppliesToAPIKey(9007199254740992))
	require.False(t, got.AppliesToAPIKey(0))
}

func TestResponsesHistoryImagesLoadFromEnv(t *testing.T) {
	setupResponsesHistoryImagesFile(t, `gateway:
  responses_history_images:
    api_key_ids: ["303"]
`)
	t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_MODE", "warn")
	t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_ENABLE_DEEPSEEK", "true")
	t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_OMIT_OLD_IMAGES", "true")
	t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_API_KEY_IDS", "101,202")
	cfg, err := Load()
	require.NoError(t, err)
	got := cfg.Gateway.ResponsesHistoryImages
	require.Equal(t, "warn", got.Mode)
	require.True(t, got.EnableDeepSeek)
	require.True(t, got.OmitOldImages)
	require.Equal(t, []int64{101, 202}, got.APIKeyIDs)
	require.True(t, got.AppliesToAPIKey(202))
	require.False(t, got.AppliesToAPIKey(303))
}

func TestResponsesHistoryImagesRejectsInvalidFile(t *testing.T) {
	for _, tc := range []struct{ name, fields, wantErr string }{
		{"unknown mode", "mode: auto", "mode"},
		{"missing IDs", "mode: warn", "api_key_ids"},
		{"empty IDs", "mode: compact, api_key_ids: []", "api_key_ids"},
		{"scalar instead of list", `mode: warn, api_key_ids: "101,202"`, "api_key_ids"},
		{"bare decimal", `mode: warn, api_key_ids: ["202", 101]`, "api_key_ids"},
		{"bare octal", "mode: warn, api_key_ids: [0101]", "api_key_ids"},
		{"bare hex", "mode: compact, api_key_ids: [0x65]", "api_key_ids"},
		{"bare float", "mode: warn, api_key_ids: [101.0]", "api_key_ids"},
		{"bare boolean", "mode: compact, api_key_ids: [true]", "api_key_ids"},
		{"fractional threshold", "warn_mib: 60.5", "warn_mib"},
		{"explicit zero", `mode: warn, api_key_ids: ["101"], warn_mib: 0`, "warn_mib"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupResponsesHistoryImagesFile(t, "gateway:\n  responses_history_images: {"+tc.fields+"}\n")
			_, err := Load()
			require.ErrorContains(t, err, "gateway.responses_history_images")
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestResponsesHistoryImagesRejectsNoncanonicalIDs(t *testing.T) {
	for _, id := range []string{"0101", "0x65", "0", "-1", "+101", " 101", "101 ", "1_01", "true", "101.0", "1e2", "", "9223372036854775808"} {
		t.Run("yaml/"+id, func(t *testing.T) {
			setupResponsesHistoryImagesFile(t, `gateway:
  responses_history_images:
    mode: warn
    api_key_ids: ["202", "`+id+`"]
`)
			_, err := Load()
			require.ErrorContains(t, err, "api_key_ids")
		})
		t.Run("env/"+id, func(t *testing.T) {
			setupResponsesHistoryImagesFile(t, "gateway: {}\n")
			t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_MODE", "compact")
			t.Setenv("GATEWAY_RESPONSES_HISTORY_IMAGES_API_KEY_IDS", "202,"+id)
			_, err := Load()
			require.ErrorContains(t, err, "api_key_ids")
		})
	}
}

func TestResponsesHistoryImagesValidate(t *testing.T) {
	require.NoError(t, (ResponsesHistoryImagesConfig{}).Validate())
	require.NoError(t, (ResponsesHistoryImagesConfig{Mode: "off"}).Validate())
	require.Error(t, (ResponsesHistoryImagesConfig{Mode: "off", MaxMiB: 96}).Validate())
	c := ResponsesHistoryImagesConfig{
		Mode: "warn", WarnMiB: 1, CompactMiB: 255, MaxMiB: 256, APIKeyIDs: []int64{101},
	}
	require.NoError(t, c.Validate())
	require.True(t, c.AppliesToAPIKey(101))
	for _, mode := range []string{"", "off", "unknown"} {
		c.Mode = mode
		require.False(t, c.AppliesToAPIKey(101))
	}
	for _, mode := range []string{"warn", "compact"} {
		c.Mode = mode
		c.APIKeyIDs = nil
		require.False(t, c.AppliesToAPIKey(101))
		require.ErrorContains(t, c.Validate(), "api_key_ids")
	}
	for _, tc := range []struct{ warn, compact, max int }{
		{0, 0, 0}, {-1, 80, 96}, {0, 80, 96}, {80, 80, 96},
		{81, 80, 96}, {60, 96, 96}, {60, 97, 96}, {60, 80, 257},
	} {
		bad := ResponsesHistoryImagesConfig{
			Mode: "compact", WarnMiB: tc.warn, CompactMiB: tc.compact, MaxMiB: tc.max, APIKeyIDs: []int64{101},
		}
		require.ErrorContains(t, bad.Validate(), "warn_mib", "thresholds: %+v", tc)
	}
}
