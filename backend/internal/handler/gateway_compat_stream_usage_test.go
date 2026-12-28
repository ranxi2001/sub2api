//go:build unit

package handler

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type compatStreamUsageUpstream struct {
	service.HTTPUpstream
	response *http.Response
	calls    int
}

func (u *compatStreamUsageUpstream) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls++
	return u.response, nil
}

type compatStreamUsageBillingRepo struct {
	service.UsageBillingRepository
	mu       sync.Mutex
	commands []*service.UsageBillingCommand
}

func (r *compatStreamUsageBillingRepo) Apply(ctx context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands = append(r.commands, cmd)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

const compatStreamUsagePartialStream = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4.5","usage":{"input_tokens":12,"output_tokens":1}}}` + "\n\n" +
	"event: content_block_start\n" +
	`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
	"event: content_block_delta\n" +
	`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}` + "\n\n"

const compatStreamUsageCompletion = "event: content_block_stop\n" +
	`data: {"type":"content_block_stop","index":0}` + "\n\n" +
	"event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}` + "\n\n" +
	"event: message_stop\n" +
	`data: {"type":"message_stop"}` + "\n\n"

type compatStreamUsageRun struct {
	rec         *httptest.ResponseRecorder
	upstream    *compatStreamUsageUpstream
	usageRepo   *openAIWSUsageHandlerUsageLogRepoStub
	billingRepo *compatStreamUsageBillingRepo
}

// runCompatStreamUsageHandler 经 GatewayHandler 转发一次流式请求；上游写完 upstreamStream 后，
// closeUpstream 为 false 时保持连接不再发送数据。
func runCompatStreamUsageHandler(t *testing.T, endpoint, upstreamStream string, closeUpstream bool) compatStreamUsageRun {
	return runCompatStreamUsageHandlerWithDelivery(t, endpoint, upstreamStream, closeUpstream, nil, "")
}

func runCompatStreamUsageHandlerWithDelivery(t *testing.T, endpoint, upstreamStream string, closeUpstream bool, durable service.UsageBillingRepository, baseURL string, accountExtra ...map[string]any) compatStreamUsageRun {
	t.Helper()
	body := `{"model":"claude-sonnet-4.5","stream":true,"input":"hello"}`
	if endpoint == "messages" {
		body = `{"model":"claude-sonnet-4.5","stream":true,"max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`
	}
	if endpoint == "chat/completions" {
		body = `{"model":"claude-sonnet-4.5","stream":true,"messages":[{"role":"user","content":"hello"}]}`
	}
	return runCompatStreamUsageRequest(t, endpoint, body, upstreamStream, closeUpstream, durable, baseURL, accountExtra...)
}

func runCompatStreamUsageRequest(t *testing.T, endpoint, body, upstreamStream string, closeUpstream bool, durable service.UsageBillingRepository, baseURL string, accountExtra ...map[string]any) compatStreamUsageRun {
	t.Helper()
	cfg := &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	groupID := int64(9300)
	group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1}
	account := &service.Account{
		ID: 9301, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials:   map[string]any{"api_key": "test-key"},
		AccountGroups: []service.AccountGroup{{AccountID: 9301, GroupID: groupID}},
	}
	if len(accountExtra) > 0 {
		account.Extra = accountExtra[0]
	}
	snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
	run := compatStreamUsageRun{
		rec:         httptest.NewRecorder(),
		usageRepo:   &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 2)},
		billingRepo: &compatStreamUsageBillingRepo{},
	}
	billingCache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	go func() {
		_, _ = io.WriteString(pw, upstreamStream)
		if closeUpstream {
			_ = pw.Close()
		}
	}()
	run.upstream = &compatStreamUsageUpstream{response: &http.Response{
		StatusCode: http.StatusOK, Body: pr,
		Header: http.Header{"X-Request-Id": []string{"compat-stream-usage"}},
	}}
	var billing service.UsageBillingRepository = run.billingRepo
	var transport service.HTTPUpstream = run.upstream
	if durable != nil {
		billing = durable
	}
	if baseURL != "" {
		account.Credentials["base_url"] = baseURL
		transport = repository.NewHTTPUpstream(cfg)
	}
	gw := service.NewGatewayService(
		nil, &fakeGroupRepo{group: group}, run.usageRepo, billing, nil, nil, nil, nil, cfg,
		snapshot, nil, service.NewBillingService(cfg, nil), nil, nil, nil, transport,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	h := &GatewayHandler{
		gatewayService: gw, billingCacheService: billingCache, cfg: cfg, maxAccountSwitches: 1,
		concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
	}

	c, _ := gin.CreateTestContext(run.rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	apiKey := &service.APIKey{ID: 9302, UserID: 9303, GroupID: &groupID, Group: group, User: &service.User{ID: 9303, Balance: 100}}
	c.Set(string(middleware.ContextKeyAPIKey), apiKey)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9303})

	if endpoint == "messages" {
		h.Messages(c)
	} else if endpoint == "chat/completions" {
		h.ChatCompletions(c)
	} else {
		h.Responses(c)
	}
	return run
}

