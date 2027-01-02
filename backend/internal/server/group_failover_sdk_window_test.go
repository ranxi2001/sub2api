//go:build unit

package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// hasSSEComment reports an SSE comment line (keepalive or queue ping) in a body.
func hasSSEComment(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, ":") {
			return true
		}
	}
	return false
}

// Exercise actual TCP ingress/egress, auth, scheduler, Redis leases and billing.
// Cross-group replay carries no timer of its own: a slow but healthy upstream
// is never cut over, and a group only yields to the next one after an explicit
// upstream failure or an existing configured upstream timeout. While the first
// group is silent and another group could still serve the request, the gateway
// withholds its heartbeat so no premature bytes reach the client.
func TestGroupFailoverPythonSDKLiveHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, phase                                   string
		passthrough, realSDK                          bool
		revoke, forwardTimeout, unknownHeader, cancel bool
		wantB                                         bool
	}{
		{name: "native_header_slow_then_502", phase: "header", wantB: true},
		{name: "real_python_sdk", phase: "header", realSDK: true, wantB: true},
		{name: "passthrough_header_slow_then_502", phase: "header", passthrough: true, wantB: true},
		{name: "native_body_slow_then_first_frame_error", phase: "body", wantB: true},
		{name: "passthrough_body_slow_then_first_frame_error", phase: "body", passthrough: true, wantB: true},
		{name: "queued_account_wait_timeout", phase: "queue", wantB: true},
		{name: "failed_account_then_full_queue", phase: "retry_queue", wantB: true},
		{name: "native_slow_first_group_succeeds", phase: "slow_success"},
		{name: "passthrough_slow_first_group_succeeds", phase: "slow_success", passthrough: true},
		{name: "native_terminal_preoutput_budget", phase: "phase_budget"},
		{name: "passthrough_terminal_preoutput_budget", phase: "phase_budget", passthrough: true},
		{name: "native_shared_preoutput_budget", phase: "shared_budget"},
		{name: "passthrough_shared_preoutput_budget", phase: "shared_budget", passthrough: true},
		{name: "native_partial_usage", phase: "usage"},
		{name: "passthrough_partial_usage", phase: "usage", passthrough: true},
		{name: "native_failed_terminal_with_usage", phase: "failed"},
		{name: "passthrough_failed_terminal_with_usage", phase: "failed", passthrough: true},
		{name: "native_dial_failure", phase: "dial", wantB: true},
		{name: "passthrough_dial_failure", phase: "dial", passthrough: true, wantB: true},
		{name: "first_output_timeout", phase: "first_output", wantB: true},
		{name: "revoked_on_reauth", phase: "body", revoke: true},
		{name: "client_cancel", phase: "body", cancel: true},
		{name: "committed_output", phase: "output"},
		{name: "last_group_normal_heartbeat", phase: "healthy"},
		{name: "forwarded_sdk_timeout_ineligible", phase: "eof", forwardTimeout: true},
		{name: "unknown_metadata_ineligible", phase: "eof", unknownHeader: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.realSDK && os.Getenv("SUB2API_TEST_PYTHON") == "" {
				t.Skip("set SUB2API_TEST_PYTHON to a Python with openai installed for the real SDK smoke test")
			}
			const (
				heartbeat    = 1 * time.Second
				slowA        = 1500 * time.Millisecond // past the heartbeat: silence alone must not cut over
				earlyGuard   = 1200 * time.Millisecond // nothing may reach the client before A fails by itself
				queueWait    = 1500 * time.Millisecond
				switchWindow = 4 * time.Second // generous bound for B to start after A's explicit failure
			)
			redisServer := miniredis.RunT(t)
			redisServer.SetTime(time.Now())
			rdb := redis.NewClient(&redis.Options{Addr: redisServer.Addr(), MaxRetries: -1})
			t.Cleanup(func() { _ = rdb.Close() })
			cache := repository.NewConcurrencyCacheWithAPIKeyTTL(rdb, 15, 900, 120)
			keySlots := cache.(service.APIKeyConcurrencyCache)
			slots := service.NewConcurrencyService(cache)
			logCore, logs := observer.New(zap.DebugLevel)
			stop := make(chan struct{})
			stopAll := sync.OnceFunc(func() { close(stop) })
			defer stopAll()
			entered := make(chan int64, 16)
			var aCalls, bCalls atomic.Int32
			aFailed := make(chan time.Time, 1)
			bStarted := make(chan time.Time, 1)
			finishB := make(chan struct{})
			releaseB := sync.OnceFunc(func() { close(finishB) })
			defer releaseB()
			// sleepA waits for the configured slow period unless the request or the test ends.
			sleepA := func(ctx context.Context, d time.Duration) bool {
				timer := time.NewTimer(d)
				defer timer.Stop()
				select {
				case <-timer.C:
					return true
				case <-ctx.Done():
					return false
				case <-stop:
					return false
				}
			}
			retryableFailure := "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_failed\",\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"fixture upstream overload\"}}}\n\n"
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				_ = r.Body.Close()
				var id int64
				_, _ = fmt.Sscanf(r.Header.Get("Authorization"), "Bearer local-fixture-%d", &id)
				entered <- id
				if id == 11 {
					aCalls.Add(1)
					if tc.phase == "retry_queue" {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadGateway)
						_, _ = io.WriteString(w, `{"error":{"type":"server_error","message":"temporary failure"}}`)
						return
					}
					if tc.phase == "eof" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							_ = conn.Close()
						}
						return
					}
					if tc.phase == "header" {
						// Slow headers: the wait alone never triggers a cutover; only the explicit 502 does.
						if !sleepA(r.Context(), slowA) {
							return
						}
						w.Header().Set("Content-Type", "application/json")
						aFailed <- time.Now()
						w.WriteHeader(http.StatusBadGateway)
						_, _ = io.WriteString(w, `{"error":{"type":"server_error","message":"fixture upstream overload"}}`)
						return
					}
					if tc.phase == "body" || tc.phase == "first_output" || tc.phase == "phase_budget" || tc.phase == "shared_budget" || tc.phase == "slow_success" {
						w.Header().Set("Content-Type", "text/event-stream")
						w.(http.Flusher).Flush()
					}
					if tc.phase == "body" && !sleepA(r.Context(), slowA) {
						return
					}
					if tc.phase == "shared_budget" && !sleepA(r.Context(), 300*time.Millisecond) {
						return
					}
					if tc.phase == "body" || tc.phase == "shared_budget" {
						// A retryable first frame after a silent period moves the request to the next group.
						aFailed <- time.Now()
						_, _ = io.WriteString(w, retryableFailure)
						return
					}
					if tc.phase == "slow_success" {
						if !sleepA(r.Context(), slowA) {
							return
						}
						_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"GROUP_A_VISIBLE\"}\n\n")
						w.(http.Flusher).Flush()
						_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"object\":\"response\",\"model\":\"gpt-5.1\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"GROUP_A_VISIBLE\"}]}],\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n")
						return
					}
					if tc.phase == "usage" || tc.phase == "failed" {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
						w.(http.Flusher).Flush()
						if tc.phase == "usage" {
							sleepA(r.Context(), 1800*time.Millisecond)
						} else {
							_, _ = io.WriteString(w, "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_failed\",\"status\":\"failed\",\"error\":{\"code\":\"invalid_request_error\",\"message\":\"fixture upstream failure\"},\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
						}
						return
					}
					if tc.phase == "output" {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"GROUP_A_VISIBLE\"}\n\n")
						w.(http.Flusher).Flush()
						sleepA(r.Context(), 1100*time.Millisecond)
						return
					}
					select {
					case <-r.Context().Done():
					case <-stop:
					}
					return
				}
				if id != 12 {
					t.Errorf("unexpected account %d; a queued account must not be called", id)
				}
				if bCalls.Add(1) == 1 {
					bStarted <- time.Now()
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.phase == "shared_budget" {
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
					case <-stop:
					}
					return
				}
				if tc.phase == "healthy" {
					// The last group has no alternative: its heartbeat is never withheld.
					w.(http.Flusher).Flush()
					if !sleepA(r.Context(), 2*heartbeat) {
						return
					}
				}
				_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_fixture\",\"output_index\":0,\"content_index\":0,\"delta\":\"GROUP_B_VISIBLE\"}\n\n")
				w.(http.Flusher).Flush()
				select {
				case <-finishB:
				case <-stop:
					return
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"object\":\"response\",\"model\":\"gpt-5.1\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"GROUP_B_VISIBLE\"}]}],\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n")
			}))
			t.Cleanup(upstream.Close)
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.DisableOpenAITransportErrorCooldown = true
			cfg.Gateway.StreamKeepaliveInterval = int(heartbeat / time.Second)
			cfg.Concurrency.PingInterval = int(heartbeat / time.Second)
			cfg.Gateway.StreamDataIntervalTimeout = 8
			cfg.Gateway.Scheduling.FallbackWaitTimeout = 8 * time.Second
			cfg.Gateway.Scheduling.FallbackMaxWaiting = 10
			queuedAccount := int64(11)
			if tc.phase == "retry_queue" {
				queuedAccount = 13
			}
			if tc.phase == "queue" || tc.phase == "retry_queue" {
				// The account queue is an existing bounded wait; its timeout is the explicit failure.
				cfg.Gateway.Scheduling.FallbackWaitTimeout = queueWait
				acquired, err := cache.AcquireAccountSlot(context.Background(), queuedAccount, 1, "fixture-other-request")
				require.NoError(t, err)
				require.True(t, acquired)
				t.Cleanup(func() { _ = cache.ReleaseAccountSlot(context.Background(), queuedAccount, "fixture-other-request") })
			}
			cfg.Gateway.OpenAIPassthroughAllowTimeoutHeaders = tc.forwardTimeout
			if tc.phase == "phase_budget" {
				cfg.Gateway.OpenAIPreOutputBudgetSeconds = 1
			} else if tc.phase == "shared_budget" {
				// B (the last group) keeps a normal heartbeat; space it beyond the remaining budget.
				cfg.Gateway.OpenAIPreOutputBudgetSeconds = 2
				cfg.Gateway.StreamKeepaliveInterval = 3
			}
			if tc.phase == "first_output" {
				cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 1
			}
			groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
				1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1},
				2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2},
			}}
			user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100, Concurrency: 1}
			users := &failoverIntegrationUsers{user: user}
			id := int64(1)
			key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-local-sdk-fixture", Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups.groups[1], User: user, ConcurrencyLimit: 1, AllowLongContext: true}
			keyRepo := &failoverIntegrationKeys{key: key, revoke: tc.revoke}
			keys := service.NewAPIKeyService(keyRepo, users, groups, nil, nil, nil, cfg)
			keys.SetGroupPolicy(failoverIntegrationPolicy{})
			keys.SetGroupRouter(failoverIntegrationPolicy{})
			keys.SetConcurrencyService(slots)
			accounts := &failoverIntegrationAccounts{firstAvailable: true, groupAccounts: make(map[int64][]service.Account)}
			for _, group := range []int64{1, 2} {
				baseURL := upstream.URL
				if group == 1 && (tc.phase == "dial" || tc.phase == "healthy") {
					listener, err := net.Listen("tcp", "127.0.0.1:0")
					require.NoError(t, err)
					baseURL = "http://" + listener.Addr().String()
					require.NoError(t, listener.Close())
				}
				accounts.groupAccounts[group] = []service.Account{{ID: group + 10, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{group}, Credentials: map[string]any{"api_key": fmt.Sprintf("local-fixture-%d", group+10), "base_url": baseURL}, Extra: map[string]any{"openai_passthrough": tc.passthrough, "openai_responses_supported": true}}}
			}
			if tc.phase == "retry_queue" {
				a2 := accounts.groupAccounts[1][0]
				a2.ID, a2.Priority = queuedAccount, 2
				a2.Credentials = map[string]any{"api_key": "local-fixture-13", "base_url": upstream.URL}
				accounts.groupAccounts[1] = append(accounts.groupAccounts[1], a2)
			}
			rpm := repository.NewUserRPMCache(rdb)
			billing := service.NewBillingCacheService(nil, users, nil, keyRepo, rpm, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 8)}
			settlement := &failoverAcceptanceBilling{commands: make(chan service.UsageBillingCommand, 8)}
			gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, nil, cfg, nil, slots, service.NewBillingService(cfg, nil), nil, billing, repository.NewHTTPUpstream(cfg), &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := handler.NewOpenAIGatewayHandler(gateway, slots, billing, keys, nil, nil, nil, nil, cfg)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), zap.New(logCore)))
				c.Next()
			})
			router.Use(middleware.Recovery(), middleware.ClientRequestID())
			var correlationIDs []string
			router.Use(func(c *gin.Context) {
				id, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string)
				correlationIDs = append(correlationIDs, id)
				c.Next()
			})
			router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
			router.POST("/v1/responses", h.Responses)
			srv := ProvideHTTPServer(cfg, router, NewLifecycle())
			finished := make(chan struct{})
			admitted := make(chan time.Time, 1)
			ingress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				admitted <- time.Now()
				srv.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(ingress.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingress.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"local SDK fixture","stream":true}`))
			require.NoError(t, err)
			for name, value := range map[string]string{"Authorization": "Bearer " + key.Key, "Content-Type": "application/json", "User-Agent": "AsyncOpenAI/Python 3.76.1", "X-Stainless-Lang": "python", "X-Stainless-Package-Version": "3.76.1", "X-Stainless-Os": "Linux", "X-Stainless-Arch": "x64", "X-Stainless-Runtime": "CPython", "X-Stainless-Runtime-Version": "3.12.0", "X-Stainless-Async": "async:asyncio", "X-Stainless-Retry-Count": "0", "X-Stainless-Read-Timeout": "600"} {
				req.Header.Set(name, value)
			}
			if tc.unknownHeader {
				req.Header.Set("X-Stainless-Unknown", "fixture")
			}
			type outcome struct {
				response *http.Response
				err      error
			}
			response := make(chan outcome, 1)
			started := time.Now()
			var sdkDone chan error
			if tc.realSDK {
				sdkDone = make(chan error, 1)
				go func() {
					cmd := exec.CommandContext(ctx, os.Getenv("SUB2API_TEST_PYTHON"), "testdata/group_failover_python_sdk.py", ingress.URL)
					releaseB()
					output, err := cmd.CombinedOutput()
					if err != nil {
						response <- outcome{err: fmt.Errorf("SDK: %w: %s", err, output)}
						return
					}
					response <- outcome{response: &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(output)))}}
					sdkDone <- nil
				}()
			} else {
				go func() { res, err := ingress.Client().Do(req); response <- outcome{res, err} }()
			}
			if tc.phase == "header" || tc.phase == "body" || tc.phase == "queue" || tc.phase == "slow_success" {
				if tc.phase != "queue" {
					select {
					case <-entered:
					case <-ctx.Done():
						t.Fatal("group A was not reached")
					}
				}
				if tc.cancel {
					cancel()
				} else {
					// A is silent past the heartbeat while another group could still serve
					// the request. Neither a heartbeat nor an early cutover may escape.
					timer := time.NewTimer(earlyGuard)
					select {
					case got := <-response:
						t.Fatalf("early response during silent period: status=%v err=%v", got.response, got.err)
					case <-timer.C:
					}
					timer.Stop()
				}
			}
			var got outcome
			select {
			case got = <-response:
			case <-time.After(12 * time.Second):
				t.Fatal("no downstream response")
			}
			var body string
			if tc.cancel {
				require.Error(t, got.err)
			} else {
				require.NoError(t, got.err)
				defer got.response.Body.Close()
				reader := bufio.NewReader(got.response.Body)
				var prefix strings.Builder
				if tc.phase == "healthy" {
					for !hasSSEComment(prefix.String()) {
						line, err := reader.ReadString('\n')
						require.NoError(t, err)
						prefix.WriteString(line)
					}
					require.NotContains(t, prefix.String(), "GROUP_B_VISIBLE")
					require.Less(t, time.Since(started), 3*heartbeat, "the last group must heartbeat normally")
				}
				if tc.wantB || tc.phase == "healthy" {
					require.Equal(t, http.StatusOK, got.response.StatusCode, "expected a successful second group response")
					for !strings.Contains(prefix.String(), "GROUP_B_VISIBLE") {
						line, err := reader.ReadString('\n')
						require.NoError(t, err, prefix.String())
						prefix.WriteString(line)
					}
					require.NotContains(t, prefix.String(), "response.completed")
					if tc.wantB {
						require.NotContains(t, prefix.String(), ": keepalive")
						// B starts right after A's explicit failure, never on a timer of its own.
						// Process startup and the deliberate upstream delay are not failover time.
						from := <-admitted
						if tc.phase == "header" || tc.phase == "body" {
							select {
							case from = <-aFailed:
							default:
								t.Fatal("B started without a failure from A")
							}
						}
						delay := (<-bStarted).Sub(from)
						require.GreaterOrEqual(t, delay, time.Duration(0), "must not switch before A fails")
						require.Less(t, delay, switchWindow, "B must start promptly after A fails")
					}
					releaseB()
				}
				if tc.phase == "slow_success" {
					for !strings.Contains(prefix.String(), "response.completed") {
						line, err := reader.ReadString('\n')
						require.NoError(t, err, prefix.String())
						prefix.WriteString(line)
					}
				}
				tail, err := io.ReadAll(reader)
				require.NoError(t, err)
				body = prefix.String() + string(tail)
				_ = got.response.Body.Close()
				if tc.revoke {
					require.Equal(t, http.StatusUnauthorized, got.response.StatusCode, body)
				}
				if tc.phase == "phase_budget" || tc.phase == "shared_budget" {
					require.Equal(t, http.StatusGatewayTimeout, got.response.StatusCode, body)
					if tc.phase == "shared_budget" {
						require.Less(t, time.Since(started), 3*time.Second, "B must consume the original hard deadline")
						require.NotContains(t, body, ": keepalive", "no heartbeat before the shared budget expires")
					}
				}
				if tc.phase == "output" {
					require.Contains(t, body, "GROUP_A_VISIBLE")
				}
				if tc.phase == "healthy" {
					require.True(t, hasSSEComment(body), body)
				}
				if tc.phase == "slow_success" {
					require.Contains(t, body, "GROUP_A_VISIBLE")
					require.False(t, hasSSEComment(body), "a silent but replayable first group withholds the heartbeat: %s", body)
				}
				if tc.phase == "failed" {
					require.Equal(t, 2, strings.Count(body, "response.failed"), "one event line and one type field: %s", body)
				}
			}
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not release resources")
			}
			if sdkDone != nil {
				require.NoError(t, <-sdkDone)
			}
			stopAll()
			require.Zero(t, logs.FilterMessage("openai.responses_panic_recovered").Len(), "%+v", logs.All())
			if tc.wantB || tc.phase == "healthy" {
				require.EqualValues(t, 1, bCalls.Load())
				require.Contains(t, body, "GROUP_B_VISIBLE")
				require.GreaterOrEqual(t, keyRepo.reads, 2)
				require.GreaterOrEqual(t, len(correlationIDs), 2)
				for _, id := range correlationIDs {
					require.Equal(t, correlationIDs[0], id)
				}
				select {
				case log := <-usage.logs:
					require.Equal(t, int64(2), *log.GroupID)
				case <-time.After(3 * time.Second):
					t.Fatal("no successful usage settlement")
				}
			} else {
				if tc.phase == "shared_budget" {
					require.EqualValues(t, 1, bCalls.Load(), body)
				} else {
					require.Zero(t, bCalls.Load(), body)
				}
				if tc.phase == "slow_success" {
					// One admission, one settlement at the plain rate: slowness is never billed as a retry.
					require.EqualValues(t, 1, aCalls.Load())
					require.Equal(t, 1, keyRepo.reads, "no re-admission for a slow but successful group")
					select {
					case log := <-usage.logs:
						require.Equal(t, int64(1), *log.GroupID)
						require.InDelta(t, log.TotalCost*log.RateMultiplier, log.ActualCost, 1e-8, "no retry surcharge")
					case <-time.After(3 * time.Second):
						t.Fatal("no successful usage settlement")
					}
					select {
					case cmd := <-settlement.commands:
						require.EqualValues(t, 11, cmd.AccountID, "settled against the slow but successful account")
					case <-time.After(3 * time.Second):
						t.Fatal("no settlement command")
					}
					require.Empty(t, settlement.commands, "exactly one settlement")
				}
				if tc.phase == "usage" || tc.phase == "failed" {
					select {
					case log := <-usage.logs:
						require.Equal(t, int64(1), *log.GroupID)
						require.Equal(t, 3, log.InputTokens)
						require.Equal(t, 1, log.OutputTokens)
					case <-time.After(3 * time.Second):
						t.Fatal("partial usage was not settled")
					}
				}
			}
			if tc.phase == "queue" {
				require.Zero(t, aCalls.Load(), "full account must never be sent a request")
			}
			if tc.phase == "retry_queue" {
				require.EqualValues(t, 1, aCalls.Load())
				require.GreaterOrEqual(t, time.Since(started), queueWait, "try the scheduler's second account before leaving A")
			}
			if tc.phase == "queue" || tc.phase == "retry_queue" {
				require.NoError(t, cache.ReleaseAccountSlot(context.Background(), queuedAccount, "fixture-other-request"))
			}
			counts, err := keySlots.GetAPIKeyConcurrencyBatch(context.Background(), []int64{7})
			require.NoError(t, err)
			require.Zero(t, counts[7])
			userCount, err := cache.GetUserConcurrency(context.Background(), 8)
			require.NoError(t, err)
			require.Zero(t, userCount)
			for _, account := range []int64{11, 12, 13} {
				count, err := cache.GetAccountConcurrency(context.Background(), account)
				require.NoError(t, err)
				require.Zero(t, count)
			}
		})
	}
}
