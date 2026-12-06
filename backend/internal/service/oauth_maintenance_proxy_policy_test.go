package service

import (
	"context"
	"errors"
	"testing"

	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"
)

type liveMaintenanceProxyStub struct {
	ProxyRepository
	err      error
	required bool
	url      string
	calls    int
}

func (p *liveMaintenanceProxyStub) ResolveOAuthMaintenanceProxy(context.Context, *Account) (string, bool, error) {
	p.calls++
	return p.url, p.required, p.err
}

type liveMaintenanceAccountStub struct {
	AccountRepository
	account  *Account
	err      error
	required bool
	calls    int
}

func (r *liveMaintenanceAccountStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *liveMaintenanceAccountStub) ResolveOAuthMaintenanceProxy(context.Context, *Account) (string, bool, error) {
	r.calls++
	return "", r.required, r.err
}

func TestLiveMaintenancePolicyStopsLegacyOAuthBeforeRefreshPrivacyAndQuota(t *testing.T) {
	a := &Account{ID: 14, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "synthetic", "refresh_token": "synthetic", "chatgpt_account_id": "fixture"}}
	repo := &liveMaintenanceProxyStub{required: true, err: ErrOAuthInitialProxyUnavailable}
	oauth := NewOpenAIOAuthService(repo, nil)
	t.Cleanup(oauth.Stop)
	_, err := oauth.RefreshAccountToken(t.Context(), a)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	calls := 0
	factory := func(string) (*req.Client, error) { calls++; return nil, errors.New("must not call") }
	admin := &adminServiceImpl{proxyRepo: repo, privacyClientFactory: factory}
	require.Empty(t, admin.EnsureOpenAIPrivacy(t.Context(), a))
	require.Empty(t, admin.ForceOpenAIPrivacy(t.Context(), a))
	refresher := &TokenRefreshService{proxyRepo: repo, privacyClientFactory: factory}
	refresher.ensureOpenAIPrivacy(t.Context(), a)
	quota := &OpenAIQuotaService{accountRepo: &liveMaintenanceAccountStub{account: a}, proxyRepo: repo, privacyClientFactory: factory}
	_, _, _, _, err = quota.prepareUpstreamCall(t.Context(), a.ID)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable, "must stop before token provider")
	require.Zero(t, calls)
	require.GreaterOrEqual(t, repo.calls, 5)
}

func TestLiveMaintenancePolicyStopsUsageProbe(t *testing.T) {
	a := &Account{ID: 14, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "synthetic"}}
	repo := &liveMaintenanceAccountStub{account: a, required: true, err: ErrOAuthInitialProxyUnavailable}
	usage := &AccountUsageService{accountRepo: repo}
	_, err := usage.probeOpenAICodexSnapshot(t.Context(), a)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	require.Equal(t, 1, repo.calls)
}

func TestLiveMaintenancePolicyIgnoresAPIKeyAndOtherPlatforms(t *testing.T) {
	repo := &liveMaintenanceProxyStub{required: true, err: ErrOAuthInitialProxyUnavailable}
	for _, a := range []*Account{nil, {Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, {Platform: PlatformAnthropic, Type: AccountTypeOAuth}} {
		_, required, err := requiredOAuthMaintenanceProxy(t.Context(), a, repo)
		require.NoError(t, err)
		require.False(t, required)
	}
	require.Zero(t, repo.calls)
}
