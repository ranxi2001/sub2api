//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type deepseekTestTransport struct {
	service.HTTPUpstream
	accounts []int64
	respond  func(*http.Request, int64) (*http.Response, error)
}

func (u *deepseekTestTransport) Do(r *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.accounts = append(u.accounts, accountID)
	return u.respond(r, accountID)
}

func deepseekTestReply(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, ContentLength: -1, Body: io.NopCloser(body),
		Header: http.Header{"X-Request-Id": {"test-upstream"}, "Retry-After": {"10"}}}
}

type deepseekPolicyRepo struct {
	openAIWSFailoverHandlerAccountRepoStub
	disabled []int64
}

func (r *deepseekPolicyRepo) UpdateExtra(context.Context, int64, map[string]any) error { return nil }

func (r *deepseekPolicyRepo) SetError(_ context.Context, id int64, _ string) error {
	r.disabled = append(r.disabled, id)
	return nil
}

func (r *deepseekPolicyRepo) SetTempUnschedulable(_ context.Context, id int64, _ time.Time, _ string) error {
	r.disabled = append(r.disabled, id)
	return nil
}

type deepseekProxyFileCache struct {
	stickyWritebackCache
	service.DeepseekFileStore
}

func (*deepseekProxyFileCache) ReserveDeepseekFileUpload(context.Context, int64, int64, int, int64) (string, error) {
	return "fixture-upload", nil
}
func (*deepseekProxyFileCache) ReleaseDeepseekFileUpload(context.Context, int64, string) error {
	return nil
}
func (*deepseekProxyFileCache) CommitDeepseekFileUpload(context.Context, int64, service.DeepseekFile, string) error {
	return nil
}

func (*deepseekProxyFileCache) LookupDeepseekFiles(context.Context, int64, []string) (map[string]service.DeepseekFile, error) {
	return map[string]service.DeepseekFile{"owned": {AccountID: 1, Origin: service.DefaultDeepseekBaseURL}}, nil
}

func newDeepseekProxyHandler(t *testing.T, n int, up *deepseekTestTransport, slots *service.ConcurrencyService) (*OpenAIGatewayHandler, *deepseekPolicyRepo, *compatStreamUsageBillingRepo) {
	t.Helper()
	return newDeepseekBillingHandler(t, n, up, slots, &cachedBillingUsageRepo{}, nil)
}

func newDeepseekBillingHandler(t *testing.T, n int, up *deepseekTestTransport, slots *service.ConcurrencyService, logs *cachedBillingUsageRepo, quotas service.UserPlatformQuotaRepository) (*OpenAIGatewayHandler, *deepseekPolicyRepo, *compatStreamUsageBillingRepo) {
	t.Helper()
	cfg := &config.Config{}
	repo := &deepseekPolicyRepo{}
	for i := range n {
		repo.accounts = append(repo.accounts, service.Account{ID: int64(i + 1), GroupIDs: []int64{163}, Platform: service.PlatformDeepseek,
			Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Priority: i + 1, Concurrency: 1,
			Credentials: map[string]any{"api_key": "test"}})
	}
	billing := service.NewBillingCacheService(nil, &cachedBillingUserRepo{balance: 5}, nil, nil, nil, nil, cfg, quotas)
	t.Cleanup(billing.Stop)
	commands := &compatStreamUsageBillingRepo{}
	rateLimit := service.NewRateLimitService(repo, nil, cfg, nil, nil)
	gateway := service.NewOpenAIGatewayService(repo, nil, logs, commands, nil, nil, nil, &deepseekProxyFileCache{}, cfg, nil, slots,
		service.NewBillingService(cfg, nil), rateLimit, billing, up, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, quotas)
	if slots == nil {
		slots = service.NewConcurrencyService(nil)
	}
	return &OpenAIGatewayHandler{gatewayService: gateway, billingCacheService: billing, apiKeyService: &service.APIKeyService{}, maxAccountSwitches: 3,
		concurrencyHelper: NewConcurrencyHelper(slots, SSEPingFormatNone, 0), cfg: cfg}, repo, commands
}

func requireDeepseekError(t *testing.T, w *httptest.ResponseRecorder, status int, anthropic bool) {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	require.True(t, json.Valid(w.Body.Bytes()), "expected exactly one JSON document, got %q", w.Body.String())
	require.NotEmpty(t, gjson.GetBytes(w.Body.Bytes(), "error.message").String())
	require.Equal(t, anthropic, gjson.GetBytes(w.Body.Bytes(), "type").String() == "error")
}

