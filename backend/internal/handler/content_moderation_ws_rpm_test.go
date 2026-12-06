package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The counter has a fixed window so the two requests cannot straddle a minute.
// Scheduling and admission still use the production RPM implementation.
type moderationWSRPMCache struct {
	mu       sync.Mutex
	count    int
	acquires int
	resetAt  time.Time
}

func (r *moderationWSRPMCache) IncrementRPM(context.Context, int64) (int, error) {
	return 0, fmt.Errorf("strict OAuth RPM must use atomic admission")
}

func (r *moderationWSRPMCache) GetRPM(context.Context, int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count, nil
}

func (r *moderationWSRPMCache) GetRPMBatch(ctx context.Context, ids []int64) (map[int64]int, error) {
	count, _ := r.GetRPM(ctx, 0)
	out := make(map[int64]int, len(ids))
	for _, id := range ids {
		out[id] = count
	}
	return out, nil
}

func (r *moderationWSRPMCache) TryAcquireRPM(_ context.Context, _ int64, limit int) (bool, int, time.Time, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acquires++
	if r.count >= limit {
		return false, r.count, r.resetAt, nil
	}
	r.count++
	return true, r.count, r.resetAt, nil
}

func (r *moderationWSRPMCache) snapshot() (count, acquires int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count, r.acquires
}

func TestResponsesWebSocketDeferredModerationPreservesRPM(t *testing.T) {
	for _, excluded := range []bool{false, true} {
		t.Run(fmt.Sprintf("selected_excluded=%t", excluded), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			var generations, audits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				generations.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_moderation_rpm\",\"status\":\"completed\",\"model\":\"gpt-5.1\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
			}))
			defer upstream.Close()
			audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				audits.Add(1)
				_, _ = fmt.Fprint(w, `{"results":[{"flagged":false,"category_scores":{"violence":0.01}}]}`)
			}))
			defer audit.Close()

			const accountID int64 = 9951
			groupID := int64(4301)
			excludedID := accountID + 1
			if excluded {
				excludedID = accountID
			}
			raw, err := json.Marshal(map[string]any{
				"enabled": true, "mode": "pre_block", "all_groups": true, "sample_rate": 100,
				"base_url": audit.URL, "api_keys": []string{"fixture-moderation"},
				"excluded_account_ids": []int64{excludedID}, "blocked_keywords": []string{"risky-secret"},
			})
			require.NoError(t, err)
			settings := &contentModerationHandlerSettingRepo{values: map[string]string{
				service.SettingKeyRiskControlEnabled: "true", service.SettingKeyCyberSessionBlockEnabled: "false",
				service.SettingKeyContentModerationConfig: string(raw),
			}}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Default.RateMultiplier = 1
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.OAuthEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			account := service.Account{
				ID: accountID, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
				Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID},
				Credentials: map[string]any{"access_token": "fixture-access", "chatgpt_account_id": "fixture-account"},
				Extra:       map[string]any{"base_rpm": 1, "codex_fingerprint_mode": "off", "openai_oauth_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge},
			}
			repo := &openAIWSUsageHandlerAccountRepoStub{account: account}
			slots := &helperConcurrencyCacheStub{userSeq: []bool{true, true, true}, accountSeq: []bool{true, true, true}}
			concurrency := service.NewConcurrencyService(slots)
			rpm := &moderationWSRPMCache{resetAt: time.Now().Add(time.Hour)}
			moderation := service.NewContentModerationService(settings, &contentModerationHandlerTestRepo{}, nil, nil, nil, nil, nil, nil, repo)
			defer moderation.Stop()
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 8)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			target, err := url.Parse(upstream.URL)
			require.NoError(t, err)
			transport := issue600LocalHTTPUpstream{HTTPUpstream: testutil.NewRealHTTPUpstream(cfg), route: issue600LocalTransport{target: target}}
			gateway := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, testutil.NewRedisGatewayCache(t), cfg, nil,
				concurrency, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, transport,
				&service.DeferredService{}, nil, nil, nil, nil, nil, service.NewSettingService(settings, nil), nil, service.WithOpenAIRPMCache(rpm))
			defer gateway.CloseOpenAIWSPool()
			h := &OpenAIGatewayHandler{
				cfg: cfg, gatewayService: gateway, billingCacheService: billing, apiKeyService: &service.APIKeyService{},
				concurrencyHelper:        NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second),
				contentModerationService: moderation, securityAuditCoordinator: securityaudit.NewCoordinator(securityaudit.NewLegacyModerationAdapter(moderation), nil),
			}
			key := &service.APIKey{ID: 1851, UserID: 1751, GroupID: &groupID,
				Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI}, User: &service.User{ID: 1751, Status: service.StatusActive}}
			done := make(chan struct{}, 3)
			router := gin.New()
			router.GET("/v1/responses", func(c *gin.Context) {
				defer func() { done <- struct{}{} }()
				c.Set(string(middleware.ContextKeyAPIKey), key)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 1})
				h.ResponsesWebSocket(c)
			})
			server := httptest.NewServer(router)
			defer server.Close()
			request := func(input string, blocked, exhausted bool) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
				require.NoError(t, err)
				defer func() { _ = conn.CloseNow() }()
				require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","input":%q}`, input))))
				_, event, err := conn.Read(ctx)
				if exhausted {
					require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
					require.ErrorContains(t, err, "per-minute request limit")
				} else if blocked {
					require.NoError(t, err)
					require.Equal(t, "error", gjson.GetBytes(event, "type").String())
					require.Equal(t, "content_policy_violation", gjson.GetBytes(event, "error.code").String())
					_, _, err = conn.Read(ctx)
					require.Equal(t, coderws.StatusPolicyViolation, coderws.CloseStatus(err))
				} else {
					require.NoError(t, err)
					require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String(), string(event))
				}
				_ = conn.CloseNow()
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal("WebSocket handler did not release admission")
				}
			}
			assertSlots := func(turns int) {
				t.Helper()
				slots.mu.Lock()
				defer slots.mu.Unlock()
				require.Equal(t, turns, slots.accountAcquireCalls, "account must be selected before deferred moderation")
				require.Equal(t, turns, slots.accountReleaseCalls)
				require.Equal(t, turns, slots.userAcquireCalls)
				require.Equal(t, turns, slots.userReleaseCalls)
				require.Equal(t, turns, slots.apiKeyTrackCalls)
				require.Equal(t, turns, slots.apiKeyReleaseCalls)
			}

			request("risky-secret", !excluded, false)
			assertSlots(1)
			require.Zero(t, audits.Load(), "local keyword rejection and account exclusion both skip upstream moderation")
			if !excluded {
				require.Zero(t, generations.Load(), "a rejected request must never generate or replay")
				count, acquires := rpm.snapshot()
				require.Zero(t, count)
				require.Zero(t, acquires, "local denial must precede RPM reservation")
				require.Empty(t, usage.created, "local rejection must not create a usage/billing record")
				request("safe follow-up", false, false)
				assertSlots(2)
				require.Equal(t, int32(1), audits.Load())
			}
			require.Equal(t, int32(1), generations.Load(), "the remaining RPM admits exactly one normal generation")
			count, acquires := rpm.snapshot()
			require.Equal(t, 1, count)
			require.Equal(t, 1, acquires, "forwarding must claim the existing reservation only once")
			request("over the RPM limit", false, true)
			require.Equal(t, int32(1), generations.Load(), "the strict RPM ceiling remains enforced")
		})
	}
}
