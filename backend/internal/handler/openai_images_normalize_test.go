//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIGatewayHandlerImages_NormalizeResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		png1x1       = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
		imageData    = `"data":[{"b64_json":"` + png1x1 + `"}]`
		balanceError = `"error":{"code":"insufficient_balance","message":"Insufficient credit balance"}`
		success      = `{"created":1710000000,` + imageData + `}`
		refusal      = `{` + balanceError + `}`
	)

	for _, endpoint := range []string{"edits", "generations"} {
		path := "/v1/images/" + endpoint
		for _, tc := range []struct {
			name   string
			status int
			body   string
		}{
			{"empty_data", http.StatusOK, `{"data":[]}`},
			{"empty_data_with_usage", http.StatusOK, `{"data":[],"usage":{"output_tokens":34}}`},
			{"invalid_json", http.StatusOK, `{"data":[`},
			{"invalid_json_after_image", http.StatusCreated, success + " trailing garbage"},
			{"created_not_safe_to_replay", http.StatusCreated, refusal},
			{"balance_message_only", http.StatusOK, `{"error":{"message":"insufficient_balance"}}`},
			{"balance_with_usage", http.StatusOK, `{` + balanceError + `,"usage":{"output_tokens":34}}`},
			{"balance_with_image", http.StatusOK, `{` + balanceError + `,` + imageData + `}`},
		} {
			t.Run(endpoint+"/"+tc.name, func(t *testing.T) {
				// A healthy backup is available, but the original request may already have cost money.
				run := runNormalizedImages(t, path, tc.status, tc.body, success)
				require.Len(t, run.accounts, 1, "ambiguous results must not replay on either account")
				run.requireUnbilledError(t, http.StatusBadGateway, "invalid_image_response")
			})
		}

		t.Run(endpoint+"/safety_refusal", func(t *testing.T) {
			run := runNormalizedImages(t, path, http.StatusOK, `{"error":{"code":"content_policy_violation","message":"private-detail"}}`, success)
			require.Len(t, run.accounts, 1)
			run.requireUnbilledError(t, http.StatusBadRequest, "content_policy_violation")
			require.NotContains(t, run.payload.Raw, "private-detail")
		})

		t.Run(endpoint+"/balance_refusal_then_success", func(t *testing.T) {
			run := runNormalizedImages(t, path, http.StatusOK, refusal, success)
			require.ElementsMatch(t, []int64{1, 2}, run.accounts)
			require.Equal(t, http.StatusOK, run.status, run.payload.Raw)
			require.False(t, run.payload.Get("error").Exists())
			require.Len(t, run.payload.Get("data").Array(), 1)
			require.Equal(t, png1x1, run.payload.Get("data.0.b64_json").String())

			backup := run.accounts[1]
			require.Len(t, run.usage, 1)
			require.Equal(t, backup, run.usage[0].AccountID)
			require.Equal(t, "image-backup", run.usage[0].RequestID)
			require.Equal(t, 1, run.usage[0].ImageCount)
			require.Len(t, run.charges, 1)
			charge := run.charges[0]
			require.Equal(t, backup, charge.AccountID)
			require.Equal(t, 1, charge.ImageCount)
			require.Equal(t, 0.01, charge.BalanceCost)
			require.Equal(t, 0.01, charge.APIKeyQuotaCost)
		})

		t.Run(endpoint+"/balance_refusals_exhausted", func(t *testing.T) {
			run := runNormalizedImages(t, path, http.StatusOK, refusal, refusal)
			require.ElementsMatch(t, []int64{1, 2}, run.accounts)
			run.requireUnbilledError(t, http.StatusPaymentRequired, "insufficient_balance")
		})
	}
}

type normalizedImagesRun struct {
	status   int
	payload  gjson.Result
	accounts []int64
	usage    []service.UsageLog
	charges  []*service.UsageBillingCommand
}

func (r normalizedImagesRun) requireUnbilledError(t *testing.T, status int, code string) {
	t.Helper()
	require.Equal(t, status, r.status, r.payload.Raw)
	require.Equal(t, code, r.payload.Get("error.code").String())
	require.NotEmpty(t, r.payload.Get("error.type").String())
	require.NotEmpty(t, r.payload.Get("error.message").String())
	require.False(t, r.payload.Get("data").Exists())
	require.False(t, r.payload.Get("usage").Exists())
	require.Empty(t, r.usage, "no usage, even at zero cost")
	require.Empty(t, r.charges, "no balance or quota debit")
}

func runNormalizedImages(t *testing.T, path string, firstStatus int, firstBody, backupBody string) normalizedImagesRun {
	t.Helper()
	// Assign responses by account, without assuming a particular scheduler order.
	var primary int64
	upstream := &poolCapacityTransport{reply: func(req *http.Request, id int64) *http.Response {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, path, req.URL.Path)
		require.Equal(t, fmt.Sprintf("Bearer fixture-%d", id), req.Header.Get("Authorization"))
		checkNormalizedImageRequest(t, req)
		if primary == 0 {
			primary = id
		}
		status, body, requestID := firstStatus, firstBody, "image-primary"
		if id != primary {
			status, body, requestID = http.StatusOK, backupBody, "image-backup"
		}
		resp := poolCapacityResponse(status, "application/json", body, "")
		resp.Header.Set("X-Request-Id", requestID)
		return resp
	}}
	usage := &readable409UsageRepo{}
	billing := &compatStreamUsageBillingRepo{}
	router := newNormalizedImagesRouter(t, upstream, usage, billing)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, nativeImageRequest(t, path, false))

	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.True(t, gjson.ValidBytes(rec.Body.Bytes()), rec.Body.String())
	return normalizedImagesRun{
		status: rec.Code, payload: gjson.ParseBytes(rec.Body.Bytes()),
		accounts: upstream.hits, usage: usage.snapshot(), charges: billing.commands,
	}
}