// compatStreamUsageMarkers 返回成功收尾与终止错误的标记。
func compatStreamUsageMarkers(endpoint string) (success, failure string) {
	if endpoint == "responses" {
		return "event: response.completed", "event: response.failed"
	}
	return "[DONE]", `data: {"error":`
}

func TestGatewayCompatibilityHandlers_StreamUsageRecordedOnceWithTerminalEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, tc := range []struct {
			name       string
			completion string
			wantOutput int
		}{
			{name: "complete", completion: compatStreamUsageCompletion, wantOutput: 7},
			{name: "idle_before_message_stop", wantOutput: 1},
		} {
			t.Run(endpoint+"/"+tc.name, func(t *testing.T) {
				successMarker, failureMarker := compatStreamUsageMarkers(endpoint)
				wantMarker, denyMarker := successMarker, failureMarker
				if tc.completion == "" {
					wantMarker, denyMarker = failureMarker, successMarker
				}

				run := runCompatStreamUsageHandler(t, endpoint, compatStreamUsagePartialStream+tc.completion, tc.completion != "")

				require.Equal(t, 1, run.upstream.calls)
				out := run.rec.Body.String()
				require.Contains(t, out, "partial")
				require.Contains(t, out, wantMarker)
				require.NotContains(t, out, denyMarker)
				require.Equal(t, 1, strings.Count(out, wantMarker), "exactly one terminal event")
				require.NotContains(t, out, `data: {"type":"error"`, "the handler must not append a fallback frame")
				if tc.completion == "" {
					require.Contains(t, out, "stream_timeout")
				}

				run.billingRepo.mu.Lock()
				defer run.billingRepo.mu.Unlock()
				require.Len(t, run.billingRepo.commands, 1, "usage must be settled exactly once")
				require.Equal(t, 12, run.billingRepo.commands[0].InputTokens)
				require.Equal(t, tc.wantOutput, run.billingRepo.commands[0].OutputTokens)
				require.Len(t, run.usageRepo.created, 1)
			})
		}
	}
}

// cutStreamUpstream answers with stream and then drops the connection.
type cutStreamUpstream struct {
	service.HTTPUpstream
	stream string
	calls  int
}

func (u *cutStreamUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	u.calls++
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(io.MultiReader(strings.NewReader(u.stream), iotest.ErrReader(io.ErrUnexpectedEOF))),
	}, nil
}

func (u *cutStreamUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func TestGatewayMessages_UpstreamCutAfterContentSendsOneErrorEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(9310)
	group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	settings := service.NewSettingService(&staticHandlerSettingRepo{}, cfg)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	for _, tc := range []struct {
		name      string
		account   *service.Account
		stream    string
		wantError string
	}{
		{
			name:      "Anthropic",
			account:   &service.Account{Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}},
			stream:    compatStreamUsagePartialStream,
			wantError: "upstream stream disconnected: unexpected EOF",
		},
		{
			name: "Anthropic passthrough",
			account: &service.Account{
				Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"},
				Extra: map[string]any{"anthropic_passthrough": true},
			},
			stream: compatStreamUsagePartialStream,
		},
		{
			name: "Antigravity",
			account: &service.Account{
				Platform: service.PlatformAntigravity, Type: service.AccountTypeOAuth,
				Credentials: map[string]any{"access_token": "test-token", "project_id": "test-project"},
				Extra:       map[string]any{"mixed_scheduling": true},
			},
			stream:    `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]}}]}}` + "\n\n",
			wantError: "stream_read_error",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			account := tc.account
			account.ID, account.Status, account.Schedulable, account.Concurrency = 9311, service.StatusActive, true, 1
			account.AccountGroups = []service.AccountGroup{{AccountID: account.ID, GroupID: groupID}}
			upstream := &cutStreamUpstream{stream: tc.stream}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
			h := &GatewayHandler{
				gatewayService: service.NewGatewayService(
					nil, &fakeGroupRepo{group: group}, &compositePoolUsageLogRepo{}, nil, nil, nil, nil, nil, cfg,
					snapshot, nil, service.NewBillingService(cfg, nil), nil, nil, nil, upstream,
					service.NewDeferredService(nil, nil, 0), nil, nil, nil, nil, settings, nil, nil, nil, nil, nil, nil,
				),
				antigravityGatewayService: service.NewAntigravityGatewayService(nil, nil, snapshot, service.NewAntigravityTokenProvider(nil, nil, nil), nil, upstream, settings, nil),
				billingCacheService:       billingCache, cfg: cfg, maxAccountSwitches: 1,
				concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
			}
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)))
			router.POST("/v1/messages", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 9312, UserID: 9313, GroupID: &groupID, Group: group, User: &service.User{ID: 9313, Balance: 100}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9313})
				h.Messages(c)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hello"}]}`))
			req = req.WithContext(context.WithValue(req.Context(), ctxkey.Group, group))
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			require.Equal(t, 1, upstream.calls)
			if tc.wantError == "" {
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, tc.stream, rec.Body.String(), "true passthrough must preserve the exact upstream bytes even on disconnect")
				require.Zero(t, OpsErrorLogQueueLength())
				return
			}
			_, failure, found := strings.Cut(rec.Body.String(), "event: error\n")
			require.True(t, found, rec.Body.String())
			require.Contains(t, failure, tc.wantError)
			require.Equal(t, 1, strings.Count(failure, "data:"), "the handler must not append a fallback frame")
			require.Equal(t, "Upstream request failed", (<-opsErrorLogQueue).entry.ErrorMessage)
		})
	}
}

