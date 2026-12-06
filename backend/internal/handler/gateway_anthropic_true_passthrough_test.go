//go:build unit

package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type passthroughCancelWriter struct {
	gin.ResponseWriter
	cancel context.CancelFunc
}

func (w *passthroughCancelWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.cancel()
	return n, err
}

type passthroughWaitingCache struct {
	fakeConcurrencyCache
	polls    atomic.Int32
	allow    chan struct{}
	entered  chan struct{}
	progress chan struct{}
	once     sync.Once
}

func (c *passthroughWaitingCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	c.once.Do(func() { close(c.entered) })
	if c.polls.Add(1) == 4 {
		close(c.progress)
	}
	select {
	case <-c.allow:
		return true, nil
	default:
		return false, nil
	}
}

type passthroughPingWriter struct {
	gin.ResponseWriter
	ping chan struct{}
	once sync.Once
}

func (w *passthroughPingWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if strings.Contains(string(p), string(SSEPingFormatClaude)) {
		w.once.Do(func() { close(w.ping) })
	}
	return n, err
}
func (w *passthroughPingWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

type passthroughFlushFailure struct {
	gin.ResponseWriter
	failed             bool
	writesAfterFailure int
}

func (w *passthroughFlushFailure) Write(p []byte) (int, error) {
	if w.failed {
		w.writesAfterFailure++
	}
	return w.ResponseWriter.Write(p)
}
func (w *passthroughFlushFailure) FlushError() error { w.failed = true; return io.ErrClosedPipe }

// This tracer traverses the real Messages handler, scheduler and HTTP transport.
// Keep it independent of new production symbols so CI can overlay it on the base.
func TestAnthropicTruePassthroughHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stop := "event: message_stop\r\ndata: {\"type\":\"message_stop\"}\r\n\r\n"
	type payloadHTTPCase struct {
		name   string
		body   string
		status int
		stream bool
		broken bool
	}
	cases := []payloadHTTPCase{
		{"missing_message_start", stop, 200, true, false},
		{"non_passthrough_guard", stop, 200, true, false},
		{"malformed_gzip_response", "not gzip\x00\r\n", 200, true, false},
		{"gzip_response", stop, 200, true, false},
		{"redirect", "upstream redirect", 307, false, false},
		{"flush_failure", stop, 200, true, false},
		{"missing_auth", stop, 401, true, false},
		{"disabled_account", stop, 503, true, false},
		{"negative_balance", stop, 403, true, false},
		{"client_cancel", "dat", 200, true, false},
		{"gzip_payload", stop, 200, true, false},
		{"bom_payload", stop, 200, true, false},
		{"empty", "", 200, true, false},
		{"empty_text", "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" + stop, 200, true, false},
		{"tool_only", "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"tool_use\",\"id\":\"fixture\",\"name\":\"Lookup\",\"input\":{}}}\n\n" + stop, 200, true, false},
		{"thinking_only", "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"fixture\"}}\n\n" + stop, 200, true, false},
		{"future_multiline_malformed", ": comment\r\nid: fixture\r\nevent: future\r\ndata: {\"future\":\r\ndata: true}\r\n\r\ndata: invalid-json\r\n\r\n" + stop, 200, true, false},
		{"missing_terminal_and_usage", "data: {\"type\":\"ping\"}\n\n", 200, true, false},
		{"upstream_sse_error", "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"future_error\"}}\n\n", 200, true, false},
		{"nonstream_format", "{ \"content\" : [], \"model\":\"provider-model\", \"usage\":null }\n", 200, false, false},
		{"nonstream_not_json", "opaque upstream payload\x00\r\n", 200, false, false},
		{"upstream_413", "<html>provider size error</html>\r\n", 413, true, false},
		{"upstream_429", "{ \"error\" : \"provider throttled\" }\n", 429, false, false},
		{"queued_compatibility", stop, 200, true, false},
		{"non2xx_with_usage", `{ "usage": {"input_tokens": 11, "output_tokens": 7} }`, 429, false, false},
		{"explicit_zero", `{ "usage": {"input_tokens": 0, "output_tokens": 0} }`, 200, false, false},
		{"partial_usage", `{ "usage": {"input_tokens": 11} }`, 200, false, false},
		{"cache_only_usage", `{ "usage": {"cache_read_input_tokens": 17} }`, 200, false, false},
		{"queued_503", "provider unavailable\n", 503, true, false},
		{"upstream_503", "provider unavailable\n", 503, true, false},
		{"transport_disconnect", "data: partial\r\n", 200, true, true},
	}
	maxCount := int(^uint(0) >> 1)
	for _, field := range []string{"cache_read_input_tokens", "cache_creation_input_tokens", "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens"} {
		for _, invalid := range []string{"-7", `"7"`, "true", "null", "1.5", "1.0000000000000000001", strconv.FormatUint(uint64(maxCount)+1, 10), "1e999999999", "NaN", "Infinity"} {
			member := fmt.Sprintf(`%q:%s`, field, invalid)
			if strings.HasPrefix(field, "ephemeral_") {
				member = `"cache_creation":{` + member + `}`
			}
			cases = append(cases, payloadHTTPCase{"meter_invalid/" + field + "/" + invalid, `{"usage":{"input_tokens":10,"output_tokens":2,` + member + `}}`, 200, false, false})
		}
	}
	for _, container := range []string{"null", "[]", `"bad"`, "true", "7"} {
		cases = append(cases, payloadHTTPCase{"meter_invalid/container/" + container, `{"usage":{"input_tokens":10,"output_tokens":2,"cache_creation":` + container + `}}`, 200, false, false})
	}
	for _, tc := range []struct{ name, extra string }{
		{"total_less_than_bucket", `"cache_creation_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":3}`},
		{"total_differs_from_sum", `"cache_creation_input_tokens":6,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`},
		{"ttl_sum_overflow", fmt.Sprintf(`"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":1}`, maxCount)},
		{"ledger_sum_overflow", fmt.Sprintf(`"cache_read_input_tokens":%d`, maxCount)},
	} {
		cases = append(cases, payloadHTTPCase{"meter_invalid/" + tc.name, `{"usage":{"input_tokens":10,"output_tokens":2,` + tc.extra + `}}`, 200, false, false})
	}
	validStart := "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":0,\"cache_read_input_tokens\":7}}}\r\n\r\n"
	validDelta := "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":2}}\r\n\r\n"
	invalidDelta := "data: {\"type\":\"message_delta\",\"usage\":{\"cache_read_input_tokens\":-7}}\r\n\r\n"
	cases = append(cases,
		payloadHTTPCase{"meter_invalid/prior_valid_then_invalid", validStart + validDelta + invalidDelta + validDelta + stop, 200, true, false},
		payloadHTTPCase{"meter_valid_known", `{"usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":7,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}}}`, 200, false, false},
		payloadHTTPCase{"meter_valid_zero", `{"usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}`, 200, false, false},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := fmt.Sprintf("{\n  \"model\": \"claude-sonnet-4-5\", \"stream\": %t, \"max_tokens\":16,\n  \"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"\"},{\"type\":\"text\",\"text\":\"synthetic\"}]}], \"context_management\":{\"edits\":[]}, \"future\":1e+03\n}\n", tc.stream)
			if tc.name == "bom_payload" {
				request = "\xef\xbb\xbf" + request
			}
			wireRequest := request
			if tc.name == "gzip_payload" {
				var compressed bytes.Buffer
				zw := gzip.NewWriter(&compressed)
				_, err := zw.Write([]byte(request))
				require.NoError(t, err)
				require.NoError(t, zw.Close())
				wireRequest = compressed.String()
			}
			responsePayload := tc.body
			if tc.name == "gzip_response" {
				var compressed bytes.Buffer
				zw := gzip.NewWriter(&compressed)
				_, err := zw.Write([]byte(tc.body))
				require.NoError(t, err)
				require.NoError(t, zw.Close())
				responsePayload = compressed.String()
			}
			captured := make(chan string, 8)
			providerStopped := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				captured <- string(b)
				if r.URL.Path != "/v1/messages" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				if r.Header.Get("X-Api-Key") != "fixture-key" {
					t.Error("missing upstream authentication")
				}
				if tc.name == "gzip_payload" && r.Header.Get("Content-Encoding") != "gzip" {
					t.Error("compressed request lost its encoding")
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("X-Request-Id", "fixture-"+tc.name)
				if tc.name == "gzip_response" || tc.name == "malformed_gzip_response" {
					w.Header().Set("Content-Encoding", "gzip")
				}
				if tc.name == "redirect" {
					w.Header().Set("Location", "/replayed")
				}
				w.Header().Set("Authorization", "fixture-must-not-leak")
				w.Header().Set("Set-Cookie", "fixture-must-not-leak")
				if tc.broken {
					w.Header().Set("Content-Length", fmt.Sprint(len(responsePayload)+99))
				}
				w.WriteHeader(tc.status)
				// Split inside JSON, UTF-8-independent ASCII fields, CRLF and delimiters.
				for i := 0; i < len(responsePayload); i += 3 {
					_, _ = io.WriteString(w, responsePayload[i:min(i+3, len(responsePayload))])
					w.(http.Flusher).Flush()
				}
				if tc.name == "client_cancel" {
					<-r.Context().Done()
					close(providerStopped)
				}
			}))
			t.Cleanup(provider.Close)
			cfg := &config.Config{}
			meteringCase := strings.HasPrefix(tc.name, "meter_")
			if meteringCase {
				cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60, DefaultMaxTokens: 16, MaxOutputTokens: 128, MaxInputTokens: 1000}
				cfg.Default.RateMultiplier = 1
			}
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			upstream := repository.NewHTTPUpstream(cfg)
			groupID := int64(8240)
			group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1}
			account := &service.Account{
				ID: 8241, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, Concurrency: 1,
				Credentials:   map[string]any{"api_key": "fixture-key", "base_url": provider.URL, "model_mapping": map[string]any{"claude-sonnet-4-5": "rewritten-model"}},
				Extra:         map[string]any{"anthropic_passthrough": tc.name != "non_passthrough_guard" && tc.name != "queued_compatibility", "claude_tool_text_recovery": true},
				AccountGroups: []service.AccountGroup{{AccountID: 8241, GroupID: groupID}},
			}
			if meteringCase {
				delete(account.Credentials, "model_mapping")
			}
			if tc.name == "disabled_account" {
				account.Status = service.StatusDisabled
				account.Schedulable = false
			}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			ledger := &compatStreamUsageBillingRepo{}
			gw := service.NewGatewayService(nil, &fakeGroupRepo{group: group}, usage, ledger, nil, nil, nil, nil, cfg,
				snapshot, nil, service.NewBillingService(cfg, nil), &service.RateLimitService{}, nil, nil, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			balance := 100.0
			if tc.name == "negative_balance" {
				balance = -1
			}
			balanceCache := newHandlerInflightCache(balance)
			billing := service.NewBillingCacheService(balanceCache, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			h := &GatewayHandler{gatewayService: gw, billingCacheService: billing, cfg: cfg, maxAccountSwitches: 1,
				concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0)}
			var waiting *passthroughWaitingCache
			if strings.HasPrefix(tc.name, "queued_") {
				waiting = &passthroughWaitingCache{allow: make(chan struct{}), entered: make(chan struct{}), progress: make(chan struct{})}
				h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(waiting), SSEPingFormatClaude, time.Millisecond)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			var flushFailure *passthroughFlushFailure
			if tc.name == "flush_failure" {
				flushFailure = &passthroughFlushFailure{ResponseWriter: c.Writer}
				c.Writer = flushFailure
			}
			ping := make(chan struct{})
			if waiting != nil {
				c.Writer = &passthroughPingWriter{ResponseWriter: c.Writer, ping: ping}
			}
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(wireRequest))
			requestCtx, cancelRequest := context.WithTimeout(c.Request.Context(), 10*time.Second)
			t.Cleanup(cancelRequest)
			c.Request = c.Request.WithContext(context.WithValue(requestCtx, ctxkey.Group, group))
			if tc.name == "client_cancel" {
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				c.Request = c.Request.WithContext(ctx)
				c.Writer = &passthroughCancelWriter{ResponseWriter: c.Writer, cancel: cancel}
			}
			c.Request.Header.Set("Content-Type", "application/json")
			if tc.name == "gzip_payload" {
				c.Request.Header.Set("Content-Encoding", "gzip")
			}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 8242, UserID: 8243, GroupID: &groupID, Group: group, User: &service.User{ID: 8243, Balance: balance}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8243, Concurrency: 1})
			if tc.name == "missing_auth" {
				delete(c.Keys, string(middleware.ContextKeyAPIKey))
			}
			middleware.RejectConflictingRequestFields()(c)
			require.False(t, c.IsAborted())
			if waiting != nil {
				done := make(chan struct{})
				go func() { defer close(done); h.Messages(c) }()
				select {
				case <-waiting.entered:
				case <-time.After(3 * time.Second):
					cancelRequest()
					<-done
					t.Fatal("admission did not wait")
				}
				if tc.name == "queued_compatibility" {
					// The slot remains closed until an actual client write proves the
					// keepalive is live, not buffered until admission succeeds.
					select {
					case <-ping:
					case <-time.After(3 * time.Second):
						close(waiting.allow)
						<-done
						t.Fatal("normal queue keepalive was delayed")
					}
				} else {
					select {
					case <-waiting.progress:
					case <-time.After(3 * time.Second):
						close(waiting.allow)
						<-done
						t.Fatal("queue did not make progress")
					}
					select {
					case <-ping:
						close(waiting.allow)
						<-done
						t.Fatal("passthrough emitted a queue prelude")
					default:
					}
				}
				close(waiting.allow)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("handler did not finish")
				}
			} else {
				h.Messages(c)
			}
			if tc.name == "missing_auth" || tc.name == "disabled_account" || tc.name == "negative_balance" {
				require.GreaterOrEqual(t, rec.Code, 400)
				require.Empty(t, captured, "admission fence must prevent upstream POST")
				require.Empty(t, usage.created)
				ledger.mu.Lock()
				require.Empty(t, ledger.commands)
				ledger.mu.Unlock()
				return
			}
			if flushFailure != nil {
				require.True(t, flushFailure.failed)
				require.Zero(t, flushFailure.writesAfterFailure)
				require.NotEmpty(t, rec.Body.String())
				require.True(t, strings.HasPrefix(responsePayload, rec.Body.String()), "only upstream prefix may be delivered")
				require.Len(t, captured, 1)
				return
			}
			if tc.name == "non_passthrough_guard" || tc.name == "queued_compatibility" {
				require.Contains(t, rec.Body.String(), "stream_protocol_error", "compatibility guard remains active")
				require.NotEqual(t, tc.body, rec.Body.String())
				return
			}
			if tc.name == "client_cancel" {
				select {
				case <-providerStopped:
				case <-time.After(3 * time.Second):
					t.Fatal("upstream was not cancelled")
				}
			}
			ledger.mu.Lock()
			if tc.name == "explicit_zero" || tc.name == "meter_valid_zero" {
				require.Len(t, ledger.commands, 1)
				require.Zero(t, ledger.commands[0].InputTokens)
				require.Zero(t, ledger.commands[0].OutputTokens)
				require.Len(t, usage.created, 1)
			} else if tc.name == "meter_valid_known" {
				require.Len(t, ledger.commands, 1)
				require.Equal(t, 10, ledger.commands[0].InputTokens)
				require.Equal(t, 2, ledger.commands[0].OutputTokens)
				require.Len(t, usage.created, 1)
			} else {
				require.Empty(t, ledger.commands)
				require.Empty(t, usage.created)
			}
			ledger.mu.Unlock()
			if meteringCase {
				reservation := service.InflightReservationFromContext(c.Request.Context())
				require.NotNil(t, reservation, "exercise a real reservation, not a disabled billing fence")
				require.Positive(t, reservation.Amount())
				if strings.HasPrefix(tc.name, "meter_invalid/") {
					require.Equal(t, 1, balanceCache.count(), "unsettled accounting must retain headroom after handler return")
					// Ask for the entire original balance; the retained reservation
					// must prevent the next request from treating it as free money.
					_, err := billing.ReserveInflight(context.Background(), &service.User{ID: 8243}, nil, nil, balance)
					require.ErrorIs(t, err, service.ErrInsufficientBalance)
				} else {
					require.Zero(t, balanceCache.count(), "valid native metering settles and releases headroom")
				}
			}
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, responsePayload, rec.Body.String(), "response payload must be byte exact")
			if tc.name == "gzip_response" {
				require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
			}
			require.Empty(t, rec.Header().Get("Authorization"))
			require.Empty(t, rec.Header().Get("Set-Cookie"))
			require.Len(t, captured, 1, "POST must not be replayed")
			require.Equal(t, wireRequest, <-captured, "request payload must be byte exact, including model")
		})
	}
}
