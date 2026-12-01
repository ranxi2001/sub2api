//go:build integration

package repository_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The same endpoints as the component, real services/repositories and JSONB,
// with only the provider transport replaced. No scheduler or mail worker runs.
func TestAccountOpsCNRefreshHandlerPersistence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, platform := range []string{service.PlatformDeepseek, service.PlatformKimi} {
		t.Run(platform, func(t *testing.T) {
			ctx := context.Background()
			db, client := repository.UpstreamChannelsTestDatabase(t)
			accounts := repository.NewAccountRepository(client, db, nil)
			base := service.DefaultDeepseekBaseURL
			if platform == service.PlatformKimi {
				base = service.DefaultKimiPayGBaseURL
			}
			entity, err := client.Account.Create().SetName("CN refresh fixture").SetPlatform(platform).SetType("apikey").
				SetCredentials(map[string]any{"api_key": "fixture-only", "account_mode": "payg", "base_url": base}).
				SetExtra(map[string]any{service.UpstreamBillingProbeEnabledExtraKey: false}).Save(ctx)
			require.NoError(t, err)
			upstream := &cnThresholdFixtureHTTP{status: 200}
			probe := service.NewUpstreamBillingProbeService(accounts, nil, nil)
			probe.SetCNBalanceService(service.NewCNProviderBalanceService(accounts, nil, upstream, nil))
			ops := service.NewAccountOpsService(repository.NewSettingRepository(client), repository.NewAccountOpsRepository(db), nil)
			ops.SetNotificationDependencies(accounts, nil, false, "UTC")
			h := adminhandler.NewAccountHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			h.SetUpstreamBillingProbeService(probe)
			r := gin.New()
			r.POST("/accounts/:id/balance/refresh", h.RefreshAccountOpsBalance)
			r.PUT("/accounts/:id/upstream-billing-probe", h.SetUpstreamBillingProbeEnabled)
			r.GET("/threshold-accounts", adminhandler.NewAccountOpsHandler(ops, nil).ThresholdAccounts)
			path := "/accounts/" + strconv.FormatInt(entity.ID, 10)
			request := func(method, target, body string) *httptest.ResponseRecorder {
				t.Helper()
				w := httptest.NewRecorder()
				req := httptest.NewRequest(method, target, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				r.ServeHTTP(w, req)
				require.Equal(t, 200, w.Code, w.Body.String())
				require.NotContains(t, w.Body.String(), "fixture-only")
				return w
			}
			read := func() service.AccountOpsBalanceAccount {
				t.Helper()
				before := upstream.calls
				w := request("GET", "/threshold-accounts", "")
				var result struct {
					Data struct {
						Items []service.AccountOpsBalanceAccount `json:"items"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, before, upstream.calls, "reading never refreshes providers")
				for _, item := range result.Data.Items {
					if item.AccountID == entity.ID {
						return item
					}
				}
				t.Fatal("threshold account missing")
				return service.AccountOpsBalanceAccount{}
			}
			initial := read()
			require.Nil(t, initial.Balance)
			require.False(t, initial.ProbeEnabled)
			require.Zero(t, upstream.calls)
			request("PUT", path+"/upstream-billing-probe", `{"enabled":true}`)
			require.Zero(t, upstream.calls, "enable preserves its standalone toggle semantics")
			// Draft/browser credentials cannot redirect the saved-account collector.
			w := request("POST", path+"/balance/refresh", `{"base_url":"https://untrusted.invalid","api_key":"ignored"}`)
			require.Contains(t, w.Body.String(), `"balance_status":"ok"`)
			item := read()
			require.True(t, item.ProbeEnabled)
			require.Equal(t, "CNY", item.Unit)
			require.NotNil(t, item.Balance)
			require.Zero(t, *item.Balance)
			require.Equal(t, 1, upstream.calls)
			staleEditor, err := accounts.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			upstream.status = 503
			w = request("POST", path+"/balance/refresh", "")
			require.Contains(t, w.Body.String(), `"balance_status":"failed"`)
			require.Equal(t, "failed", read().BalanceStatus)
			staleEditor.Name = "renamed from an older editor"
			require.NoError(t, accounts.Update(ctx, staleEditor))
			require.Equal(t, "failed", read().BalanceStatus, "ordinary save must retain the newer failed observation")
			require.Nil(t, read().Balance)
			require.True(t, read().ProbeEnabled, "successful enable survives a failed refresh")
			upstream.status = 200
			request("POST", path+"/balance/refresh", "")
			saved, err := accounts.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			observationKey := platform + "_balance_observation"
			observation := saved.Extra[observationKey].(map[string]any)
			observation["observed_at"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
			observation["fresh_until"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			require.NoError(t, accounts.UpdateExtra(ctx, entity.ID, map[string]any{observationKey: observation}))
			item = read()
			require.Equal(t, "stale", item.BalanceStatus)
			require.Nil(t, item.Balance)
			require.NotNil(t, item.LastKnownBalance)
			require.Zero(t, *item.LastKnownBalance)
			request("POST", path+"/balance/refresh", "")
			// A fresh upstream zero in another currency is still authoritative.
			now, until := time.Now().UTC(), time.Now().UTC().Add(time.Hour)
			billing := &service.UpstreamBillingProbeSnapshot{Status: "ok", Balance: &service.UpstreamBalanceSnapshot{
				Status: "ok", ReceivedAt: &now, FreshUntil: &until, Data: map[string]any{"remaining": 0.0, "unit": "USD"},
			}}
			require.NoError(t, accounts.UpdateExtra(ctx, entity.ID, map[string]any{service.UpstreamBillingProbeExtraKey: billing}))
			request("POST", path+"/balance/refresh", "")
			item = read()
			require.Equal(t, "USD", item.Unit)
			require.NotNil(t, item.Balance)
			require.Zero(t, *item.Balance)
			// Remove the upstream declaration and rotate credentials. The old CN
			// observation remains stored but can no longer establish a balance.
			saved, err = accounts.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			saved.Credentials["api_key"] = "rotated-fixture"
			require.NoError(t, accounts.Update(ctx, saved))
			require.NoError(t, accounts.UpdateExtra(ctx, entity.ID, map[string]any{service.UpstreamBillingProbeExtraKey: nil}))
			item = read()
			require.Nil(t, item.Balance)
			require.Equal(t, "unknown", item.BalanceStatus)
			require.Equal(t, 5, upstream.calls)
		})
	}
}
