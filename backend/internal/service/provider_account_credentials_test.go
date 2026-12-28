package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestProviderAccountCredentialsForEveryPlatform(t *testing.T) {
	const root = "https://relay.example/tenant"
	const key = "fixture-account-credential"
	var covered []string
	for _, tt := range []struct {
		platform  string
		mode      string
		anthropic bool
		responses bool
	}{
		{platform: PlatformAnthropic},
		{platform: PlatformOpenAI},
		{platform: PlatformGemini},
		{platform: PlatformAntigravity},
		{platform: PlatformGrok},
		{platform: PlatformKimi, mode: AccountModePayG, anthropic: true, responses: true},
		{platform: PlatformZhipu, mode: AccountModePayG, anthropic: true},
		{platform: PlatformDeepseek, mode: AccountModePayG, anthropic: true, responses: true},
		{platform: PlatformMiniMax, mode: AccountModePayG, anthropic: true, responses: true},
		{platform: PlatformOpenCodeGo, mode: AccountModeZen, anthropic: true, responses: true},
		{platform: PlatformTypeSafe},
		{platform: PlatformCommandCode, mode: AccountModePayG, anthropic: true, responses: true},
		{platform: PlatformCline, mode: AccountModePayG},
		{platform: PlatformMistral, mode: AccountModePayG},
		{platform: PlatformQwen, mode: AccountModePayG},
		{platform: PlatformMiMo, mode: AccountModePayG},
		{platform: PlatformDoubao, mode: AccountModePayG},
		{platform: PlatformHunyuan, mode: AccountModePayG},
		{platform: PlatformOllamaCloud, mode: AccountModeOllamaLegacy, anthropic: true, responses: true},
	} {
		covered = append(covered, tt.platform)
		t.Run(tt.platform, func(t *testing.T) {
			kind, credentials, err := ProviderAccountCredentials(root, ProviderSiteOther, tt.platform, key)
			require.NoError(t, err)
			require.Equal(t, AccountTypeAPIKey, kind)
			require.Equal(t, key, credentials["api_key"])
			base := root
			if tt.platform == PlatformGrok || tt.mode != "" {
				base += "/v1"
			}
			require.Equal(t, base, credentials["base_url"])
			account := &Account{Platform: tt.platform, Type: kind, Credentials: credentials}
			gotRoot, err := ProviderAccountSiteRoot(account)
			require.NoError(t, err)
			require.Equal(t, root, gotRoot)
			if tt.mode != "" {
				require.Equal(t, tt.mode, credentials["account_mode"])
				require.Equal(t, APIProtocolAdaptive, credentials["api_protocol"])
				expected := map[string]any{APIProtocolChatCompletions: root + "/v1"}
				if tt.anthropic {
					expected[APIProtocolAnthropic] = root
				}
				if tt.responses {
					expected[APIProtocolResponses] = root + "/v1"
				}
				require.Equal(t, expected, credentials["api_base_urls"])
			} else {
				require.NotContains(t, credentials, "account_mode")
				require.NotContains(t, credentials, "api_base_urls")
			}
			switch tt.platform {
			case PlatformOllamaCloud:
				require.ElementsMatch(t, DefaultOllamaCloudModelIDs(), account.GetOllamaCloudOutboundModels())
			case PlatformTypeSafe:
				require.Equal(t, map[string]string{"jev-latest": "jev-latest"}, account.GetModelMapping())
			case PlatformAntigravity:
				require.NotEmpty(t, account.GetModelMapping())
			case PlatformGemini:
				require.Equal(t, APIProtocolGemini, credentials["api_protocol"])
				require.NotContains(t, credentials, "tier_id")
			case PlatformOpenCodeGo, PlatformCommandCode:
				require.NoError(t, NormalizeProtocolRulesCredentials(credentials))
				rules, err := parseProtocolRules(credentials[protocolRulesCredentialKey])
				require.NoError(t, err)
				require.NotEmpty(t, rules)
			}
		})
	}
	require.ElementsMatch(t, domain.ConcretePlatformIDs(), covered)
}

