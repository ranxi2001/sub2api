package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOAuthAutoConfigRPMDefaultsAndPersistence(t *testing.T) {
	require.Equal(t, 200, DefaultOAuthAutoConfig().BaseRPM)
	repo := &accountOpsSettingsStub{raw: `{"platform":"openai","enabled":false}`}
	cfg, err := GetOAuthAutoConfig(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, 200, cfg.BaseRPM, "legacy templates inherit the initial-configuration default")
	svc := NewAccountOpsService(repo, nil, nil)
	svc.autoGroups = autoConfigGroups{}
	for _, rpm := range []int{0, 1, 75, 200, 10000} {
		cfg.BaseRPM = rpm
		_, err := svc.SaveOAuthAutoConfig(t.Context(), cfg)
		require.NoError(t, err)
		loaded, err := GetOAuthAutoConfig(t.Context(), repo)
		require.NoError(t, err)
		require.Equal(t, rpm, loaded.BaseRPM, "explicit zero must remain disabled")
		cfg = loaded
	}
	for _, raw := range []string{`-1`, `10001`, `1.5`, `"200"`, `null`, `true`} {
		_, err := GetOAuthAutoConfig(t.Context(), &accountOpsSettingsStub{raw: `{"base_rpm":` + raw + `}`})
		require.Error(t, err, raw)
	}
}

func TestOAuthAutoConfigRPMAppliesOnlyToInitialOpenAIOAuth(t *testing.T) {
	for _, tc := range []struct {
		name, configuredPlatform, inputPlatform, kind string
		enabled                                       bool
		rpm, want                                     int
	}{
		{"default", PlatformOpenAI, PlatformOpenAI, AccountTypeOAuth, true, 200, 200},
		{"custom", PlatformOpenAI, PlatformOpenAI, AccountTypeOAuth, true, 75, 75},
		{"disabled limit", PlatformOpenAI, PlatformOpenAI, AccountTypeOAuth, true, 0, 0},
		{"disabled initial configuration", PlatformOpenAI, PlatformOpenAI, AccountTypeOAuth, false, 200, 17},
		{"API key", PlatformOpenAI, PlatformOpenAI, AccountTypeAPIKey, true, 200, 17},
		{"different platform", PlatformOpenAI, PlatformAnthropic, AccountTypeOAuth, true, 200, 17},
		{"Anthropic template", PlatformAnthropic, PlatformAnthropic, AccountTypeOAuth, true, 200, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultOAuthAutoConfig()
			cfg.Enabled, cfg.Platform, cfg.GroupIDs, cfg.BaseRPM = tc.enabled, tc.configuredPlatform, []int64{2}, tc.rpm
			raw, err := json.Marshal(cfg)
			require.NoError(t, err)
			svc := &adminServiceImpl{
				settingService: NewSettingService(&accountOpsSettingsStub{raw: string(raw)}, nil),
				groupRepo:      autoConfigGroups{group: &Group{ID: 2, Platform: tc.configuredPlatform, Status: StatusActive}},
			}
			original := map[string]any{"base_rpm": 17, "keep": "unchanged"}
			input := &CreateAccountInput{Platform: tc.inputPlatform, Type: tc.kind, Extra: original}
			require.NoError(t, svc.ApplyOAuthAutoConfig(t.Context(), input))
			require.Equal(t, tc.want, input.Extra["base_rpm"])
			require.Equal(t, 17, original["base_rpm"], "caller input is not mutated")
			require.Equal(t, "unchanged", input.Extra["keep"])
			if tc.enabled && tc.configuredPlatform == PlatformOpenAI && tc.inputPlatform == PlatformOpenAI && tc.kind == AccountTypeOAuth {
				account := &Account{ID: 1, Platform: input.Platform, Type: input.Type, Extra: input.Extra}
				require.Equal(t, tc.rpm, account.GetBaseRPM())
				gateway := &OpenAIGatewayService{rpmCache: &openAIRPMTestCache{counts: map[int64]int{1: tc.rpm}}}
				allowed, _, err := gateway.TryAcquireOpenAIOAuthRPM(t.Context(), account)
				if tc.rpm == 0 {
					require.True(t, allowed)
					require.NoError(t, err)
				} else {
					require.False(t, allowed)
					require.ErrorIs(t, err, ErrOpenAIRPMExhausted)
				}
			}
		})
	}
}
