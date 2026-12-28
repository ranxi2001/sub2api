//go:build integration

package repository

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Only the upstream is synthetic. Requests pass through the production forwarder,
// usage extraction, pricing and settlement with real PostgreSQL repositories.
// This transport has no network fallback, including for unexpected URLs.
type deepseekBillingFixtureUpstream struct {
	t                         *testing.T
	endpoint, contentType     string
	request, reply, replyType string
	calls                     int
}

func (u *deepseekBillingFixtureUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.t.Helper()
	u.calls++
	require.Equal(u.t, "deepseek-tools.invalid", req.URL.Host)
	require.Equal(u.t, "/v1/tools/"+u.endpoint, req.URL.Path)
	require.Equal(u.t, http.MethodPost, req.Method)
	require.Equal(u.t, u.contentType, req.Header.Get("Content-Type"))
	require.Equal(u.t, "Bearer synthetic-not-a-provider-key", req.Header.Get("Authorization"))
	body, err := io.ReadAll(req.Body)
	require.NoError(u.t, err)
	require.Equal(u.t, u.request, string(body))
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", u.replyType)
	rec.WriteHeader(http.StatusOK)
	_, err = io.WriteString(rec, u.reply)
	require.NoError(u.t, err)
	return rec.Result(), nil
}

func (u *deepseekBillingFixtureUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

// Refs #1109. A successful service-level chain, not a registered-route or full
// issue acceptance test. In particular, the OCR ten-page estimate is supplied
// explicitly here; selection of that default by the handler is covered elsewhere.
func TestDeepseekToolsPersistedBilling(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	rdb := testRedis(t)
	users := NewUserRepository(client, db)
	keys := NewAPIKeyRepository(client, db)
	groups := NewGroupRepository(client, db)
	accounts := NewAccountRepository(client, db, nil)
	cache := NewBillingCache(rdb)
	cfg := &config.Config{}
	cfg.Runtime.Role = config.RuntimeRoleGateway
	cfg.Default.RateMultiplier = 9 // deliberately distinct from both group rates
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
	keyService := service.NewAPIKeyService(keys, users, groups, nil, nil, nil, cfg)
	billingCache := service.NewBillingCacheService(cache, users, nil, keys, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	prices := service.NewBillingService(cfg, nil)
	resolver := service.NewModelPricingResolver(nil, prices)

	const multipartType = "multipart/form-data; boundary=synthetic"
	const multipartBody = "--synthetic\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fixture.bin\"\r\n\r\nsynthetic bytes\r\n--synthetic--\r\n"
	// Independent expected rates retain the published billing units: per 1000
	// calls/pages, per hour, and per 10000 weighted characters. No calculator
	// under test supplies these expectations.
	for _, multiplier := range []float64{0.5, 2.5} {
		for _, tc := range []struct {
			endpoint, contentType, request, replyType, reply string
			units                                            int
			total                                            float64
		}{
			{"search", "application/json", `{"query":"synthetic"}`, "application/json", `{"results":[{"title":"synthetic result"}]}`, 1, 0.75 / 1000},
			{"fetch", "application/json", `{"url":"https://example.invalid/fixture"}`, "application/json", `{"content":"synthetic content"}`, 1, 0.75 / 1000},
			// No page_count: streamed OCR must count nonempty pages even when
			// their text exceeds 128 bytes; the unrelated usage hint is ignored.
			{"ocr", multipartType, multipartBody, "application/json", `{"object":"ocr.result","pages":[{"text":"` + strings.Repeat("synthetic text ", 32) + `"},{"text":"second"},{"text":"third"}],"usage":{"pages":99}}`, 3, 3 * 0.225 / 1000},
			{"asr", multipartType, multipartBody, "application/json", `{"text":"synthetic speech","duration_ms":3200}`, 4, 4 * 0.116 / 3600},
			// Han characters count twice: 2*2 + space + five Latin letters.
			{"tts", "application/json", `{"text":"你好 world"}`, "audio/wav", string(bytes.Repeat([]byte{1, 2, 3, 255}, 512)), 10, 10 * 0.45 / 10000},
		} {
			t.Run(fmt.Sprintf("%s/group_%g", tc.endpoint, multiplier), func(t *testing.T) {
				user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.invalid", Balance: 100})
				group := mustCreateGroup(t, client, &service.Group{Name: "synthetic-tools-" + uuid.NewString(), Platform: service.PlatformDeepseek, RateMultiplier: multiplier})
				key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-synthetic-" + uuid.NewString(), Quota: 100})
				account := mustCreateAccount(t, client, &service.Account{
					Name: "synthetic-tools-" + uuid.NewString(), Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey,
					Credentials: map[string]any{"api_key": "synthetic-not-a-provider-key", "base_url": "https://deepseek-tools.invalid/v1"},
				})
				require.NoError(t, accounts.BindGroups(ctx, account.ID, []int64{group.ID}))
				// Reload the persisted group and key instead of attaching an
				// invented auth snapshot with an unpersisted multiplier.
				var err error
				account, err = accounts.GetByID(ctx, account.ID)
				require.NoError(t, err)
				require.Equal(t, []int64{group.ID}, account.GroupIDs)
				group, err = groups.GetByID(ctx, group.ID)
				require.NoError(t, err)
				require.Equal(t, multiplier, group.RateMultiplier)
				key, err = keys.GetByID(ctx, key.ID)
				require.NoError(t, err)
				require.NotNil(t, key.Group)
				require.NotNil(t, key.User)
				require.Equal(t, multiplier, key.Group.RateMultiplier)
				upstream := &deepseekBillingFixtureUpstream{t: t, endpoint: tc.endpoint, contentType: tc.contentType, request: tc.request, reply: tc.reply, replyType: tc.replyType}
				gateway := service.NewOpenAIGatewayService(
					accounts, nil, NewUsageLogRepository(client, db), NewUsageBillingRepository(client, db), users, nil, nil, nil,
					cfg, nil, nil, prices, nil, billingCache, upstream, service.NewDeferredService(accounts, nil, time.Hour),
					nil, nil, resolver, nil, nil, nil, nil,
				)
				t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
				t.Cleanup(gateway.CloseOpenAIWSPool)
				require.True(t, gateway.DurableUsageBillingEnabled())

				var reservation *service.InflightReservation
				var billingDone func()
				if tc.endpoint == "ocr" {
					require.NoError(t, cache.SetUserBalance(ctx, user.ID, user.Balance))
					require.NoError(t, billingCache.CheckBillingEligibility(ctx, key.User, key, group, nil, service.PlatformDeepseek))
					estimate, priced := gateway.EstimateInflightReservation(ctx, key, service.InflightEstimateRequest{DeepseekTool: &service.DeepseekToolsUsage{Endpoint: "ocr", Units: 10}})
					require.True(t, priced)
					require.InDelta(t, 10*0.225/1000*multiplier, estimate, 1e-12)
					reservation, err = billingCache.ReserveInflight(ctx, key.User, group, nil, estimate)
					require.NoError(t, err)
					require.NotNil(t, reservation, "Redis reservation must not silently fail open")
					t.Cleanup(reservation.Release)
					require.InDelta(t, estimate, reservation.Amount(), 1e-12)
					zkey, hkey := billingInflightKeys(user.ID)
					heldCount, err := rdb.ZCard(ctx, zkey).Result()
					require.NoError(t, err)
					require.EqualValues(t, 1, heldCount)
					holds, err := rdb.HGetAll(ctx, hkey).Result()
					require.NoError(t, err)
					require.Len(t, holds, 1)
					for _, amount := range holds {
						held, err := strconv.ParseFloat(amount, 64)
						require.NoError(t, err)
						require.InDelta(t, estimate, held, 1e-12)
					}
					billingDone = reservation.Acquire()
					t.Cleanup(billingDone)
				}

				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/tools/"+tc.endpoint, strings.NewReader(tc.request))
				c.Request.Header.Set("Content-Type", tc.contentType)
				prepared, err := gateway.PrepareDeepseekToolsRequest(ctx, c, user.ID, tc.endpoint, []byte(tc.request), tc.contentType)
				require.NoError(t, err)
				result, err := gateway.ForwardDeepseekTools(prepared.SchedulingContext(ctx, key), c, account, prepared)
				require.NoError(t, err)
				require.Equal(t, 1, upstream.calls)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, tc.replyType, rec.Header().Get("Content-Type"))
				require.Equal(t, tc.reply, rec.Body.String())
				require.Equal(t, service.DeepseekToolsUsage{Endpoint: tc.endpoint, Units: tc.units}, result.Usage)

				if reservation != nil {
					reservation.HandlerDone()
					zkey, _ := billingInflightKeys(user.ID)
					heldCount, err := rdb.ZCard(ctx, zkey).Result()
					require.NoError(t, err)
					require.EqualValues(t, 1, heldCount, "handler return must retain the billing task's hold")
				}
				requestID := "synthetic-tools:" + uuid.NewString()
				input := &service.OpenAIRecordUsageInput{
					Result: &service.OpenAIForwardResult{RequestID: requestID, Model: result.Usage.Model()},
					APIKey: key, User: key.User, Account: account, QuotaPlatform: service.PlatformDeepseek,
					InboundEndpoint: "/v1/tools/" + tc.endpoint, UpstreamEndpoint: "/v1/tools/" + tc.endpoint,
					RequestPayloadHash: service.HashUsageRequestPayload([]byte(tc.request)),
					APIKeyService:      keyService,
				}
				// Replay the same settlement identity, without forwarding again:
				// durable usage and wallet/key debits must remain exactly once.
				for attempt := 0; attempt < 2; attempt++ {
					require.NoError(t, gateway.RecordDeepseekToolUsage(ctx, input, result.Usage))
				}
				var storedModel, mode, platform string
				var storedUser, storedKey, storedAccount, storedGroup int64
				var total, actual, rate float64
				require.NoError(t, db.QueryRowContext(ctx, `SELECT user_id,api_key_id,account_id,group_id,model,billing_mode,platform,total_cost,actual_cost,rate_multiplier
					FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`, requestID, key.ID).Scan(&storedUser, &storedKey, &storedAccount, &storedGroup, &storedModel, &mode, &platform, &total, &actual, &rate))
				require.Equal(t, []int64{user.ID, key.ID, account.ID, group.ID}, []int64{storedUser, storedKey, storedAccount, storedGroup})
				require.Equal(t, result.Usage.Model(), storedModel)
				require.Equal(t, string(service.BillingModePerRequest), mode)
				require.Equal(t, service.PlatformDeepseek, platform)
				require.Equal(t, multiplier, rate)
				require.InDelta(t, tc.total, total, 1e-8)
				charged := math.Round(tc.total*multiplier*1e8) / 1e8
				require.InDelta(t, charged, actual, 1e-10)
				var balance, quota, canonical string
				require.NoError(t, db.QueryRowContext(ctx, "SELECT balance::text FROM users WHERE id=$1", user.ID).Scan(&balance))
				FlushBillingKeyQuota(t, db)
				require.NoError(t, db.QueryRowContext(ctx, "SELECT quota_used::text FROM api_keys WHERE id=$1", key.ID).Scan(&quota))
				require.NoError(t, db.QueryRowContext(ctx, "SELECT canonical_actual_cost::text FROM usage_billing_quotes WHERE request_id=$1 AND api_key_id=$2", requestID, key.ID).Scan(&canonical))
				require.Equal(t, fmt.Sprintf("%.8f", 100-charged), balance)
				require.Equal(t, fmt.Sprintf("%.8f", charged), quota)
				require.Equal(t, quota, canonical)
				var usageCount, claimCount int
				require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE request_id=$1 AND api_key_id=$2", requestID, key.ID).Scan(&usageCount))
				require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_dedup WHERE request_id=$1 AND api_key_id=$2", requestID, key.ID).Scan(&claimCount))
				require.Equal(t, 1, usageCount)
				require.Equal(t, 1, claimCount)
				if reservation != nil {
					billingDone()
					zkey, hkey := billingInflightKeys(user.ID)
					heldCount, err := rdb.ZCard(ctx, zkey).Result()
					require.NoError(t, err)
					require.Zero(t, heldCount)
					holds, err := rdb.HGetAll(ctx, hkey).Result()
					require.NoError(t, err)
					require.Empty(t, holds)
					cachedBalance, err := cache.GetUserBalance(ctx, user.ID)
					require.NoError(t, err)
					require.InDelta(t, 100-charged, cachedBalance, 1e-10)
				}
			})
		}
	}
}