func TestDeepseekToolsHTTPFailover(t *testing.T) {
	for _, status := range []int{401, 402, 403, 408, 429, 500, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			up := &deepseekTestTransport{respond: func(_ *http.Request, id int64) (*http.Response, error) {
				if id == 1 {
					return deepseekTestReply(status, strings.NewReader(`{"error":{"message":"rejected"}}`)), nil
				}
				return deepseekTestReply(200, strings.NewReader(`{"results":[{"title":"found"}]}`)), nil
			}}
			h, repo, commands := newDeepseekProxyHandler(t, 2, up, nil)
			c, w := fileOwnerTestContext("POST", "/v1/tools/search", `{"query":"q"}`, service.PlatformDeepseek, "", 7)
			key, _ := middleware.GetAPIKeyFromContext(c)
			key.Group.RateMultiplier = 1
			h.DeepseekTools(c, "search")
			require.Equal(t, []int64{1, 2}, up.accounts)
			require.Equal(t, 200, w.Code)
			require.JSONEq(t, `{"results":[{"title":"found"}]}`, w.Body.String())
			require.Len(t, commands.commands, 1)
			require.InDelta(t, .00075, commands.commands[0].BalanceCost, 1e-12)
			switch status {
			case 401, 402, 403:
				require.Contains(t, repo.disabled, int64(1))
			case 429:
				require.Contains(t, repo.rateLimitedIDs, int64(1))
			}
			events := c.MustGet(service.OpsUpstreamErrorsKey).([]*service.OpsUpstreamErrorEvent)
			require.Len(t, events, 1)
			require.Equal(t, status, events[0].UpstreamStatusCode)
			require.Equal(t, "test-upstream", events[0].UpstreamRequestID)
			require.Equal(t, "failover", events[0].Kind)
		})
	}
}

func TestDeepseekToolsRequestRefusals(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		status   int
	}{
		{"search", 400}, {"fetch", 403}, {"fetch", 404}, {"ocr", 413},
		{"asr", 400}, {"tts", 422}, {"files_get/owned", 404},
	} {
		t.Run(tc.endpoint+"/"+strconv.Itoa(tc.status), func(t *testing.T) {
			up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
				return deepseekTestReply(tc.status, strings.NewReader(`{"error":{"message":"rejected https://example.test/?key=private"}}`)), nil
			}}
			h, repo, commands := newDeepseekProxyHandler(t, 2, up, nil)
			c, w := fileOwnerTestContext("POST", "/v1/tools/"+tc.endpoint, `{"query":"q"}`, service.PlatformDeepseek, "", 7)
			if tc.endpoint == "tts" {
				// Account error-code preferences must not mask a request-level refusal.
				repo.accounts[0].Credentials["custom_error_codes_enabled"] = true
				repo.accounts[0].Credentials["custom_error_codes"] = []any{float64(500)}
			}
			if tc.endpoint == "files_get/owned" {
				c, w = fileOwnerTestContext("GET", "/v1/files/owned", "", service.PlatformDeepseek, "", 7)
			}
			h.DeepseekTools(c, tc.endpoint)
			requireDeepseekError(t, w, tc.status, false)
			require.Equal(t, "rejected https://example.test/?key=***", gjson.GetBytes(w.Body.Bytes(), "error.message").String())
			require.Equal(t, []int64{1}, up.accounts)
			require.Empty(t, repo.disabled)
			require.Empty(t, repo.rateLimitedIDs)
			require.Empty(t, commands.commands)
			events := c.MustGet(service.OpsUpstreamErrorsKey).([]*service.OpsUpstreamErrorEvent)
			require.Len(t, events, 1)
			require.Equal(t, "http_error", events[0].Kind)
		})
	}
}

func TestDeepseekToolsExhaustedClientStatus(t *testing.T) {
	for _, tc := range []struct {
		status        int
		body, message string
	}{
		{408, `{"error":{"message":"upload timed out https://example.test/?key=private"}}`, "upload timed out https://example.test/?key=***"},
		{408, "internal diagnostics", http.StatusText(408)},
		{429, `{"error":{"message":"upload quota reached"}}`, "upload quota reached"},
	} {
		up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
			return deepseekTestReply(tc.status, strings.NewReader(tc.body)), nil
		}}
		h, _, _ := newDeepseekProxyHandler(t, 2, up, nil)
		c, w := fileOwnerTestContext("POST", "/v1/tools/ocr", "upload", service.PlatformDeepseek, "", 7)
		h.DeepseekTools(c, "ocr")
		requireDeepseekError(t, w, tc.status, false)
		require.Equal(t, []int64{1, 2}, up.accounts)
		require.Equal(t, tc.message, gjson.GetBytes(w.Body.Bytes(), "error.message").String())
		require.Equal(t, "10", w.Header().Get("Retry-After"))
	}
}

