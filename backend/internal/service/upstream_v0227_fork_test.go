package service

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestUpstreamV0227KeywordFastPathKeepsCurrentUserBoundary(t *testing.T) {
	body := []byte("{\"input\":[{\"role\":\"user\",\"content\":\"historical forbidden\"},{\"role\":\"assistant\",\"content\":\"answer\"},{\"role\":\"user\",\"content\":\"<system-reminder>current marker</system-reminder>\"},{\"type\":\"function_call_output\",\"call_id\":\"call_fixture\",\"output\":\"current tool output\"}]}")
	content, keywords := extractContentModerationInputFast(ContentModerationProtocolOpenAIResponses, body, true, true)
	require.NotContains(t, keywords, "historical forbidden")
	require.Contains(t, keywords, "current marker")
	require.Contains(t, keywords, "current tool output")
	require.NotContains(t, content.Text, "current marker")
	require.Contains(t, content.Text, "current tool output")
}

func TestUpstreamV0227SelectedAccountExclusion(t *testing.T) {
	svc, settings, calls := categoryFixtureService(t, "jailbreak", 0.99, true)
	var cfg ContentModerationConfig
	require.NoError(t, json.Unmarshal([]byte(settings.values[SettingKeyContentModerationConfig]), &cfg))
	cfg.ExcludedAccountIDs = []int64{77}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	settings.values[SettingKeyContentModerationConfig] = string(raw)
	input := exemptionInput(false)
	input.UpstreamAccount = &Account{ID: 77}
	d, err := svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, d.Allowed)
	require.Zero(t, *calls)
	input.UpstreamAccount = &Account{ID: 78}
	d, err = svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, d.Blocked)
	require.Equal(t, 1, *calls)
}

func TestUpstreamV0227CategorySwitchInvalidatesCleanCache(t *testing.T) {
	svc, settings, calls := categoryFixtureService(t, "jailbreak", 0.99, false)
	var cfg ContentModerationConfig
	require.NoError(t, json.Unmarshal([]byte(settings.values[SettingKeyContentModerationConfig]), &cfg))
	cfg.RecordNonHits = false
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	settings.values[SettingKeyContentModerationConfig] = string(raw)
	input := exemptionInput(false)
	first, err := svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, first.Allowed)
	again, err := svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, again.Allowed)
	require.Equal(t, 1, *calls)
	categories := map[string]ContentModerationCategorySetting{"jailbreak": {Enabled: true}}
	_, err = svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{CategorySettings: &categories})
	require.NoError(t, err)
	blocked, err := svc.Check(context.Background(), input)
	require.NoError(t, err)
	require.True(t, blocked.Blocked)
	require.Equal(t, 2, *calls)
}

func TestUpstreamV0227ProviderEndpointInvalidatesCleanCache(t *testing.T) {
	cfg := defaultContentModerationConfig()
	cfg.APIKeys = []string{"offline-fixture"}
	cfg.APIKeyBaseURLs = map[string]string{"offline-fixture": "https://one.example.invalid"}
	before := computeModerationEvalDigest(cfg)
	svc := &ContentModerationService{}
	svc.storeCleanInputCache("fixture-input", before)
	require.True(t, svc.lookupCleanInputCache("fixture-input", before))
	cfg.APIKeyBaseURLs["offline-fixture"] = "https://two.example.invalid"
	require.False(t, svc.lookupCleanInputCache("fixture-input", computeModerationEvalDigest(cfg)))
}
