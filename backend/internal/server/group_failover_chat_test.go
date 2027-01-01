//go:build unit

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Record the exact reservation/release order, including releases made by the
// usage worker. The underlying balance/affinity stores are isolated miniredis.
type chatGroupBilling struct {
	service.BillingCache
	events chan string
}

func (b *chatGroupBilling) ReserveInflightBalance(_ context.Context, _ int64, id string, amount, balance float64, _ time.Duration) (bool, float64, error) {
	b.events <- "+" + id
	return amount > 0 && amount <= balance, 0, nil
}
func (b *chatGroupBilling) ReleaseInflightBalance(_ context.Context, _ int64, id string) error {
	b.events <- "-" + id
	return nil
}

type chatGroupTransport struct {
	service.HTTPUpstream
	mode     string
	ids      []int64
	paths    []string
	contents []string // messages.0.content (or the bridged input text) of every upstream request
}

func (u *chatGroupTransport) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.ids = append(u.ids, id)
	u.paths = append(u.paths, req.URL.Path)
	reqBody, _ := io.ReadAll(req.Body)
	content := gjson.GetBytes(reqBody, "messages.0.content").String()
	if content == "" {
		content = gjson.GetBytes(reqBody, "input.0.content").String() // Responses bridge keeps plain text as a string
	}
	u.contents = append(u.contents, content)
	status, contentType := http.StatusOK, "application/json"
	body := `{"id":"chatcmpl_test","object":"chat.completion","model":"gpt-5.1","choices":[{"index":0,"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`
	if req.URL.Path == "/v1/responses" {
		contentType = "text/event-stream"
		body = `data: {"type":"response.output_text.delta","delta":"answer"}` + "\n\n" + `data: {"type":"response.completed","response":{"status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
	} else if strings.HasPrefix(u.mode, "stream") {
		contentType = "text/event-stream"
		body = `data: {"choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}` + "\n\ndata: [DONE]\n\n"
	}
	switch {
	case u.mode == "two_header_timeouts" && id < 20, u.mode == "one_header_timeout" && id == 11:
		// The request left the gateway, but no response headers arrived.
		if trace := httptrace.ContextClientTrace(req.Context()); trace != nil && trace.WroteRequest != nil {
			trace.WroteRequest(httptrace.WroteRequestInfo{})
		}
		return nil, context.DeadlineExceeded
	case u.mode == "fourth" && id < 40, u.mode == "last_group" && id != 22:
		status, body = 503, `{"error":{"message":"temporary upstream failure"}}`
	case (u.mode == "stream_first_502_large" || u.mode == "same_group_before_pool_retry" || u.mode == "single_pool_account_switches" || u.mode == "off_in_group") && id == 11:
		status, body = 502, `{"error":{"message":"temporary upstream failure"}}`
	case (u.mode == "same_group_exhausted" || u.mode == "stream_above_former_limit") && id < 20:
		status, body = 502, `{"error":{"message":"temporary upstream failure"}}` // the whole first group fails
	case u.mode == "same_group_budget_exhausted" && id < 20:
		status, body = 502, `{"error":{"message":"temporary upstream failure"}}` // five accounts, switch budget three
	case u.mode == "metered", u.mode == "metered_priority":
		status, body = 503, `{"error":{"message":"temporary failure"},"usage":{"input_tokens":7,"output_tokens":3}}`
	case u.mode == "buffered_metered":
		body = `{"error":{"message":"temporary failure"},"usage":{"prompt_tokens":7,"completion_tokens":3}}` // HTTP 200 error body with usage
	case u.mode == "client_error":
		status, body = 400, `{"error":{"type":"invalid_request_error","message":"invalid message"}}`
	case u.mode == "panic":
		panic("fixture upstream panic")
	case id < 20 && u.mode == "bridge_metered":
		// The failed terminal event echoes the model and the tier actually used.
		body = `data: {"type":"response.failed","response":{"status":"failed","model":"gpt-5.1-echo","service_tier":"flex","error":{"code":"server_error","message":"temporary failure, try again"},"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
	case id < 20 && u.mode == "stream_bridge_metered":
		body = `data: {"type":"response.failed","response":{"status":"failed","model":"gpt-5.1-echo","service_tier":"priority","error":{"code":"server_error","message":"temporary failure, try again"},"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
	case id < 20 && u.mode == "stream_metered":
		body = `data: {"error":{"message":"temporary failure"},"usage":{"prompt_tokens":7,"completion_tokens":3},"model":"gpt-5.1-echo","service_tier":"priority"}` + "\n\n"
	case id < 20 && u.mode == "bridge_context_metered":
		// A context rejection keeps its own result (not the staged builder).
		body = `data: {"type":"response.failed","response":{"status":"failed","model":"gpt-5.1-echo","service_tier":"priority","error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model."},"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
	case id < 20 && (u.mode == "stream" || u.mode == "stream_bridge" || u.mode == "stream_alias"):
		body = ": upstream heartbeat\n\n" + `data: {"type":"error","error":{"type":"server_error","message":"temporary failure, try again"}}` + "\n\n"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// The switch off keeps the legacy within-group account rotation only.
type chatGroupDisabledPolicy struct{ affinityIntegrationPolicy }

func (chatGroupDisabledPolicy) APIKeyGroupFailoverEnabled(context.Context) bool { return false }

func TestChatGroupFailoverRealHandler(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		ids       []int64
		attempts  int
		charged   int64
		success   bool
		path      string // empty: /v1/chat/completions
		off       bool   // cross-group switch disabled
		large     bool   // fund the large-input fixtures
		group1    int    // schedulable accounts in the first group (0: two)
		poolRetry bool   // account 11 is pool mode with a same-account retry allowed on 502
	}{
		{mode: "first_empty", ids: []int64{21}, attempts: 2, charged: 2, success: true},
		{mode: "all_empty", attempts: 2},
		// Group-first recovery: the other account of the same group is tried before another group,
		// even when the failed account is pool mode and would allow a same-account retry.
		{mode: "same_group_before_pool_retry", ids: []int64{11, 12}, attempts: 1, charged: 1, success: true, poolRetry: true},
		{mode: "same_group_exhausted", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true},
		{mode: "one_header_timeout", ids: []int64{11, 12}, attempts: 1, charged: 1, success: true},
		{mode: "two_header_timeouts", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true},
		{mode: "single_pool_account_switches", ids: []int64{11, 21}, attempts: 2, charged: 2, success: true, group1: 1, poolRetry: true}, // never re-send to the only account
		{mode: "same_group_budget_exhausted", ids: []int64{11, 12, 13, 14, 21}, attempts: 2, charged: 2, success: true, group1: 5},       // five accounts, switch budget three: the fifth is never tried
		{mode: "fourth", ids: []int64{11, 12, 21, 22, 31, 32, 41}, attempts: 4, charged: 4, success: true},
		{mode: "last_group", ids: []int64{11, 12, 21, 22}, attempts: 2, charged: 2, success: true}, // the last group keeps its in-group fallback
		{mode: "stream", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true},
		{mode: "stream_bridge", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true},
		{mode: "metered", ids: []int64{11}, attempts: 1, charged: 1},
		{mode: "metered_priority", ids: []int64{11}, attempts: 1, charged: 1},       // billed with the outbound tier/effort
		{mode: "bridge_metered", ids: []int64{11}, attempts: 1, charged: 1},         // buffered partial: outbound priority/high, response downgrade billed
		{mode: "stream_bridge_metered", ids: []int64{11}, attempts: 1, charged: 1},  // stream partial: response-tier opt-in bills the echoed priority
		{mode: "stream_metered", ids: []int64{11}, attempts: 1, charged: 1},         // raw first error frame: echoed model/tier settle, never replay
		{mode: "bridge_context_metered", ids: []int64{11}, attempts: 1, charged: 1}, // buffered context rejection: pre-existing result keeps response evidence
		{mode: "buffered_metered", ids: []int64{11}, attempts: 1, charged: 1},       // raw 200 error body with usage: response kept, settled as failure
		{mode: "client_error", ids: []int64{11}, attempts: 1},
		{mode: "panic", ids: []int64{11}, attempts: 1},
		{mode: "stream_alias", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true, path: "/chat/completions"},
		{mode: "off_in_group", ids: []int64{11, 12}, attempts: 1, charged: 1, success: true, off: true},
		{mode: "stream_first_502_large", ids: []int64{11, 12}, attempts: 1, charged: 1, success: true, large: true},
		{mode: "stream_above_former_limit", ids: []int64{11, 12, 21}, attempts: 2, charged: 2, success: true, large: true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			cfg.Gateway.MaxAccountSwitches = 3
			cfg.Billing.InflightReservation.Enabled = true
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rdb.Close() })
			cache := repository.NewGatewayCache(rdb)
			funds := &chatGroupBilling{BillingCache: repository.NewBillingCache(rdb), events: make(chan string, 64)}
			// The large body's inflight estimate is a fixture detail; fund it.
			balance := 100.0
			if tc.large {
				balance = 1_000_000
			}
			require.NoError(t, funds.SetUserBalance(context.Background(), 8, balance))
			groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{}}
			accounts := &failoverIntegrationAccounts{firstAvailable: tc.mode != "first_empty", allUnavailable: tc.mode == "all_empty", groupAccounts: map[int64][]service.Account{}}
			groupIDs := []int64{1, 2}
			if tc.mode == "fourth" {
				groupIDs = append(groupIDs, 3, 4)
			}
			bridge := strings.Contains(tc.mode, "bridge")
			firstGroupAccounts := tc.group1
			if firstGroupAccounts == 0 {
				firstGroupAccounts = 2
			}
			for _, group := range groupIDs {
				groups.groups[group] = &service.Group{ID: group, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: float64(group), RPMLimit: 100}
				count := 2
				if group == groupIDs[0] {
					count = firstGroupAccounts
				}
				for priority := 1; priority <= count; priority++ {
					a := service.Account{ID: 10*group + int64(priority), Priority: priority, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{group}, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"}, Extra: map[string]any{"openai_responses_supported": bridge}}
					if tc.mode == "stream_bridge_metered" || tc.mode == "stream_metered" || tc.mode == "bridge_context_metered" {
						a.Extra[service.OpenAIResponseTierBillingEnabledKey] = true // bill the tier the upstream reports
					}
					if tc.poolRetry && a.ID == 11 {
						// Pool mode would retry the same account on 502; the request must still move on.
						a.Credentials["pool_mode"] = true
						a.Credentials["pool_mode_retry_status_codes"] = []any{502}
						a.Credentials["pool_mode_retry_count"] = 1
					}
					accounts.groupAccounts[group] = append(accounts.groupAccounts[group], a)
				}
			}
			user := &service.User{ID: 8, Status: service.StatusActive, Balance: balance}
			users := &failoverIntegrationUsers{user: user}
			primary := int64(1)
			key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-chat-fixture", Status: service.StatusActive, GroupID: &primary, GroupIDs: groupIDs, Group: groups.groups[primary], User: user, AllowLongContext: true}
			keysRepo := &failoverIntegrationKeys{key: key}
			keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
			var policy service.APIKeyGroupPolicy = affinityIntegrationPolicy{cache: cache.(service.RouteGroupBindingCache)}
			if tc.off {
				policy = chatGroupDisabledPolicy{policy.(affinityIntegrationPolicy)}
			}
			keys.SetGroupPolicy(policy)
			keys.SetGroupRouter(policy.(service.APIKeyGroupRouter))
			rpm := &failoverIntegrationRPM{}
			billing := service.NewBillingCacheService(funds, users, nil, keysRepo, rpm, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 8)}
			settlement := &failoverIntegrationBilling{}
			upstream := &chatGroupTransport{mode: tc.mode}
			gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, cache, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := handler.NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, keys, nil, nil, nil, nil, cfg)
			router := gin.New()
			attempts := 0
			router.Use(func(c *gin.Context) {
				attempts++
				writer := c.Writer
				c.Next()
				require.Same(t, writer, c.Writer, "the attempt writer must not escape the handler")
			})
			router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
			router.POST("/v1/chat/completions", h.ChatCompletions)
			router.POST("/chat/completions", h.ChatCompletions) // same handler, bare alias
			srv := ProvideHTTPServer(cfg, router, NewLifecycle())
			content := "hello"
			switch tc.mode {
			case "stream_first_502_large":
				content = strings.Repeat(" 世界", 1_000_000)
			case "stream_above_former_limit":
				content = strings.Repeat("x", 33<<20)
			}
			encoded, err := json.Marshal(content)
			require.NoError(t, err)
			billingFields := ""
			if tc.mode == "metered_priority" || tc.mode == "bridge_metered" {
				billingFields = `,"service_tier":"priority","reasoning_effort":"high"`
			}
			body := fmt.Sprintf(`{"model":"gpt-5.1","messages":[{"role":"user","content":%s}],"stream":%t%s}`, encoded, strings.HasPrefix(tc.mode, "stream"), billingFields)
			path := tc.path
			if path == "" {
				path = "/v1/chat/completions"
			}
			req := httptest.NewRequest("POST", path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+key.Key)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Session-Id", "chat-fixture")
			rec := httptest.NewRecorder()
			srv.Handler.ServeHTTP(rec, req)
			require.Equal(t, tc.ids, upstream.ids, rec.Body.String())
			require.Equal(t, tc.attempts, attempts)
			require.Equal(t, 1, rpm.calls, "one global RPM admission")
			for _, path := range upstream.paths {
				if bridge {
					require.Equal(t, "/v1/responses", path)
				} else {
					require.Equal(t, "/v1/chat/completions", path)
				}
			}
			// Every attempt must forward the original conversation text byte for byte.
			require.Len(t, upstream.contents, len(tc.ids))
			for i, got := range upstream.contents {
				require.Equal(t, len(content), len(got), "upstream %d content length", tc.ids[i])
				require.True(t, got == content, "upstream %d must receive the original content", tc.ids[i])
			}
			if tc.mode == "stream_metered" || tc.mode == "buffered_metered" {
				// A metered error body is passed through (HTTP 200) and settled as a failure.
				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Body.String(), "temporary failure")
			} else if tc.mode == "bridge_context_metered" {
				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			} else if tc.success {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "answer")
				require.NotContains(t, rec.Body.String(), "temporary")
			} else {
				require.GreaterOrEqual(t, rec.Code, 400, rec.Body.String())
			}
			for range tc.attempts {
				var reservation string
				select {
				case reservation = <-funds.events:
					require.True(t, strings.HasPrefix(reservation, "+"))
				case <-time.After(3 * time.Second):
					t.Fatal("missing reservation")
				}
				select {
				case released := <-funds.events:
					require.Equal(t, "-"+reservation[1:], released, "release before the next reservation")
				case <-time.After(3 * time.Second):
					t.Fatal("reservation leaked")
				}
			}
			require.Empty(t, funds.events)
			if tc.charged == 0 {
				require.Zero(t, settlement.calls.Load())
			} else {
				select {
				case log := <-usage.logs:
					require.NotNil(t, log.GroupID)
					require.Equal(t, tc.charged, *log.GroupID)
					require.Equal(t, tc.ids[len(tc.ids)-1], log.AccountID)
					require.EqualValues(t, 7, log.InputTokens)
					require.EqualValues(t, 3, log.OutputTokens)
					if tc.success {
						factor := 1
						if tc.mode == "one_header_timeout" || tc.mode == "two_header_timeouts" {
							factor = len(tc.ids)
						}
						require.Positive(t, log.InputCost+log.OutputCost)
						require.Equal(t, float64(tc.charged), log.RateMultiplier)
						require.InDelta(t, (log.InputCost+log.OutputCost)*float64(factor), log.TotalCost, 1e-10)
						require.InDelta(t, log.TotalCost*log.RateMultiplier, log.ActualCost, 1e-10)
					}
					require.Equal(t, !tc.success, log.SLAExcluded, "a metered error is never a successful SLA sample")
					echo := "gpt-5.1-echo"
					switch tc.mode {
					case "metered_priority":
						require.NotNil(t, log.ServiceTier)
						require.Equal(t, "priority", *log.ServiceTier, "final outbound tier")
						require.NotNil(t, log.ReasoningEffort)
						require.Equal(t, "high", *log.ReasoningEffort, "final outbound effort")
					case "bridge_metered":
						// Buffered staged partial: outbound metadata plus the echoed downgrade.
						require.NotNil(t, log.ServiceTier)
						require.Equal(t, "flex", *log.ServiceTier, "response tier evidence lowers the outbound priority")
						require.NotNil(t, log.ReasoningEffort)
						require.Equal(t, "high", *log.ReasoningEffort, "final outbound effort")
						require.NotNil(t, log.UpstreamResponseModel)
						require.Equal(t, echo, *log.UpstreamResponseModel, "response model evidence")
					case "stream_bridge_metered", "stream_metered", "bridge_context_metered":
						// With response-tier billing opted in, the echoed
						// tier (no outbound tier) is what settles.
						require.NotNil(t, log.ServiceTier)
						require.Equal(t, "priority", *log.ServiceTier, "echoed tier bills under response-tier opt-in")
						require.NotNil(t, log.UpstreamResponseModel)
						require.Equal(t, echo, *log.UpstreamResponseModel, "response model evidence")
					default:
						require.Nil(t, log.ServiceTier, "no tier was requested or echoed")
					}
					require.EqualValues(t, 1, settlement.calls.Load())
				case <-time.After(3 * time.Second):
					t.Fatal("usage was not recorded")
				}
			}
			require.Empty(t, usage.logs)
			require.False(t, usage.overflow.Load())
			// Success stickiness: only the group that actually completed the answer
			// publishes the session binding; failed attempts publish nothing.
			bindings := chatGroupBindings(t, mr)
			if tc.success && !tc.off {
				require.Len(t, bindings, 1)
				require.EqualValues(t, tc.charged, bindings[0].Group)
				require.EqualValues(t, tc.ids[len(tc.ids)-1], bindings[0].Account)
			} else {
				require.Empty(t, bindings, "failed or switch-off requests may not publish affinity")
			}
		})
	}
}

type chatGroupBinding struct {
	Group   int64 `json:"group"`
	Account int64 `json:"account"`
}

func chatGroupBindings(t *testing.T, mr *miniredis.Miniredis) []chatGroupBinding {
	t.Helper()
	var out []chatGroupBinding
	for _, key := range mr.Keys() {
		if !strings.HasPrefix(key, "route_group:v1:failover:v1:") {
			continue
		}
		var binding chatGroupBinding
		value, err := mr.Get(key)
		require.NoError(t, err, key)
		require.NoError(t, json.Unmarshal([]byte(value), &binding), key)
		out = append(out, binding)
	}
	return out
}

// The pre-dispatch cyber session block is a hard 403 before any account
// selection or reservation: it never certifies a miss, so no other group sees
// the blocked request.
type chatGroupSettingRepo struct {
	service.SettingRepository
	vals map[string]string
}

func (r chatGroupSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	v, ok := r.vals[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func TestChatGroupFailoverCyberSessionBlockIsTerminal(t *testing.T) {
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cache := repository.NewGatewayCache(rdb)
	groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
		1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, RPMLimit: 100},
		2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2, RPMLimit: 100},
	}}
	accounts := &failoverIntegrationAccounts{groupAccounts: map[int64][]service.Account{
		1: {{ID: 11, Priority: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{1}, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"}}},
		2: {{ID: 21, Priority: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{2}, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"}}},
	}}
	user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100}
	users := &failoverIntegrationUsers{user: user}
	primary := int64(1)
	key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-chat-fixture", Status: service.StatusActive, GroupID: &primary, GroupIDs: []int64{1, 2}, Group: groups.groups[primary], User: user, AllowLongContext: true}
	keysRepo := &failoverIntegrationKeys{key: key}
	keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
	policy := affinityIntegrationPolicy{cache: cache.(service.RouteGroupBindingCache)}
	keys.SetGroupPolicy(policy)
	keys.SetGroupRouter(policy)
	rpm := &failoverIntegrationRPM{}
	billing := service.NewBillingCacheService(&chatGroupBilling{BillingCache: repository.NewBillingCache(rdb), events: make(chan string, 4)}, users, nil, keysRepo, rpm, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	upstream := &chatGroupTransport{}
	settings := service.NewSettingService(chatGroupSettingRepo{vals: map[string]string{service.SettingKeyCyberSessionBlockEnabled: "true"}}, nil)
	gateway := service.NewOpenAIGatewayService(accounts, nil, &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 1)}, &failoverIntegrationBilling{}, users, nil, nil, cache, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, settings, nil)
	t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	h := handler.NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, keys, nil, nil, nil, nil, cfg)
	router := gin.New()
	attempts := 0
	router.Use(func(c *gin.Context) { attempts++; c.Next() })
	router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	router.POST("/v1/chat/completions", h.ChatCompletions)
	srv := ProvideHTTPServer(cfg, router, NewLifecycle())
	body := `{"model":"gpt-5.1","messages":[{"role":"user","content":"blocked content"}]}`
	// No explicit identity: the content fingerprint is the block key.
	gateway.MarkCyberSessionBlocked(context.Background(), "", []string{service.CyberRequestFingerprintKey(key.ID, []byte(body))})
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key.Key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "session_blocked_by_cyber_policy")
	require.Equal(t, 1, attempts)
	require.Empty(t, upstream.ids, "a blocked request must not reach any group's upstream")
}