func TestDeepseekToolsSingleErrorResponse(t *testing.T) {
	for _, tc := range []struct {
		name             string
		accounts, status int
	}{
		{"exhausted", 5, 502}, {"token", 1, 502}, {"URL", 1, 502}, {"body read", 1, 502}, {"upstream 400", 1, 400}, {"invalid file ID", 0, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &deepseekTestTransport{respond: func(_ *http.Request, _ int64) (*http.Response, error) {
				switch tc.name {
				case "exhausted":
					return deepseekTestReply(503, strings.NewReader("private upstream diagnostics")), nil
				case "body read":
					return deepseekTestReply(200, iotest.ErrReader(io.ErrUnexpectedEOF)), nil
				default:
					return deepseekTestReply(400, strings.NewReader(`{"error":{"message":"bad url https://test/?key=secret"}}`)), nil
				}
			}}
			h, repo, _ := newDeepseekProxyHandler(t, tc.accounts, up, nil)
			endpoint := "search"
			switch tc.name {
			case "token":
				delete(repo.accounts[0].Credentials, "api_key")
			case "URL":
				repo.accounts[0].Credentials["base_url"] = "ftp://invalid"
				repo.accounts[0].Extra = map[string]any{"deepseek_tools_mode": "force_supported"}
			case "invalid file ID":
				endpoint = "files_get/bad?id"
			}
			c, w := fileOwnerTestContext("POST", "/v1/tools/search", `{"query":"q"}`, service.PlatformDeepseek, "", 7)

			c.Request.Header.Set("anthropic-beta", "files-api-2025-04-14")
			h.DeepseekTools(c, endpoint)
			requireDeepseekError(t, w, tc.status, tc.name == "invalid file ID")
			require.NotContains(t, w.Body.String(), "private upstream")
			require.NotContains(t, w.Body.String(), "secret")
			if tc.name == "exhausted" {
				require.Len(t, up.accounts, 4)
			}

		})
	}
}

type deepseekAdmissionCache struct {
	deepseekToolsSlotCache
	userIDs      []int64
	userLimits   []int
	userReleased int
	denyUser     bool
	failAccount  int64
}

func (s *deepseekAdmissionCache) AcquireUserSlot(_ context.Context, id int64, limit int, _ string) (bool, error) {
	s.userIDs = append(s.userIDs, id)
	s.userLimits = append(s.userLimits, limit)
	if s.denyUser {
		return false, errors.New("user slot unavailable")
	}
	return true, nil
}
func (s *deepseekAdmissionCache) ReleaseUserSlot(context.Context, int64, string) error {
	s.userReleased++
	return nil
}
func (s *deepseekAdmissionCache) AcquireAccountSlot(ctx context.Context, id int64, limit int, req string) (bool, error) {
	if id == s.failAccount {
		return false, errors.New("slot unavailable")
	}
	return s.deepseekToolsSlotCache.AcquireAccountSlot(ctx, id, limit, req)
}

func TestDeepseekToolsSlotErrorAfterFailover(t *testing.T) {
	cache := &deepseekAdmissionCache{deepseekToolsSlotCache: deepseekToolsSlotCache{held: map[string]struct{}{}}, failAccount: 2}
	up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
		return deepseekTestReply(503, strings.NewReader("{}")), nil
	}}
	h, _, _ := newDeepseekProxyHandler(t, 2, up, service.NewConcurrencyService(cache))
	c, w := fileOwnerTestContext("POST", "/v1/tools/search", `{}`, service.PlatformDeepseek, "", 7)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 3})
	h.DeepseekTools(c, "search")
	requireDeepseekError(t, w, 503, false)
	require.Equal(t, []int64{1}, up.accounts)
	require.Equal(t, []int64{7}, cache.userIDs)
	require.Equal(t, []int{3}, cache.userLimits)
	require.Equal(t, 1, cache.userReleased)
	require.Zero(t, cache.outstanding())

	cache.denyUser = true
	c, w = fileOwnerTestContext("GET", "/v1/files", "", "deepseek", "", 7)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 3})
	c.Request.Header.Set("anthropic-beta", "files-api-2025-04-14")
	h.DeepseekTools(c, "files_list")
	requireDeepseekError(t, w, 503, true)
	require.Equal(t, []int64{1}, up.accounts)
}

func TestDeepseekToolsCommittedResponse(t *testing.T) {
	h, _, _ := newDeepseekProxyHandler(t, 0, nil, nil)
	c, w := fileOwnerTestContext("POST", "/v1/tools/search", "{}", "deepseek", "", 1)
	c.String(200, "already committed")
	h.DeepseekTools(c, "search")
	require.Equal(t, "already committed", w.Body.String())
}

type deepseekVetoSlots struct {
	deepseekToolsSlotCache
	rates map[int64]*float64
}

func (s *deepseekVetoSlots) AcquireAccountSlot(ctx context.Context, id int64, limit int, request string) (bool, error) {
	ok, err := s.deepseekToolsSlotCache.AcquireAccountSlot(ctx, id, limit, request)
	// Simulate a price refresh between selection and the post-slot profit check.
	if ok {
		*s.rates[id] = 2
	}
	return ok, err
}

