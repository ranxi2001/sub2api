package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"
)

func initialProxyAccountFixture() *Account {
	id := int64(41)
	return &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
		ProxyID: &id, Proxy: &Proxy{ID: id, Host: "192.0.2.41", Port: 8080, Protocol: "http", Status: StatusActive},
		Credentials: map[string]any{"refresh_token": "synthetic"}, Extra: map[string]any{OAuthInitialProxyRequiredExtraKey: true}}
}

func TestInitialProxyGuardBlocksUnusableRoutes(t *testing.T) {
	for _, condition := range []string{"missing id", "missing proxy", "inactive", "expired", "direct fallback", "backup fallback", "invalid port", "internal relay"} {
		t.Run(condition, func(t *testing.T) {
			a := initialProxyAccountFixture()
			switch condition {
			case "missing id":
				a.ProxyID = nil
				a.Proxy = nil
			case "missing proxy":
				a.Proxy = nil
			case "inactive":
				a.Proxy.Status = StatusDisabled
			case "expired":
				expired := time.Now().Add(-time.Minute)
				a.Proxy.ExpiresAt = &expired
			case "direct fallback":
				a.Proxy.FallbackMode = FallbackModeDirect
			case "backup fallback":
				a.Proxy.FallbackMode = FallbackModeProxy
			case "invalid port":
				a.Proxy.Port = 0
			case "internal relay":
				a.Proxy.Host = "127.0.0.1"
			}
			a.GuardInitialProxy()
			require.ErrorIs(t, a.ValidateInitialProxy(), ErrOAuthInitialProxyUnavailable)
			require.NotNil(t, a.ProxyID)
			require.NotEmpty(t, a.Proxy.URL(), "blocked route must never become direct")
			_, _, err := proxyurl.Parse(a.Proxy.URL())
			require.Error(t, err, "reject before DNS/dial")
		})
	}
}

func TestInitialProxyGuardPreservesLegacyAndSharedProxy(t *testing.T) {
	a := initialProxyAccountFixture()
	shared := a.Proxy
	a.GuardInitialProxy()
	require.NoError(t, a.ValidateInitialProxy())
	require.False(t, shared.RequireValid, "do not attach policy to a shared pointer")
	require.Equal(t, shared.URL(), a.Proxy.URL())
	legacy := &Account{ProxyID: a.ProxyID, Proxy: shared}
	legacy.GuardInitialProxy()
	require.Same(t, shared, legacy.Proxy)
	require.NoError(t, (&Account{}).ValidateInitialProxy())
	expires := time.Now().Add(-time.Second)
	a.Proxy.ExpiresAt = &expires
	_, _, err := proxyurl.Parse(a.Proxy.URL())
	require.Error(t, err, "cached snapshot reevaluates expiry on every URL read")
}

func TestInitialProxyMaintenanceRejectsLookupFailureBeforeOAuth(t *testing.T) {
	a := initialProxyAccountFixture()
	repo := &oauthRequestProxyRepo{proxies: map[int64]*Proxy{}}
	// A nil OAuth client would panic if a failed proxy lookup attempted a refresh.
	s := NewOpenAIOAuthService(repo, nil)
	t.Cleanup(s.Stop)
	_, err := s.RefreshAccountToken(context.Background(), a)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	repo.proxies[*a.ProxyID] = a.Proxy
	raw, err := resolveInitialProxy(context.Background(), a, repo)
	require.NoError(t, err)
	require.Equal(t, a.Proxy.URL(), raw)
	a.Proxy.FallbackMode = FallbackModeDirect
	_, err = s.RefreshAccountToken(context.Background(), a)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
}

func TestInitialProxyDisablesRuntimeDirectFallback(t *testing.T) {
	a := initialProxyAccountFixture()
	s := &OpenAIGatewayService{}
	req, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
	require.NoError(t, err)
	_, err = s.doUpstreamWithProxyFallback(req.Context(), req, a, "")
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable, "must stop before touching transport")
	a.Proxy.FallbackMode = FallbackModeDirect
	_, err = s.doUpstreamWithProxyFallback(req.Context(), req, a, a.Proxy.URL())
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	_, ok := s.resolveRuntimeProxyFallback(req.Context(), a)
	require.False(t, ok)
}

func TestInitialProxyPrivacyFailureDoesNotCreateClient(t *testing.T) {
	a := initialProxyAccountFixture()
	a.Credentials["access_token"] = "synthetic"
	calls := 0
	s := &adminServiceImpl{proxyRepo: &oauthRequestProxyRepo{proxies: map[int64]*Proxy{}}, privacyClientFactory: func(string) (*req.Client, error) { calls++; panic("must not dial") }}
	require.Empty(t, s.EnsureOpenAIPrivacy(context.Background(), a))
	require.Zero(t, calls)
}

func TestInitialProxyOwnsImportedBPSExit(t *testing.T) {
	a := initialProxyAccountFixture()
	a.Extra["openai_excel_bps"] = true
	a.Extra["openai_excel_bps_mihomo"] = true
	a.Extra["openai_prism_browser"] = true
	a.Extra[OpenAIProxyModeKey] = OpenAIProxyModeRequest
	a.Extra[OpenAIProxyIDsKey] = []int64{99}
	require.False(t, a.OpenAIRequestProxyEnabled())
	require.False(t, a.IsExcelBPSMihomoEnabled())
	require.False(t, accountHasPrismBrowser(a))
}

func TestInitialProxyPublicEgressRejectsBeforeDependencies(t *testing.T) {
	a := initialProxyAccountFixture()
	a.Proxy = nil
	ctx := context.Background()
	// Nil dependencies and Gin contexts must never be reached when the mandatory
	// proxy is missing. This covers inference, catalog and automatic quality entry.
	calls := map[string]func() error{
		"openai": func() error { _, err := (&OpenAIGatewayService{}).Forward(ctx, nil, a, nil); return err },
		"claude": func() error { _, err := (&GatewayService{}).Forward(ctx, nil, a, nil); return err },
		"gemini": func() error { _, err := (&GeminiMessagesCompatService{}).Forward(ctx, nil, a, nil); return err },
		"gemini native": func() error {
			_, err := (&GeminiMessagesCompatService{}).ForwardNative(ctx, nil, a, "model", "generateContent", false, nil)
			return err
		},
		"antigravity":   func() error { _, err := (&AntigravityGatewayService{}).Forward(ctx, nil, a, nil, false); return err },
		"openai models": func() error { _, err := (&OpenAIGatewayService{}).FetchOpenAIModelsList(ctx, a); return err },
		"codex models":  func() error { _, err := (&OpenAIGatewayService{}).FetchCodexModelsManifest(ctx, a, "", ""); return err },
		"gemini models": func() error { _, err := (&GeminiMessagesCompatService{}).ForwardListModels(ctx, a); return err },
		"test models":   func() error { _, err := (&AccountTestService{}).FetchOpenAIAccountModels(ctx, a); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) { require.ErrorIs(t, call(), ErrOAuthInitialProxyUnavailable) })
	}
}

func TestInitialProxyWebsocketRejectsBlockedRoute(t *testing.T) {
	a := initialProxyAccountFixture()
	a.Proxy = nil
	a.GuardInitialProxy()
	conn, _, _, err := newDefaultOpenAIWSClientDialer().Dial(context.Background(), "ws://127.0.0.1:1", nil, a.Proxy.URL())
	require.ErrorContains(t, err, "invalid websocket proxy URL")
	require.Nil(t, conn)
}