func TestGatewayCompatibilityHandlers_IdleBeforeAnyEventWritesStreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, endpoint := range []string{"chat/completions", "responses"} {
		t.Run(endpoint, func(t *testing.T) {
			successMarker, failureMarker := compatStreamUsageMarkers(endpoint)

			run := runCompatStreamUsageHandler(t, endpoint, "", false)

			require.Equal(t, 1, run.upstream.calls)
			require.Equal(t, http.StatusOK, run.rec.Code)
			require.Equal(t, "text/event-stream", run.rec.Header().Get("Content-Type"))
			out := run.rec.Body.String()
			require.Equal(t, 1, strings.Count(out, failureMarker), "exactly one terminal event")
			require.NotContains(t, out, `data: {"type":"error"`, "the handler must not append a fallback frame")
			require.Contains(t, out, "stream_timeout")
			require.NotContains(t, out, successMarker)

			run.billingRepo.mu.Lock()
			defer run.billingRepo.mu.Unlock()
			require.Empty(t, run.billingRepo.commands, "no usage was observed")
			require.Empty(t, run.usageRepo.created)
		})
	}
}

func TestGatewayCompatibilityHandlers_UpstreamErrorPreservesPartialBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstreamError := "event: error\n" + `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"
	for _, endpoint := range []string{"chat/completions", "responses"} {
		t.Run(endpoint, func(t *testing.T) {
			successMarker, failureMarker := compatStreamUsageMarkers(endpoint)

			run := runCompatStreamUsageHandler(t, endpoint, compatStreamUsagePartialStream+upstreamError, true)

			require.Equal(t, 1, run.upstream.calls)
			out := run.rec.Body.String()
			require.Contains(t, out, "partial")
			require.Equal(t, 1, strings.Count(out, failureMarker), "exactly one terminal event")
			require.NotContains(t, out, `data: {"type":"error"`, "the handler must not append a fallback frame")
			require.Contains(t, out, "Overloaded")
			require.NotContains(t, out, successMarker)

			run.billingRepo.mu.Lock()
			defer run.billingRepo.mu.Unlock()
			require.Len(t, run.billingRepo.commands, 1, "known partial usage must survive the failure")
			require.Greater(t, run.billingRepo.commands[0].BalanceCost, 0.0)
			require.Len(t, run.usageRepo.created, 1)
			usage := <-run.usageRepo.created
			require.Equal(t, 12, usage.InputTokens)
			require.Equal(t, 1, usage.OutputTokens)
		})
	}
}

// Runs the actual handlers and HTTP adapter: a refusal before any output must
// terminate the request, even when a success stream is queued behind it.
func TestGatewayCompatibilityHandlersSafetyRefusalNeverReplays(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, rejection := range []string{
			`{"type":"error","error":{"type":"permission_error","code":"cyber_policy","message":"blocked"}}`,
			`{"type":"error","error":{"type":"invalid_request_error","message":"This request was blocked by safeguard policy."}}`,
		} {
			t.Run(endpoint+"/"+rejection, func(t *testing.T) {
				stream := "event: error\ndata: " + rejection + "\n\n" + compatStreamUsagePartialStream + compatStreamUsageCompletion
				run := runCompatStreamUsageHandler(t, endpoint, stream, true)
				require.Equal(t, 1, run.upstream.calls, "safety rejection must never replay")
				require.NotContains(t, run.rec.Body.String(), "partial", "queued output after refusal must not be forwarded")
				success, failure := compatStreamUsageMarkers(endpoint)
				require.NotContains(t, run.rec.Body.String(), success)
				require.Contains(t, run.rec.Body.String(), failure)
				run.billingRepo.mu.Lock()
				defer run.billingRepo.mu.Unlock()
				require.Empty(t, run.billingRepo.commands, "refusal must not create a successful usage debit")
			})
		}
	}
}