func TestDeepseekToolsExhaustedSlotVetoes(t *testing.T) {
	slots := &deepseekVetoSlots{deepseekToolsSlotCache: deepseekToolsSlotCache{held: map[string]struct{}{}}, rates: map[int64]*float64{}}
	up := &deepseekTestTransport{}
	h, repo, _ := newDeepseekProxyHandler(t, 5, up, service.NewConcurrencyService(slots))
	for i := range repo.accounts {
		acc := &repo.accounts[i]
		acc.RateMultiplier = new(0.5)
		slots.rates[acc.ID] = acc.RateMultiplier
	}
	c, w := fileOwnerTestContext("POST", "/v1/tools/search", "{}", "deepseek", "", 7)
	key, _ := middleware.GetAPIKeyFromContext(c)
	// Install the shared scheduler gate while keeping the normal DeepSeek
	// handler, candidate accounts, slot cache, and post-acquisition checks.
	gateGroup := &service.Group{ID: *key.GroupID, Hydrated: true, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, ProfitControlEnabled: true}
	ctx, _ := h.gatewayService.WithOpenAIRequestPricingContext(context.WithValue(c.Request.Context(), ctxkey.Group, gateGroup), key.GroupID)
	c.Request = c.Request.WithContext(ctx)
	h.DeepseekTools(c, "search")
	requireDeepseekError(t, w, 503, false)
	require.Equal(t, 4, slots.acquires)
	require.Equal(t, 4, slots.releaseCount())
	require.Empty(t, up.accounts)
}

func TestDeepseekToolsIncompleteTTSBody(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		length     int64
	}{
		{"truncated content length", "audio", 50}, {"empty audio", "", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
				r := deepseekTestReply(200, strings.NewReader(tc.body))
				r.Header.Set("Content-Type", "audio/wav")
				r.ContentLength = tc.length
				return r, nil
			}}
			h, _, commands := newDeepseekProxyHandler(t, 2, up, nil)
			c, w := fileOwnerTestContext("POST", "/v1/tools/tts", `{"text":"test"}`, "deepseek", "", 7)
			require.PanicsWithValue(t, http.ErrAbortHandler, func() { h.DeepseekTools(c, "tts") })
			require.Equal(t, tc.body, w.Body.String())
			require.Empty(t, commands.commands)
			require.Len(t, up.accounts, 1)
		})
	}
}

func TestDeepseekToolsOwnedFileErrors(t *testing.T) {
	for _, beta := range []bool{false, true} {
		for _, status := range []int{200, 400, 429} {
			up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
				if status == 200 {
					return deepseekTestReply(200, iotest.ErrReader(io.ErrUnexpectedEOF)), nil
				}
				return deepseekTestReply(status, strings.NewReader(`{"error":{"message":"test"}}`)), nil
			}}
			h, _, _ := newDeepseekProxyHandler(t, 2, up, nil)
			c, w := fileOwnerTestContext("GET", "/v1/files/owned", "", "deepseek", "", 7)
			if beta {
				c.Request.Header.Set("anthropic-beta", "files-api-2025-04-14")
			}
			h.DeepseekTools(c, "files_get/owned")
			want := status
			if status == 200 {
				want = 502
			}
			requireDeepseekError(t, w, want, beta)
			require.Equal(t, []int64{1}, up.accounts, "file failover must stay on the owner")
			if status == 429 {
				require.Equal(t, "10", w.Header().Get("Retry-After"))
			}
		}
	}
}

func TestDeepseekFileContentHandler(t *testing.T) {
	for _, beta := range []bool{false, true} {
		for _, outcome := range []string{"complete", "truncated", "read error", "not found"} {
			t.Run(strconv.FormatBool(beta)+"/"+outcome, func(t *testing.T) {
				up := &deepseekTestTransport{respond: func(req *http.Request, accountID int64) (*http.Response, error) {
					require.Equal(t, int64(1), accountID)
					require.Equal(t, http.MethodGet, req.Method)
					path := "/v1/files/owned/content"
					if beta {
						path = "/anthropic" + path
						require.Equal(t, "files-api-2025-04-14", req.Header.Get("anthropic-beta"))
					}
					require.Equal(t, path, req.URL.Path)
					require.Empty(t, req.URL.RawQuery)
					require.True(t, service.HTTPUpstreamRedirectsDisabled(req.Context()))
					resp := deepseekTestReply(200, strings.NewReader("file bytes"))
					resp.Header.Set("Content-Type", "application/octet-stream")
					switch outcome {
					case "truncated":
						resp.ContentLength = 100
					case "read error":
						resp.Body = io.NopCloser(io.MultiReader(strings.NewReader("file bytes"), iotest.ErrReader(io.ErrUnexpectedEOF)))
					case "not found":
						resp = deepseekTestReply(404, strings.NewReader(`{"error":{"message":"File not found"}}`))
					}
					return resp, nil
				}}
				slots := &deepseekToolsSlotCache{held: map[string]struct{}{}}
				h, _, commands := newDeepseekProxyHandler(t, 2, up, service.NewConcurrencyService(slots))
				c, w := fileOwnerTestContext("GET", "/v1/files/owned/content?url=https://untrusted.test", "", service.PlatformDeepseek, "", 7)
				if beta {
					c.Request.Header.Set("anthropic-beta", "files-api-2025-04-14")
				}
				forward := func() { h.DeepseekTools(c, "files_content/owned") }
				if outcome == "truncated" || outcome == "read error" {
					require.PanicsWithValue(t, http.ErrAbortHandler, forward)
				} else {
					forward()
				}
				if outcome == "not found" {
					requireDeepseekError(t, w, 404, beta)
				} else {
					require.Equal(t, "file bytes", w.Body.String())
				}
				require.Equal(t, []int64{1}, up.accounts, "content dispatch must remain bound to its owner")
				require.Empty(t, commands.commands, "downloads have no billing units")
				require.Equal(t, 1, slots.releaseCount())
			})
		}
	}
}

