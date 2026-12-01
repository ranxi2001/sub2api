//go:build integration

package repository_test

import (
	"context"
	"encoding/json"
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

// This transport and every symbol used below also exist at the pre1098 base.
// Both complete production trees run this exact file, without compatibility
// production shims or candidate observation helpers in the historical tree.
type issue1093ThresholdHTTP struct{ calls int }

func (u *issue1093ThresholdHTTP) Do(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	body := `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"99"}]}`
	switch r.URL.Hostname() {
	case "api.deepseek.com":
	case "api.moonshot.cn":
		body = `{"code":0,"data":{"available_balance":0}}`
	default:
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (u *issue1093ThresholdHTTP) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

// Keep the real CN writer -> isolated PG JSONB -> compact read -> DTO ->
// assessor -> durable outbox assertions from the original CN integration case.
// Do not require a post1098 observation before the named business assertion:
// its absence in the old writer is part of the historical defect, not setup.
func TestIssue1093CNThresholdHistoricalOracle(t *testing.T) {
	for _, platform := range []string{"deepseek", "kimi"} {
		t.Run(platform, func(t *testing.T) {
			ctx := context.Background()
			db, client := repository.UpstreamChannelsTestDatabase(t)
			accounts := repository.NewAccountRepository(client, db, nil)
			reader := accounts.(interface {
				ListAccountOpsSnapshots(context.Context, []int64) ([]service.Account, error)
			})
			upstream := &issue1093ThresholdHTTP{}
			cfg := &config.Config{}
			cfg.Gateway.CNProviders.BalanceCheckIntervalMinutes = 3
			probe := service.NewCNProviderBalanceService(accounts, nil, upstream, cfg)
			base := service.DefaultDeepseekBaseURL
			if platform == "kimi" {
				base = service.DefaultKimiPayGBaseURL
			}
			a, err := client.Account.Create().SetName("issue1093-" + platform).SetPlatform(platform).SetType("apikey").SetCredentials(map[string]any{"api_key": "fixture-only", "account_mode": "payg", "base_url": base}).Save(ctx)
			require.NoError(t, err)
			result, err := probe.QueryBalance(ctx, a.ID)
			require.NoError(t, err)
			require.True(t, result.Success)
			require.True(t, result.Persisted)
			require.True(t, result.Available)
			require.Equal(t, "CNY", result.Currency)
			require.Zero(t, result.Balance)
			rows, err := reader.ListAccountOpsSnapshots(ctx, []int64{a.ID})
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Empty(t, rows[0].Groups)
			require.Nil(t, rows[0].Proxy)
			before, err := json.Marshal(rows[0].Extra)
			require.NoError(t, err)
			events := repository.NewAccountOpsRepository(db)
			ops := service.NewAccountOpsService(repository.NewSettingRepository(client), events, nil)
			ops.SetNotificationDependencies(accounts, nil, false, "UTC")
			rules := service.AccountOpsConfig{Enabled: true, Recipient: "fixture@example.test", CooldownMinutes: 60,
				BalanceThresholds: []service.AccountOpsBalanceRule{{AccountID: a.ID, Enabled: true, Threshold: 0, Unit: "CNY"}}}
			require.NoError(t, ops.SaveConfig(ctx, rules))
			items, err := ops.ThresholdAccounts(ctx)
			require.NoError(t, err)
			require.Len(t, items, 1)
			item := items[0]
			require.Equal(t, a.ID, item.AccountID)
			require.NoError(t, ops.ObserveThresholdForTesting(ctx, &rows[0], "balance_threshold", time.Now()))
			event, err := events.Claim(ctx)
			require.NoError(t, err)
			balance := "nil"
			if item.Balance != nil && *item.Balance == 0 {
				balance = "0"
			} else if item.Balance != nil {
				balance = "nonzero"
			}
			t.Logf("ISSUE1093_THRESHOLD_OBSERVATION platform=%s status=%s unit=%s balance=%s event=%t calls=%d", platform, item.BalanceStatus, item.Unit, balance, event != nil, upstream.calls)
			if item.BalanceStatus != "ok" || item.Unit != "CNY" || item.Balance == nil || *item.Balance != 0 || event == nil {
				t.Fatal("ISSUE1093_CN_THRESHOLD_MISSING: fresh official CN zero must drive the CNY zero threshold")
			}
			require.Equal(t, a.ID, event.AccountID)
			require.Equal(t, "balance_threshold", event.Kind)
			require.NotNil(t, event.Details)
			require.Equal(t, "CNY", event.Details.Unit)
			require.NotNil(t, event.Details.Balance)
			require.Zero(t, *event.Details.Balance)
			require.NotNil(t, event.Details.Threshold)
			require.Zero(t, *event.Details.Threshold)
			require.NotNil(t, item.ReceivedAt)
			require.NotNil(t, event.Details.ObservedAt)
			require.Equal(t, *item.ReceivedAt, *event.Details.ObservedAt)
			stored, err := accounts.GetByID(ctx, a.ID)
			require.NoError(t, err)
			after, err := json.Marshal(stored.Extra)
			require.NoError(t, err)
			require.Equal(t, string(before), string(after), "threshold reads and assessment must not mutate CN snapshots")
			require.Equal(t, 1, upstream.calls, "threshold reads and assessment must not query a provider")
		})
	}
}
