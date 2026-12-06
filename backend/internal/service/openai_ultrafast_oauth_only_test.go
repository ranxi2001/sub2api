package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestGroupUltrafastOAuthOnlyHTTPAndWebSocket(t *testing.T) {
	for _, tc := range []struct {
		name, accountType, model, forced                string
		oauthOnly, forceUltra, forceFast, fastOAuthOnly bool
	}{
		{"oauth", AccountTypeOAuth, "gpt-6.1-sol", "ultrafast", true, true, false, false},
		{"api key follows client", AccountTypeAPIKey, "gpt-6.1-sol", "", true, true, false, false},
		{"setup token follows client", AccountTypeSetupToken, "gpt-6.1-sol", "", true, true, false, false},
		{"legacy api key still forced", AccountTypeAPIKey, "gpt-6.1-sol", "ultrafast", false, true, false, false},
		{"legacy setup token still forced", AccountTypeSetupToken, "gpt-6.1-sol", "ultrafast", false, true, false, false},
		{"api key fast fallback", AccountTypeAPIKey, "gpt-6.1-sol", "priority", true, true, true, false},
		{"scope alone does not enable ultra", AccountTypeOAuth, "gpt-6.1-sol", "", true, false, false, false},
		{"unsupported model", AccountTypeOAuth, "gpt-5.6-sol", "", true, true, false, false},
		{"oauth still needs 6.2 entitlement", AccountTypeOAuth, "gpt-6.2-astra", "", true, true, false, false},
		{"fast oauth", AccountTypeOAuth, "gpt-6.1-sol", "priority", false, false, true, true},
		{"fast api key follows client", AccountTypeAPIKey, "gpt-6.1-sol", "", false, false, true, true},
		{"fast setup follows client", AccountTypeSetupToken, "gpt-6.1-sol", "", false, false, true, true},
		{"legacy fast API key", AccountTypeAPIKey, "gpt-6.1-sol", "priority", false, false, true, false},
		{"both OAuth-only API key follows client", AccountTypeAPIKey, "gpt-6.1-sol", "", true, true, true, true},
		{"OAuth-only fast does not restrict ultra", AccountTypeAPIKey, "gpt-6.1-sol", "ultrafast", false, true, true, true},
		{"both OAuth-only OAuth still prefers ultra", AccountTypeOAuth, "gpt-6.1-sol", "ultrafast", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, platform := range []string{PlatformOpenAI, PlatformComposite} {
				group := &Group{ID: 7, Platform: platform, Status: StatusActive, Hydrated: true,
					ForceOpenAIUltrafast: tc.forceUltra, ForceOpenAIUltrafastOAuthOnly: tc.oauthOnly, ForceOpenAIFast: tc.forceFast, ForceOpenAIFastOAuthOnly: tc.fastOAuthOnly}
				ctx := context.WithValue(context.Background(), ctxkey.Group, group)
				account := &Account{Platform: PlatformOpenAI, Type: tc.accountType}
				svc := newOpenAIGatewayServiceWithSettings(t, DefaultOpenAIFastPolicySettings())
				for _, clientTier := range []string{"", "flex", "ultrafast"} {
					body := []byte(`{"type":"response.create","input":[]}`)
					var err error
					body, err = sjson.SetBytes(body, "model", tc.model)
					require.NoError(t, err)
					if clientTier != "" {
						body, err = sjson.SetBytes(body, "service_tier", clientTier)
						require.NoError(t, err)
					}
					want := clientTier
					if tc.forced != "" {
						want = tc.forced
					}
					httpBody, err := svc.applyOpenAIFastPolicyToBody(ctx, account, tc.model, body)
					require.NoError(t, err)
					require.Equal(t, want, gjson.GetBytes(httpBody, "service_tier").String())
					wsBody, blocked, err := svc.applyOpenAIFastPolicyToWSResponseCreate(ctx, account, tc.model, body)
					require.NoError(t, err)
					require.Nil(t, blocked)
					require.Equal(t, want, gjson.GetBytes(wsBody, "service_tier").String())
				}
			}
		})
	}
}

func TestGroupUltrafastOAuthOnlyHonorsGlobalPolicy(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID: 7, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		ForceOpenAIUltrafast: true, ForceOpenAIUltrafastOAuthOnly: true,
	})
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	body := []byte(`{"type":"response.create","model":"gpt-6.1-sol","input":[]}`)
	for _, action := range []string{BetaPolicyActionFilter, BetaPolicyActionBlock} {
		t.Run(action, func(t *testing.T) {
			svc := newOpenAIGatewayServiceWithSettings(t, &OpenAIFastPolicySettings{Rules: []OpenAIFastPolicyRule{{
				ServiceTier: OpenAIFastTierUltrafast, Action: action, Scope: BetaPolicyScopeAll,
			}}})
			httpBody, err := svc.applyOpenAIFastPolicyToBody(ctx, account, "gpt-6.1-sol", body)
			wsBody, blocked, wsErr := svc.applyOpenAIFastPolicyToWSResponseCreate(ctx, account, "gpt-6.1-sol", body)
			require.NoError(t, wsErr)
			if action == BetaPolicyActionBlock {
				var tierErr *OpenAIFastBlockedError
				require.ErrorAs(t, err, &tierErr)
				require.NotNil(t, blocked)
			} else {
				require.NoError(t, err)
				require.Nil(t, blocked)
				require.False(t, gjson.GetBytes(httpBody, "service_tier").Exists())
				require.False(t, gjson.GetBytes(wsBody, "service_tier").Exists())
			}
		})
	}
}