func TestDeepseekToolsAuditPrompt(t *testing.T) {
	require.Equal(t, "你好\n原始问题", extractDeepseekToolsPromptText(deepseekPromptFields["search"], []byte(`{"query":" \u4f60\u597d ","ori_question":" 原始问题 ","text":"unused"}`)))
	require.Equal(t, "hello tts", extractDeepseekToolsPromptText(deepseekPromptFields["tts"], []byte(`{"query":"ignored","text":" hello tts "}`)))
	require.Equal(t, "https://example.com", extractDeepseekToolsPromptText(deepseekPromptFields["fetch"], []byte(`{"query":"ignored","url":" https://example.com "}`)))
	require.Empty(t, extractDeepseekToolsPromptText(deepseekPromptFields["tts"], []byte(`{"text":"unterminated"`)))
}

type deepseekDisconnectWriter struct {
	gin.ResponseWriter
	cancel context.CancelFunc
	writes int
}

func (w *deepseekDisconnectWriter) Write([]byte) (int, error) {
	w.writes++
	w.cancel()
	return 0, io.ErrClosedPipe
}

func TestDeepseekToolsStreamSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, first, rest string
		disconnect, truncated       bool
		cost                        float64
	}{
		{"OCR keepalive and pages", "ocr", "\n", `{"pages":[{"text":"first"},{"text":"second"}]}`, false, false, 2 * .225 / 1000},
		{"OCR long recognized text", "ocr", `{"pages":[{"text":"` + strings.Repeat("a", 220), `"}]}`, false, false, .225 / 1000},
		{"OCR text after long whitespace", "ocr", `{"pages":[{"text":"` + strings.Repeat(" ", 220), `x"}]}`, false, false, .225 / 1000},
		{"OCR long blank text", "ocr", `{"pages":[{"text":"` + strings.Repeat(`\t\u2003`, 40), "\u3000" + `"}]}`, false, false, 0},
		{"OCR error in 200", "ocr", "\n", `{"error":{"message":"timeout"},"pages":[{}],"page_count":5}`, false, false, 0},
		{"OCR client disconnect", "ocr", "\n", `{"object":"ocr.result","page_count":3}`, true, false, 3 * .225 / 1000},
		{"TTS client disconnect", "tts", "PCM", "more audio", true, false, 4 * .45 / 10000},
		{"TTS upstream abort", "tts", "PCM", "", false, true, 0},
		{"TTS JSON-looking PCM abort", "tts", "{", "", false, true, 0},
		{"TTS both disconnect", "tts", "PCM", "", true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := fileOwnerTestContext("POST", "/v1/tools/"+tc.endpoint, `{"text":"abcd"}`, "deepseek", "", 7)
			key, _ := middleware.GetAPIKeyFromContext(c)
			key.Group.RateMultiplier = 1
			ctx, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			if tc.disconnect {
				c.Writer = &deepseekDisconnectWriter{ResponseWriter: c.Writer, cancel: cancel}
			}
			slots := &deepseekAdmissionCache{deepseekToolsSlotCache: deepseekToolsSlotCache{held: map[string]struct{}{}}}
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 1})
			var reachedEnd bool
			up := &deepseekTestTransport{respond: func(r *http.Request, _ int64) (*http.Response, error) {
				body := io.MultiReader(deepseekReadFunc(func([]byte) (int, error) {
					if tc.endpoint == "ocr" {
						require.True(t, w.Flushed, "OCR keepalives must not wait for a result")
					}
					return 0, io.EOF
				}), strings.NewReader(tc.first), deepseekReadFunc(func([]byte) (int, error) {
					require.NoError(t, r.Context().Err())
					if tc.disconnect {
						require.ErrorIs(t, ctx.Err(), context.Canceled)
						require.Equal(t, 1, slots.outstanding())
						require.Zero(t, slots.userReleased)
					} else if tc.first != "{" {
						require.Equal(t, tc.first, w.Body.String())
					}
					if tc.truncated {
						return 0, io.ErrUnexpectedEOF
					}
					return 0, io.EOF
				}), strings.NewReader(tc.rest), deepseekReadFunc(func([]byte) (int, error) { reachedEnd = true; return 0, io.EOF }))
				response := deepseekTestReply(200, body)
				if tc.endpoint == "tts" {
					response.Header.Set("Content-Type", "audio/pcm")
				}
				return response, nil
			}}
			h, _, commands := newDeepseekProxyHandler(t, 2, up, service.NewConcurrencyService(slots))
			if tc.truncated {
				require.PanicsWithValue(t, http.ErrAbortHandler, func() { h.DeepseekTools(c, tc.endpoint) })
			} else {
				h.DeepseekTools(c, tc.endpoint)
				require.True(t, reachedEnd)
			}
			require.Len(t, up.accounts, 1)
			require.Zero(t, slots.outstanding())
			require.Equal(t, 1, slots.userReleased)
			if tc.disconnect {
				require.Equal(t, 1, c.Writer.(*deepseekDisconnectWriter).writes)
			} else {
				require.Equal(t, tc.first+tc.rest, w.Body.String())
			}
			if tc.cost == 0 {
				require.Empty(t, commands.commands)
			} else {
				require.Len(t, commands.commands, 1)
				require.InDelta(t, tc.cost, commands.commands[0].BalanceCost, 1e-12)
			}
		})
	}
}

