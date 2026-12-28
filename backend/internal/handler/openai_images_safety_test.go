//go:build unit

package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type openAIImagesStaticHTTPUpstream struct {
	service.HTTPUpstream
	status int
	body   string
}

func (u *openAIImagesStaticHTTPUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return &http.Response{
		StatusCode: u.status,
		Header: http.Header{
			"Content-Type": []string{"application/json"},
			"X-Request-Id": []string{"upstream-req-1"},
		},
		Body: io.NopCloser(bytes.NewBufferString(u.body)),
	}, nil
}

func runOpenAIImagesWithUpstream(t *testing.T, status int, upstreamBody string) (*httptest.ResponseRecorder, *contentModerationHandlerTestRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	groupID := int64(8992)
	accountRepo := openAIImagesFailoverAccountRepo{accounts: []service.Account{{
		ID:          1,
		Name:        "image-apikey",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-test"},
	}}}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil,
		&openAIImagesStaticHTTPUpstream{status: status, body: upstreamBody},
		nil, nil, nil, nil, nil, nil, nil, nil,
	)
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	h := NewOpenAIGatewayHandler(
		gatewayService,
		service.NewConcurrencyService(nil),
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil, nil, nil, nil,
		cfg,
	)
	repo := &contentModerationHandlerTestRepo{}
	h.contentModerationService = service.NewContentModerationService(
		&contentModerationHandlerSettingRepo{values: map[string]string{
			service.SettingKeyRiskControlEnabled:      "true",
			service.SettingKeyContentModerationConfig: `{"enabled":false,"mode":"off","all_groups":true}`,
		}},
		repo, nil, nil, nil, nil, nil, nil,
	)

	body := []byte(`{"model":"gpt-image-1","prompt":"draw a forbidden thing","size":"1024x1024"}`)
	ctx := context.WithValue(context.Background(), ctxkey.RequestID, "gateway-req-8992")
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		Name:    "issue-key",
		GroupID: &groupID,
		Group:   &service.Group{ID: groupID, Name: "img-group", AllowImageGeneration: true},
		User:    &service.User{ID: 100, Email: "user@example.com"},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})

	h.Images(c)
	return rec, repo
}

func TestOpenAIGatewayHandlerImages_SafetySystemRejectionRecordedInRiskControl(t *testing.T) {
	const msg = "Your request was rejected by the safety system. If you believe this is an error, contact us at help.openai.com and include the request ID b553d2f5-3906-4f26-aa3a-e3bb7e24396c."
	rec, repo := runOpenAIImagesWithUpstream(t, http.StatusBadRequest, `{"error":{"message":"`+msg+`"}}`)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "safety system")

	require.Eventually(t, func() bool { return len(repo.logSnapshot()) == 1 }, 2*time.Second, 10*time.Millisecond)
	log := repo.logSnapshot()[0]
	require.Equal(t, service.ContentModerationActionImageSafety, log.Action)
	require.Equal(t, service.ContentModerationModeRiskControlLogOnly, log.Mode)
	require.Zero(t, log.ViolationCount)
	require.True(t, log.Flagged)
	require.Equal(t, "gateway-req-8992", log.RequestID, "must join with the ops error log, not the upstream request id")
	require.Contains(t, log.Error, "upstream_request_id=upstream-req-1")
	require.NotNil(t, log.UserID)
	require.Equal(t, int64(100), *log.UserID)
	require.Equal(t, "user@example.com", log.UserEmail)
	require.Equal(t, "issue-key", log.APIKeyName)
	require.Equal(t, "img-group", log.GroupName)
	require.Equal(t, "gpt-image-1", log.Model)
	require.Equal(t, service.PlatformOpenAI, log.Provider)
	require.Equal(t, "draw a forbidden thing", log.InputExcerpt)
	require.Contains(t, log.Error, "safety system")
	require.Contains(t, log.Error, "upstream_status=400")
	require.False(t, log.AutoBanned)
	require.False(t, log.EmailSent)
}

