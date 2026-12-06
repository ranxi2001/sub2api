package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type opsRefreshRepo struct {
	*upstreamBillingProbeAccountRepo
	reject bool
}

func (r *opsRefreshRepo) CNBalanceObservationTime(context.Context) (time.Time, error) {
	return time.Now().UTC(), nil
}
func (r *opsRefreshRepo) UpdateCNBalanceSnapshot(ctx context.Context, a *Account, _ time.Time, updates map[string]any) (bool, error) {
	if r.reject {
		return false, nil
	}
	err := r.UpdateExtra(ctx, a.ID, updates)
	return err == nil, err
}

type opsRefreshHTTP struct {
	cnBalanceResponseUpstream
	urls []string
}

func (u *opsRefreshHTTP) Do(r *http.Request, p string, id int64, n int) (*http.Response, error) {
	u.urls = append(u.urls, r.URL.String())
	return u.cnBalanceResponseUpstream.Do(r, p, id, n)
}
func (u *opsRefreshHTTP) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

func newOpsRefreshFixture(a *Account, upstream *opsRefreshHTTP, cfg *config.Config) (*UpstreamBillingProbeService, *opsRefreshRepo) {
	repo := &opsRefreshRepo{upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{a.ID: a}}}
	transport := NewAccountTestService(repo, nil, nil, nil, nil, upstream, cfg, nil)
	svc := NewUpstreamBillingProbeService(repo, transport, nil)
	svc.SetCNBalanceService(NewCNProviderBalanceService(repo, nil, upstream, cfg))
	return svc, repo
}

func TestAccountOpsRefreshCNUsesSavedIdentityAndPreservesIntent(t *testing.T) {
	for _, platform := range []string{PlatformDeepseek, PlatformKimi} {
		t.Run(platform, func(t *testing.T) {
			a, _ := opsCNFixture(t, time.Now())
			a.Platform = platform
			body := `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"0"},{"currency":"CNY","total_balance":"99"}]}`
			wantURL := "https://api.deepseek.com/user/balance"
			wantUnit := "USD"
			if platform == PlatformKimi {
				a.Credentials["base_url"] = DefaultKimiPayGBaseURL
				body = `{"code":0,"data":{"available_balance":0}}`
				wantURL, wantUnit = "https://api.moonshot.cn/v1/users/me/balance", "CNY"
			}
			a.Extra = map[string]any{UpstreamBillingProbeEnabledExtraKey: false, UpstreamBillingRateSyncEnabledExtraKey: true, UpstreamBillingGroupSyncEnabledExtraKey: true}
			upstream := &opsRefreshHTTP{cnBalanceResponseUpstream: cnBalanceResponseUpstream{statusCode: 200, body: body}}
			svc, repo := newOpsRefreshFixture(a, upstream, &config.Config{})
			out, err := svc.RefreshAccountOpsBalance(context.Background(), a.ID)
			require.NoError(t, err)
			require.Equal(t, "ok", out.BalanceStatus)
			require.Equal(t, []string{wantURL}, upstream.urls)
			saved, err := repo.GetByID(context.Background(), a.ID)
			require.NoError(t, err)
			item := opsBalanceAccount(saved, time.Now())
			require.Equal(t, "ok", item.BalanceStatus)
			require.Equal(t, wantUnit, item.Unit)
			require.NotNil(t, item.Balance)
			require.Zero(t, *item.Balance)
			require.False(t, item.ProbeEnabled, "manual collection must not silently enable anything")
			require.Equal(t, true, saved.Extra[UpstreamBillingRateSyncEnabledExtraKey])
			require.Equal(t, true, saved.Extra[UpstreamBillingGroupSyncEnabledExtraKey])
			require.NotContains(t, saved.Extra, UpstreamBillingProbeExtraKey, "CN collection does not manufacture an upstream billing declaration")
			// Explicit enable is still a separate administrator operation, without a query.
			require.NoError(t, svc.SetAccountEnabled(context.Background(), a.ID, true))
			require.Len(t, upstream.urls, 1)
			require.NoError(t, svc.SetAccountEnabled(context.Background(), a.ID, false))
			saved, err = repo.GetByID(context.Background(), a.ID)
			require.NoError(t, err)
			require.Equal(t, false, saved.Extra[UpstreamBillingRateSyncEnabledExtraKey])
			require.Equal(t, false, saved.Extra[UpstreamBillingGroupSyncEnabledExtraKey])
		})
	}
}