type deepseekReadFunc func([]byte) (int, error)

func (f deepseekReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestDeepseekTTSRejectsNonAudioResults(t *testing.T) {
	for _, tc := range []struct {
		status      int
		media, body string
	}{
		{202, "audio/wav", ""}, {204, "", ""}, {200, "application/json", `{"error":{"message":"synthesis rejected"}}`},
		{200, "audio/wav", ` {"error":{"message":"synthesis rejected"}}`},
	} {
		up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
			r := deepseekTestReply(tc.status, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			return r, nil
		}}
		h, _, commands := newDeepseekProxyHandler(t, 1, up, nil)
		c, w := fileOwnerTestContext("POST", "/v1/tools/tts", `{"text":"hello"}`, "deepseek", "", 7)
		h.DeepseekTools(c, "tts")
		requireDeepseekError(t, w, 502, false)
		require.Empty(t, commands.commands)
		if tc.body != "" {
			require.Contains(t, w.Body.String(), "synthesis rejected")
		}
	}
}

type deepseekWaitingAccountSlot struct {
	deepseekToolsSlotCache
	waiting, resume chan struct{}
}

func (s *deepseekWaitingAccountSlot) AcquireAccountSlot(ctx context.Context, id int64, limit int, request string) (bool, error) {
	close(s.waiting)
	select {
	case <-s.resume:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return s.deepseekToolsSlotCache.AcquireAccountSlot(ctx, id, limit, request)
}
func TestIssue1081DeepseekMembershipChangedDuringSlotWait(t *testing.T) {
	slots := &deepseekWaitingAccountSlot{deepseekToolsSlotCache: deepseekToolsSlotCache{held: map[string]struct{}{}}, waiting: make(chan struct{}), resume: make(chan struct{})}
	up := &deepseekTestTransport{}
	h, repo, commands := newDeepseekProxyHandler(t, 1, up, service.NewConcurrencyService(slots))
	c, w := fileOwnerTestContext("POST", "/v1/tools/search", `{"query":"x"}`, service.PlatformDeepseek, "", 7)
	key, _ := middleware.GetAPIKeyFromContext(c)
	key.GroupIDs = []int64{*key.GroupID, 99}
	h.apiKeyService.SetGroupPolicy(issue1081HandlerPolicy{})
	primary, err := h.apiKeyService.SelectRequestGroup(t.Context(), key, nil, service.DeepseekToolsGroupKind, nil, nil, false)
	require.NoError(t, err)
	require.Equal(t, *key.GroupID, primary.PrimaryOnlyGroupID())
	c.Set(string(middleware.ContextKeyAPIKey), primary)
	c.Request = c.Request.WithContext(service.WithAPIKeyGroupConstraint(c.Request.Context(), primary))
	h.cfg.RunMode = config.RunModeSimple
	done := make(chan struct{})
	go func() { defer close(done); h.DeepseekTools(c, "search") }()
	select {
	case <-slots.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("slot was not requested")
	}
	repo.accounts[0].GroupIDs = []int64{99}
	close(slots.resume)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish")
	}
	_, err = h.gatewayService.RefreshDeepseekToolsAccount(c.Request.Context(), primary.GroupID, 1)
	var denied *service.OpenAITurnAdmissionError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, "group_membership_changed", denied.Reason)
	requireDeepseekError(t, w, 503, false)
	require.Equal(t, "admission_unavailable", gjson.GetBytes(w.Body.Bytes(), "error.type").String())
	require.Empty(t, up.accounts)
	require.Empty(t, repo.disabled)
	require.Empty(t, repo.rateLimitedIDs)
	require.Empty(t, commands.commands)
	require.Equal(t, 1, slots.releaseCount())
	require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
}