func TestProviderAccountCredentialsPreservesOfficialProfileEndpoints(t *testing.T) {
	for _, tt := range []struct {
		platform string
		mode     string
		address  string
		bases    map[string]any
	}{
		{PlatformDeepseek, AccountModePayG, DefaultDeepseekBaseURL, map[string]any{
			APIProtocolChatCompletions: DefaultDeepseekBaseURL,
			APIProtocolResponses:       DefaultDeepseekBaseURL,
			APIProtocolAnthropic:       DefaultDeepseekAnthropicBaseURL,
		}},
		{PlatformQwen, AccountModePayG, DefaultQwenBaseURL, map[string]any{
			APIProtocolChatCompletions: DefaultQwenBaseURL,
		}},
		{PlatformKimi, AccountModeCoding, DefaultKimiCodingBaseURL, map[string]any{
			APIProtocolChatCompletions: DefaultKimiCodingBaseURL,
			APIProtocolResponses:       DefaultKimiCodingBaseURL,
			APIProtocolAnthropic:       DefaultKimiCodingAnthropicBaseURL,
		}},
		{PlatformOpenCodeGo, AccountModeGo, DefaultOpenCodeGoBaseURL, map[string]any{
			APIProtocolChatCompletions: DefaultOpenCodeGoBaseURL,
			APIProtocolResponses:       DefaultOpenCodeGoBaseURL,
			APIProtocolAnthropic:       DefaultOpenCodeGoAnthropicBaseURL,
		}},
		{PlatformOpenCodeGo, AccountModeZen, DefaultOpenCodeZenBaseURL, map[string]any{
			APIProtocolChatCompletions: DefaultOpenCodeZenBaseURL,
			APIProtocolResponses:       DefaultOpenCodeZenBaseURL,
			APIProtocolAnthropic:       DefaultOpenCodeZenAnthropicBaseURL,
		}},
	} {
		t.Run(tt.platform+"/"+tt.mode, func(t *testing.T) {
			root, err := ProviderSiteRoot(tt.address)
			require.NoError(t, err)
			kind, credentials, err := ProviderAccountCredentials(root, ProviderSiteOther, tt.platform, "fixture-official-credential")
			require.NoError(t, err)
			require.Equal(t, AccountTypeAPIKey, kind)
			require.Equal(t, tt.mode, credentials["account_mode"])
			require.Equal(t, tt.address, credentials["base_url"])
			require.Equal(t, tt.bases, credentials["api_base_urls"])
		})
	}
	_, credentials, err := ProviderAccountCredentials("https://generativelanguage.googleapis.com", ProviderSiteOther, PlatformGemini, "fixture-gemini")
	require.NoError(t, err)
	require.Equal(t, GeminiTierAIStudioFree, credentials["tier_id"])
}

func TestProviderAccountCredentialsGateway(t *testing.T) {
	const root = "https://relay.example/tenant"
	for _, tt := range []struct{ site, kind string }{{ProviderSiteSub2API, "sub2api"}, {ProviderSiteNewAPI, "new_api"}} {
		t.Run(tt.site, func(t *testing.T) {
			kind, credentials, err := ProviderAccountCredentials(root, tt.site, PlatformGateway, "fixture-key")
			require.NoError(t, err)
			require.Equal(t, AccountTypeGateway, kind)
			require.Equal(t, map[string]any{"base_url": root, "api_key": "fixture-key", "upstream_kind": tt.kind, "model_mapping": map[string]any{}}, credentials)
		})
	}
	_, _, err := ProviderAccountCredentials(root, ProviderSiteOther, PlatformGateway, "fixture-key")
	require.ErrorIs(t, err, ErrGatewayAccountIdentity)
	_, _, err = ProviderAccountCredentials(root, ProviderSiteOther, PlatformComposite, "fixture-key")
	require.ErrorIs(t, err, ErrMatureProviderValidation)
}