func TestAccountOpsRefreshCNFailureAndRejectedPersistenceAreNotSuccess(t *testing.T) {
	for _, mode := range []string{"missing amount", "unavailable", "HTTP failure", "write rejected", "URL policy"} {
		t.Run(mode, func(t *testing.T) {
			a, o := opsCNFixture(t, time.Now())
			opsSetCNObservation(t, a, o)
			upstream := &opsRefreshHTTP{cnBalanceResponseUpstream: cnBalanceResponseUpstream{statusCode: 200, body: `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0"}]}`}}
			cfg := &config.Config{}
			switch mode {
			case "missing amount":
				upstream.body = `{"is_available":true,"balance_infos":[{"currency":"CNY"}]}`
			case "unavailable":
				upstream.body = `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"0"}]}`
			case "HTTP failure":
				upstream.statusCode = 503
			case "URL policy":
				cfg.Security.URLAllowlist.Enabled = true
				cfg.Security.URLAllowlist.UpstreamHosts = []string{"allowed.invalid"}
			}
			svc, repo := newOpsRefreshFixture(a, upstream, cfg)
			repo.reject = mode == "write rejected"
			out, err := svc.RefreshAccountOpsBalance(context.Background(), a.ID)
			require.NoError(t, err)
			require.Equal(t, "failed", out.BalanceStatus)
			if mode == "URL policy" {
				require.Empty(t, upstream.urls, "do not bypass URL security to make refresh work")
			}
			if !repo.reject {
				saved, err := repo.GetByID(context.Background(), a.ID)
				require.NoError(t, err)
				require.Nil(t, opsBalanceAccount(saved, time.Now()).Balance)
			}
		})
	}
}

func TestAccountOpsRefreshUnsupportedAccountsUseLegacyProbe(t *testing.T) {
	for _, endpoint := range []string{"https://relay.example/v1", "https://api.moonshot.ai/v1", "https://api.moonshot.cn/v1"} {
		t.Run(endpoint, func(t *testing.T) {
			a, _ := opsCNFixture(t, time.Now())
			a.Platform = PlatformKimi
			a.Credentials["base_url"] = endpoint
			if endpoint == "https://api.moonshot.cn/v1" {
				a.Credentials["account_mode"] = AccountModeCoding
			}
			upstream := &opsRefreshHTTP{cnBalanceResponseUpstream: cnBalanceResponseUpstream{statusCode: 404, body: `{}`}}
			svc, repo := newOpsRefreshFixture(a, upstream, &config.Config{})
			_, err := svc.RefreshAccountOpsBalance(context.Background(), a.ID)
			require.NoError(t, err)
			for _, target := range upstream.urls {
				require.NotContains(t, target, "/users/me/balance")
				require.NotContains(t, target, "/user/balance")
			}
			if endpoint == "https://relay.example/v1" {
				require.NotEmpty(t, upstream.urls)
				require.Contains(t, upstream.urls[0], "/sub2api/billing")
			} else {
				require.Empty(t, upstream.urls, "unsupported official domains must not get speculative requests")
			}
			saved, err := repo.GetByID(context.Background(), a.ID)
			require.NoError(t, err)
			require.Contains(t, saved.Extra, UpstreamBillingProbeExtraKey)
			require.NotContains(t, saved.Extra, "kimi_balance_observation")
		})
	}
}

func TestAccountOpsRefreshRejectsOAuthAndMissingCNCollector(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		a, _ := opsCNFixture(t, time.Now())
		a.Type = accountType
		upstream := &opsRefreshHTTP{}
		svc, repo := newOpsRefreshFixture(a, upstream, &config.Config{})
		svc.SetCNBalanceService(nil)
		_, err := svc.RefreshAccountOpsBalance(context.Background(), a.ID)
		if accountType == AccountTypeOAuth {
			require.ErrorIs(t, err, ErrUpstreamBillingProbeAccountInvalid)
		} else {
			require.ErrorIs(t, err, ErrUpstreamBillingProbeUnavailable)
		}
		require.Empty(t, upstream.urls)
		require.Empty(t, repo.updates)
	}
}