func TestOpenAIGatewayHandlerImages_NonSafety400NotRecorded(t *testing.T) {
	rec, repo := runOpenAIImagesWithUpstream(t, http.StatusBadRequest, `{"error":{"message":"Invalid size","type":"invalid_request_error","param":"size"}}`)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Never(t, func() bool { return len(repo.logSnapshot()) > 0 }, 200*time.Millisecond, 10*time.Millisecond)
}

func TestOpenAIGatewayHandlerImages_StreamSafetyAuditBillingAndSchedule(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
	require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{OpenAIAdvancedSchedulerEnabled: true}))
	t.Cleanup(func() {
		require.NoError(t, settings.UpdateSettings(context.Background(), &service.SystemSettings{}))
	})
	for _, code := range []string{"moderation_blocked", "content_filter", "content_policy_violation", "server_error"} {
		for _, count := range []int{0, 1} {
			if code == "server_error" && count == 0 {
				continue // Only partial provider failure reaches settlement.
			}
			t.Run(fmt.Sprintf("%s/images=%d", code, count), func(t *testing.T) {
				cfg := &config.Config{RunMode: config.RunModeStandard}
				cfg.Runtime.Role = config.RuntimeRoleGateway
				cfg.Gateway.OpenAIScheduler.StickyEscapeEnabled = true
				cfg.Gateway.OpenAIScheduler.StickyEscapeErrorRate = .1
				groupID := int64(31)
				price := .01
				user := &service.User{ID: 10, Balance: 100, Status: service.StatusActive}
				group := &service.Group{
					ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 1, AllowImageGeneration: true,
					ModelPricing: []service.ChannelModelPricing{{
						Models: []string{"gpt-image-2"}, BillingMode: service.BillingModeToken,
						InputPrice: new(float64), OutputPrice: new(float64), ImageMinimumCharge: &price,
					}},
				}
				key := &service.APIKey{ID: 20, UserID: user.ID, User: user, GroupID: &groupID, Group: group, Quota: 100}
				account := service.Account{ID: 30, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID},
					Credentials: map[string]any{"api_key": "fixture", "base_url": "https://fixture.example/v1"}}
				accounts := openAIImagesFailoverAccountRepo{accounts: []service.Account{account}}
				users := imageSettlementUserRepo{user: user}
				billing := &imageSettlementHTTPRepo{}
				body := ""
				if count > 0 {
					body = "data: {\"type\":\"image_generation.completed\",\"b64_json\":\"ZmluYWw=\"}\n\n"
				}
				errType := "image_generation_user_error"
				if code == "server_error" {
					errType = "server_error"
				}
				body += fmt.Sprintf("data: {\"type\":\"error\",\"error\":{\"type\":%q,\"code\":%q,\"message\":\"Rejected\"}}\n\n", errType, code)
				// Providers can repeat the same refusal in a terminal response event.
				body += fmt.Sprintf("data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"type\":%q,\"code\":%q,\"message\":\"Rejected\"}}}\n\n", errType, code)
				upstream := &imageSettlementUpstream{contentType: "text/event-stream", body: body}
				cache := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
				t.Cleanup(cache.Stop)
				pricing := service.NewBillingService(cfg, nil)
				bindings := &retryOwnerBindings{owners: make(map[string]int64)}
				rateLimits := service.NewRateLimitService(accounts, nil, cfg, nil, nil)
				rateLimits.SetSettingService(settings)
				gateway := service.NewOpenAIGatewayService(accounts, nil, nil, billing, users, nil, nil, bindings, cfg,
					nil, nil, pricing, rateLimits, cache, upstream, nil, nil, nil, service.NewModelPricingResolver(nil, pricing), nil, nil, settings, nil)
				h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), cache,
					service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
				audit := &contentModerationHandlerTestRepo{}
				h.contentModerationService = service.NewContentModerationService(
					&contentModerationHandlerSettingRepo{values: map[string]string{
						service.SettingKeyRiskControlEnabled:      "true",
						service.SettingKeyContentModerationConfig: `{"enabled":false,"mode":"off","all_groups":true}`,
					}}, audit, nil, nil, nil, nil, nil, nil,
				)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				ctx := context.WithValue(context.Background(), ctxkey.RequestID, "gateway-image-safety")
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations",
					strings.NewReader(`{"model":"gpt-image-2","prompt":"fixture","stream":true}`)).WithContext(ctx)
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.Header.Set("X-Image-Usage", "billing")
				c.Set(string(middleware2.ContextKeyAPIKey), key)
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: user.ID})

				h.Images(c)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, 1, upstream.calls, "a terminal refusal must not retry")
				require.Equal(t, count, billing.staged)
				require.Equal(t, count, billing.settlement)
				require.Equal(t, count, billing.event.Usage.ImageCount)
				require.Equal(t, price*float64(count), billing.event.Command.BalanceCost)
				require.Equal(t, price*float64(count), billing.event.Command.APIKeyQuotaCost)
				payloads := imageBillingSSEPayloads(t, rec.Body.String())
				wantPayloads := 1 // The no-image path emits one canonical refusal.
				if count > 0 {
					wantPayloads = 3 // Preserve the image and both upstream errors.
				}
				require.Len(t, payloads, wantPayloads)
				require.Equal(t, code, payloads[count].Get("error.code").String())
				if count > 0 {
					require.Equal(t, price, payloads[0].Get("billing.actual_cost").Float())
					require.Equal(t, "ZmluYWw=", payloads[0].Get("b64_json").String())
					require.Equal(t, user.ID, billing.event.Usage.UserID)
					require.Equal(t, key.ID, billing.event.Usage.APIKeyID)
					require.Equal(t, account.ID, billing.event.Usage.AccountID)
					require.Equal(t, &groupID, billing.event.Usage.GroupID)
				}
				for _, payload := range payloads[count:] {
					require.False(t, payload.Get("billing").Exists())
					require.False(t, payload.Get("usage").Exists())
				}

				if code == "server_error" {
					require.Never(t, func() bool { return len(audit.logSnapshot()) > 0 }, 100*time.Millisecond, 10*time.Millisecond)
				} else {
					require.Eventually(t, func() bool { return len(audit.logSnapshot()) > 0 }, 2*time.Second, 10*time.Millisecond)
					require.Len(t, audit.logSnapshot(), 1)
					log := audit.logSnapshot()[0]
					require.Equal(t, service.ContentModerationActionImageSafety, log.Action)
					require.Equal(t, service.ContentModerationModeRiskControlLogOnly, log.Mode)
					require.Equal(t, "gateway-image-safety", log.RequestID)
					require.Equal(t, &user.ID, log.UserID)
					require.Equal(t, &key.ID, log.APIKeyID)
					require.Equal(t, &groupID, log.GroupID)
					require.Equal(t, "gpt-image-2", log.Model)
					require.Equal(t, "fixture", log.InputExcerpt)
					require.Contains(t, log.Error, code)
					require.Contains(t, log.Error, "upstream_status=400")
					require.Contains(t, log.Error, "upstream_request_id=image-settlement-http")
					require.True(t, log.Flagged)
					require.False(t, log.AutoBanned)
					require.False(t, log.EmailSent)
					require.Never(t, func() bool { return len(audit.logSnapshot()) != 1 }, 100*time.Millisecond, 10*time.Millisecond)
				}
				metrics := gateway.SnapshotOpenAIAccountSchedulerMetrics()
				require.Equal(t, 1, metrics.RuntimeStatsAccountCount, "the actual handler must report an account sample")
				require.Zero(t, metrics.AccountSwitchTotal)
				// A failed sample has EWMA .2, above the .1 escape threshold.
				// Observe the real scheduler's next sticky decision to distinguish
				// successful account reporting from merely omitting feedback.
				require.NoError(t, bindings.SetSessionAccountID(ctx, groupID, "openai:safety-policy-check", account.ID, time.Minute))
				selection, decision, err := gateway.SelectAccountWithSchedulerForImages(ctx, &groupID, "safety-policy-check", "gpt-image-2", nil, service.OpenAIImagesCapabilityNative)
				if selection != nil && selection.ReleaseFunc != nil {
					defer selection.ReleaseFunc()
				}
				if code == "server_error" {
					require.False(t, decision.StickySessionHit, "a partial provider failure must still penalize the account")
				} else {
					require.NoError(t, err)
					require.True(t, decision.StickySessionHit, "request-scoped safety refusal must preserve account health")
				}
			})
		}
	}
}