func TestDeepseekConfiguredAccountSwitches(t *testing.T) {
	for _, limit := range []int{0, 1, 4} {
		up := &deepseekTestTransport{respond: func(_ *http.Request, id int64) (*http.Response, error) {
			if id == 5 {
				return deepseekTestReply(200, strings.NewReader(`{"results":[]}`)), nil
			}
			return deepseekTestReply(503, strings.NewReader(`{"error":{"message":"busy"}}`)), nil
		}}
		h, _, _ := newDeepseekProxyHandler(t, 5, up, nil)
		h.maxAccountSwitches = limit
		c, w := fileOwnerTestContext("POST", "/v1/tools/search", "{}", service.PlatformDeepseek, "", 7)
		h.DeepseekTools(c, "search")
		require.Len(t, up.accounts, limit+1)
		if limit == 4 {
			require.Equal(t, 200, w.Code)
		}
	}
}

func TestDeepseekModerationBindingBeforeEveryOperation(t *testing.T) {
	for _, endpoint := range []string{"search", "fetch", "tts", "ocr", "asr", "files_create", "files_get/owned", "files_delete/owned", "files_content/owned"} {
		t.Run(endpoint, func(t *testing.T) {
			up := &deepseekTestTransport{}
			h, repo, commands := newDeepseekProxyHandler(t, 1, up, nil)
			settings := &contentModerationHandlerSettingRepo{values: map[string]string{
				service.SettingKeyRiskControlEnabled:      "true",
				service.SettingKeyContentModerationConfig: `{"enabled":true,"mode":"pre_block","all_groups":true,"sample_rate":100,"upstream_account_scope":"selected","upstream_account_ids":[1],"upstream_account_bindings":{"1":{"platform":"deepseek","type":"apikey","group_ids":[999]}}}`,
			}}
			h.contentModerationService = service.NewContentModerationService(settings, &contentModerationHandlerTestRepo{}, nil, nil, nil, nil, nil, nil, repo)
			method, path, body := "POST", "/v1/tools/"+endpoint, "{}"
			switch endpoint {
			case "files_create":
				path, body = "/v1/files", "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fixture.txt\"\r\n\r\nfixture\r\n--x--\r\n"
			case "files_get/owned":
				method, path, body = "GET", "/v1/files/owned", ""
			case "files_content/owned":
				method, path, body = "GET", "/v1/files/owned/content", ""
			case "files_delete/owned":
				method, path, body = "DELETE", "/v1/files/owned", ""
			}
			c, w := fileOwnerTestContext(method, path, body, service.PlatformDeepseek, "", 7)
			if endpoint == "files_create" {
				c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			}
			h.DeepseekTools(c, endpoint)
			require.Equal(t, 503, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), "moderation scope")
			require.Empty(t, up.accounts)
			require.Empty(t, commands.commands)
			require.Empty(t, repo.disabled)
			require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
		})
	}
}

func TestDeepseekDisconnectCancelsOrdinaryUpstream(t *testing.T) {
	for _, endpoint := range []string{"search", "fetch", "asr", "files_create", "files_get/owned", "files_delete/owned", "files_content/owned"} {
		t.Run(endpoint, func(t *testing.T) {
			client, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			up := &deepseekTestTransport{respond: func(req *http.Request, _ int64) (*http.Response, error) {
				disconnect()
				select {
				case <-req.Context().Done():
				case <-time.After(time.Second):
					t.Error("upstream outlived the client")
				}
				return nil, context.Canceled
			}}
			slots := &deepseekToolsSlotCache{held: map[string]struct{}{}}
			h, repo, commands := newDeepseekProxyHandler(t, 1, up, service.NewConcurrencyService(slots))
			c, _ := fileOwnerTestContext("POST", "/v1/tools/"+endpoint, "{}", service.PlatformDeepseek, "", 7)
			if endpoint == "files_create" {
				c, _ = fileOwnerTestContext("POST", "/v1/files", "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fixture.txt\"\r\n\r\nfixture\r\n--x--\r\n", service.PlatformDeepseek, "", 7)
				c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			}
			if strings.HasPrefix(endpoint, "files_get") || strings.HasPrefix(endpoint, "files_delete") || strings.HasPrefix(endpoint, "files_content") {
				c, _ = fileOwnerTestContext("GET", "/v1/files/owned", "", service.PlatformDeepseek, "", 7)
			}
			c.Request = c.Request.WithContext(client)
			h.DeepseekTools(c, endpoint)
			require.Equal(t, []int64{1}, up.accounts)
			require.Empty(t, repo.disabled)
			require.Empty(t, commands.commands)
			require.Equal(t, 1, slots.releaseCount())
			require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
		})
	}
}

type deepseekToolsQuotaRepo struct {
	service.UserPlatformQuotaRepository
	mu    sync.Mutex
	usage map[service.UserPlatformQuotaKey]float64
}