func checkNormalizedImageRequest(t *testing.T, req *http.Request) {
	t.Helper()
	if req.URL.Path == "/v1/images/edits" {
		part, _, err := req.FormFile("image")
		require.NoError(t, err)
		defer func() { _ = part.Close() }()
		data, err := io.ReadAll(part)
		require.NoError(t, err)
		require.Equal(t, "fixture-image", string(data))
		require.Equal(t, "gpt-image-1", req.FormValue("model"))
		require.Equal(t, "edit fixture", req.FormValue("prompt"))
		return
	}
	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, "gpt-image-1", gjson.GetBytes(body, "model").String())
	require.Equal(t, "fixture", gjson.GetBytes(body, "prompt").String())
}

func newNormalizedImagesRouter(t *testing.T, upstream service.HTTPUpstream, usage service.UsageLogRepository, billing service.UsageBillingRepository) *gin.Engine {
	t.Helper()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Runtime.Role = config.RuntimeRoleGateway
	cfg.Gateway.MaxAccountSwitches = 1
	price := 0.01
	group := &service.Group{
		ID: 31, Platform: service.PlatformOpenAI, AllowImageGeneration: true,
		RateMultiplier: 1, ImagePrice1K: &price, ImagePrice2K: &price,
	}
	user := &service.User{ID: 10, Status: service.StatusActive, Balance: 100}
	key := &service.APIKey{ID: 20, UserID: user.ID, User: user, GroupID: &group.ID, Group: group, Quota: 100}
	// This repository also supports the image-specific cooldown on balance refusal.
	accounts := &poolCapacityRepo{}
	for id := 1; id <= 2; id++ {
		accounts.accounts = append(accounts.accounts, service.Account{
			ID: int64(id), Priority: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{group.ID},
			Credentials: map[string]any{"api_key": fmt.Sprintf("fixture-%d", id), "base_url": "https://fixture.example/v1"},
			Extra:       map[string]any{"images_normalize_response": true},
		})
	}
	users := imageSettlementUserRepo{user: user}
	cache := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	gateway := service.NewOpenAIGatewayService(accounts, nil, usage, billing, users, nil, nil, nil, cfg,
		nil, nil, service.NewBillingService(cfg, nil), nil, cache, upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	// No worker pool: mandatory recording completes before ServeHTTP returns.
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), cache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
	})
	router.POST("/v1/images/edits", h.Images)
	router.POST("/v1/images/generations", h.Images)
	return router
}

// A successful upstream delivery is not billable if a local settlement
// buffer fails. Exercise the same spool limit without allocating 64 MiB.
func TestNormalizeImagesBillingSpoolFailure(t *testing.T) {
	const png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	writer, err := newImageBillingResponse(c.Writer, false)
	require.NoError(t, err)
	defer writer.close()
	writer.size = int(imageBillingResponseLimit) - 1
	c.Writer = writer
	c.Request = nativeImageRequest(t, "/v1/images/generations", false)
	c.Request.Header.Set("X-Image-Usage", "billing")
	upstream := &imageSettlementUpstream{contentType: "application/json", body: `{"data":[{"b64_json":"` + png1x1 + `"}]}`}
	account := &service.Account{ID: 1, Status: service.StatusActive, Schedulable: true, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture", "base_url": "https://fixture.example/v1"},
		Extra:       map[string]any{service.AccountExtraImagesNormalizeResponse: true}}
	accounts := &poolCapacityRepo{}
	accounts.accounts = []service.Account{*account}
	cfg := &config.Config{}
	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, nil, cfg,
		nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	request := &service.OpenAIImagesRequest{Endpoint: "/v1/images/generations", ContentType: "application/json", Model: "gpt-image-1", N: 1}
	result, err := gateway.ForwardImages(c.Request.Context(), c, account, []byte(`{"model":"gpt-image-1","prompt":"fixture"}`), request, "")
	var issue *service.OpenAIImagesUpstreamError
	require.ErrorAs(t, err, &issue)
	require.Nil(t, result)
	require.Error(t, writer.failure)
	writer.writeErrorResponse(issue.StatusCode, issue.ErrorType, issue.Code, issue.Message)
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
}

func TestNormalizeImagesBillingInvalidResult(t *testing.T) {
	billing := &imageSettlementHTTPRepo{}
	upstream := &imageSettlementUpstream{contentType: "application/json", body: `{"data":[]}`}
	router := newNormalizedImagesRouter(t, upstream, &readable409UsageRepo{}, billing)
	req := nativeImageRequest(t, "/v1/images/generations", false)
	req.Header.Set("X-Image-Usage", "billing")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
	require.Equal(t, "invalid_image_response", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
	require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
	require.Zero(t, billing.staged)
	require.Zero(t, billing.settlement)
	require.Equal(t, 1, upstream.calls)
}
