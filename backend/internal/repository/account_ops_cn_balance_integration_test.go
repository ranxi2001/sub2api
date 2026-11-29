//go:build integration

package repository_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type cnThresholdFixtureHTTP struct {
	status int
	calls  int
}

func (u *cnThresholdFixtureHTTP) Do(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	body := `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"99"}]}`
	if r.URL.Hostname() == "api.moonshot.cn" {
		body = `{"code":0,"data":{"available_balance":0}}`
	}
	return &http.Response{StatusCode: u.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (u *cnThresholdFixtureHTTP) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

// Exercise the real CN writer, JSONB merge, compact account-ops query and public
// DTO together. The upstream is an in-process fake; no provider requests occur.
func TestAccountOpsCNBalancePersistenceAndCompactQuery(t *testing.T) {
	ctx := context.Background()
	db, client := repository.UpstreamChannelsTestDatabase(t)
	accounts := repository.NewAccountRepository(client, db, nil)
	reader := accounts.(interface {
		ListAccountOpsSnapshots(context.Context, []int64) ([]service.Account, error)
	})
	upstream := &cnThresholdFixtureHTTP{status: 200}
	cfg := &config.Config{}
	cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes = 3
	probe := service.NewCNProviderBalanceService(accounts, nil, upstream, cfg)
	settings := repository.NewSettingRepository(client)
	events := repository.NewAccountOpsRepository(db)
	ops := service.NewAccountOpsService(settings, events, nil)
	ops.SetNotificationDependencies(accounts, nil, false, "UTC")
	ids := []int64{}
	for _, platform := range []string{"deepseek", "kimi"} {
		base := service.DefaultDeepseekBaseURL
		if platform == "kimi" {
			base = service.DefaultKimiPayGBaseURL
		}
		a, err := client.Account.Create().SetName("CN threshold " + platform).SetPlatform(platform).SetType("apikey").SetCredentials(map[string]any{"api_key": "fixture-only", "account_mode": "payg", "base_url": base}).Save(ctx)
		require.NoError(t, err)
		ids = append(ids, a.ID)
		result, err := probe.QueryBalance(ctx, a.ID)
		require.NoError(t, err)
		require.True(t, result.Success)
		require.True(t, result.Persisted)
	}
	rows, err := reader.ListAccountOpsSnapshots(ctx, ids)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, a := range rows {
		require.Contains(t, a.Extra, a.Platform+"_balance_observation")
		require.Empty(t, a.Groups)
		require.Nil(t, a.Proxy)
	}
	find := func(id int64) service.AccountOpsBalanceAccount {
		t.Helper()
		items, err := ops.ThresholdAccounts(ctx)
		require.NoError(t, err)
		for _, item := range items {
			if item.AccountID == id {
				return item
			}
		}
		t.Fatalf("missing threshold account %d", id)
		return service.AccountOpsBalanceAccount{}
	}
	checkProbeFlag := func(id int64) {
		t.Helper()
		for _, enabled := range []bool{true, false} {
			require.NoError(t, accounts.UpdateExtra(ctx, id, map[string]any{service.UpstreamBillingProbeEnabledExtraKey: enabled}))
			require.Equal(t, enabled, find(id).ProbeEnabled)
		}
	}
	for _, id := range ids {
		item := find(id)
		require.Equal(t, "ok", item.BalanceStatus)
		require.Equal(t, "CNY", item.Unit)
		require.NotNil(t, item.ReceivedAt)
		require.Zero(t, *item.Balance)
	}
	require.Equal(t, 2, upstream.calls, "read APIs never probe providers")
	checkProbeFlag(ids[0])
	// The real assessor and durable outbox must carry CNY and the original
	// observation time, including a zero against an explicit zero threshold.
	rules := service.AccountOpsConfig{Enabled: true, Recipient: "fixture@example.test", CooldownMinutes: 60}
	for _, id := range ids {
		rules.BalanceThresholds = append(rules.BalanceThresholds, service.AccountOpsBalanceRule{AccountID: id, Enabled: true, Threshold: 0, Unit: "CNY"})
	}
	require.NoError(t, ops.SaveConfig(ctx, rules))
	for i := range rows {
		require.NoError(t, ops.ObserveThresholdForTesting(ctx, &rows[i], "balance_threshold", time.Now()))
	}
	event, err := events.Claim(ctx)
	require.NoError(t, err)
	require.NotNil(t, event)
	require.NotNil(t, event.Details)
	require.Equal(t, "CNY", event.Details.Unit)
	require.Zero(t, *event.Details.Balance)
	require.Zero(t, *event.Details.Threshold)
	require.Equal(t, *find(event.AccountID).ReceivedAt, *event.Details.ObservedAt)
	require.Equal(t, 2, upstream.calls, "assessment must only consume persisted snapshots")
	// Capture the expiry in storage, then increase current cadence. An old
	// observation remains stale and retains the explicit historical zero.
	a, err := accounts.GetByID(ctx, ids[0])
	require.NoError(t, err)
	o := a.Extra["deepseek_balance_observation"].(map[string]any)
	o["observed_at"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	o["fresh_until"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	require.NoError(t, accounts.UpdateExtra(ctx, a.ID, map[string]any{"deepseek_balance_observation": o}))
	cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes = 120
	item := find(a.ID)
	require.Equal(t, "stale", item.BalanceStatus)
	require.Nil(t, item.Balance)
	require.NotNil(t, item.LastKnownBalance)
	require.Zero(t, *item.LastKnownBalance)
	checkProbeFlag(ids[0])
	upstream.status = 503
	_, err = probe.QueryBalance(ctx, ids[1])
	require.NoError(t, err)
	item = find(ids[1])
	require.Equal(t, "failed", item.BalanceStatus)
	require.Nil(t, item.Balance)
	checkProbeFlag(ids[1])
	a, err = accounts.GetByID(ctx, ids[1])
	require.NoError(t, err)
	require.Equal(t, 0.0, a.Extra["kimi_balance"], "failed query must retain legacy display history")
	require.Equal(t, 3, upstream.calls)
}