func (r *deepseekToolsQuotaRepo) GetByUserPlatform(_ context.Context, id int64, platform string) (*service.UserPlatformQuotaRecord, error) {
	if platform != service.PlatformDeepseek {
		return nil, nil
	}
	limit := 2 * 0.00075
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	return &service.UserPlatformQuotaRecord{
		UserID: id, Platform: platform, DailyLimitUSD: &limit, DailyWindowStart: &now,
		DailyUsageUSD: r.usage[service.UserPlatformQuotaKey{UserID: id, Platform: platform}],
	}, nil
}

func (r *deepseekToolsQuotaRepo) IncrementUsageWithReset(_ context.Context, id int64, platform string, cost float64, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.usage[service.UserPlatformQuotaKey{UserID: id, Platform: platform}] += cost
	return nil
}

func TestDeepseekToolsIdenticalRequestsAndCompositeQuota(t *testing.T) {
	quotas := &deepseekToolsQuotaRepo{usage: map[service.UserPlatformQuotaKey]float64{}}
	logs := &cachedBillingUsageRepo{}
	var reply string
	up := &deepseekTestTransport{respond: func(*http.Request, int64) (*http.Response, error) {
		return deepseekTestReply(200, strings.NewReader(reply)), nil
	}}
	h, _, commands := newDeepseekBillingHandler(t, 1, up, nil, logs, quotas)
	const body = `{"query":"same query"}`
	call := func(wantStatus int) {
		t.Helper()
		c, w := fileOwnerTestContext("POST", "/v1/tools/search", body, service.PlatformComposite, "", 7)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.Group.RateMultiplier = 1
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ClientRequestID, "same-client-id"))
		h.DeepseekTools(c, "search")
		require.Equal(t, wantStatus, w.Code, w.Body.String())
	}

	reply = `{"results":[]}`
	call(http.StatusOK)
	require.Empty(t, commands.commands)
	require.Empty(t, logs.logs)
	reply = `{"results":[{"title":"found"}]}`
	call(http.StatusOK)
	call(http.StatusOK)
	require.Len(t, commands.commands, 2)
	require.Len(t, logs.logs, 2)
	for i, cmd := range commands.commands {
		require.Equal(t, service.HashUsageRequestPayload([]byte(body)), cmd.RequestPayloadHash)
		require.True(t, strings.HasPrefix(cmd.RequestID, "deepseek_tools:"))
		require.LessOrEqual(t, len(cmd.RequestID), 64)
		require.Equal(t, cmd.RequestID, logs.logs[i].RequestID)
		require.InDelta(t, 0.00075, cmd.BalanceCost, 1e-12)
	}
	require.NotEqual(t, commands.commands[0].RequestID, commands.commands[1].RequestID)
	// Settlement persists platform quota asynchronously after the request returns.
	wantUsage := map[service.UserPlatformQuotaKey]float64{{UserID: 7, Platform: service.PlatformDeepseek}: 0.0015}
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		quotas.mu.Lock()
		defer quotas.mu.Unlock()
		assert.Equal(check, wantUsage, quotas.usage)
	}, 3*time.Second, time.Millisecond)
	call(http.StatusTooManyRequests)
	require.Len(t, up.accounts, 3, "the exhausted quota must reject the next request before forwarding")
	require.Len(t, commands.commands, 2)
}

func TestDeepseekTTSHandlerReservesWhatItSettles(t *testing.T) {
	cache := newHandlerInflightCache(5)
	var reserved float64
	up := &deepseekTestTransport{respond: func(_ *http.Request, _ int64) (*http.Response, error) {
		cache.mu.Lock()
		require.Len(t, cache.res, 1)
		for _, v := range cache.res {
			reserved = v
		}
		cache.mu.Unlock()
		r := deepseekTestReply(200, strings.NewReader("audio"))
		r.Header.Set("Content-Type", "audio/wav")
		return r, nil
	}}
	h, _, billing := newDeepseekProxyHandler(t, 1, up, nil)
	h.cfg.Billing.InflightReservation.Enabled = true
	h.billingCacheService = service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, h.cfg, nil)
	t.Cleanup(h.billingCacheService.Stop)
	for i, text := range []string{" x ", strings.Repeat("你", 5000)} {
		c, rec := fileOwnerTestContext("POST", "/v1/tools/tts", `{"text":"`+text+`"}`, service.PlatformDeepseek, "", 7)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.Group.RateMultiplier = 2
		h.DeepseekTools(c, "tts")
		require.Equal(t, 200, rec.Code)
		require.Len(t, billing.commands, i+1)
		want := []float64{3, 10000}[i] * 2 * .45 / 10000
		require.InDelta(t, want, reserved, 1e-12)
		require.InDelta(t, reserved, billing.commands[i].BalanceCost, 1e-12)
		require.Zero(t, cache.count())
	}
}

func TestDeepseekFilesHaveNoReservation(t *testing.T) {
	for _, endpoint := range []string{"files_create", "files_list", "files_get/file-1", "files_delete/file-1", "files_content/file-1"} {
		require.Zero(t, deepseekToolsInflightEstimate(endpoint, nil), endpoint)
	}
}
