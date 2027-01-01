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

// Exercise actual TCP ingress/egress, auth, scheduler, Redis leases and billing.
// The short window is injected through the public request state, not by a new
// production setting or a fake transport which bypasses failure observation.
func TestGroupFailoverPythonSDKLiveHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, phase                                   string
		passthrough, realSDK                          bool
		revoke, forwardTimeout, unknownHeader, cancel bool
		wantB                                         bool
	}{
		{name: "native_header_wait", phase: "header", wantB: true},
		{name: "real_python_sdk", phase: "header", realSDK: true, wantB: true},
		{name: "passthrough_header_wait", phase: "header", passthrough: true, wantB: true},
		{name: "native_body_wait", phase: "body", wantB: true},
		{name: "queued_account", phase: "queue", wantB: true},
		{name: "native_terminal_preoutput_budget", phase: "phase_budget"},
		{name: "passthrough_terminal_preoutput_budget", phase: "phase_budget", passthrough: true},
		{name: "native_shared_preoutput_budget", phase: "shared_budget"},
		{name: "passthrough_shared_preoutput_budget", phase: "shared_budget", passthrough: true},
		{name: "native_partial_usage", phase: "usage"},
		{name: "passthrough_partial_usage", phase: "usage", passthrough: true},
		{name: "native_failed_terminal_with_usage", phase: "failed"},
		{name: "passthrough_failed_terminal_with_usage", phase: "failed", passthrough: true},
		{name: "passthrough_body_wait", phase: "body", passthrough: true, wantB: true},
		{name: "native_dial_failure", phase: "dial", wantB: true},
		{name: "passthrough_dial_failure", phase: "dial", passthrough: true, wantB: true},
		{name: "first_output_budget_exhausted", phase: "first_output", wantB: true},
		{name: "revoked_on_reauth", phase: "body", revoke: true},
		{name: "client_cancel", phase: "body", cancel: true},
		{name: "committed_output", phase: "output"},
		{name: "healthy_last_group_after_expiry", phase: "healthy"},
		{name: "forwarded_sdk_timeout_ineligible", phase: "eof", forwardTimeout: true},
		{name: "unknown_metadata_ineligible", phase: "eof", unknownHeader: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.realSDK && os.Getenv("SUB2API_TEST_PYTHON") == "" {
				t.Skip("set SUB2API_TEST_PYTHON to a Python with openai installed for the real SDK smoke test")
			}
			const window = 2800 * time.Millisecond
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
			aCanceled, bStarted := make(chan time.Time, 1), make(chan time.Time, 1)
			finishB := make(chan struct{})
			releaseB := sync.OnceFunc(func() { close(finishB) })
			defer releaseB()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				_ = r.Body.Close()
				var id int64
				_, _ = fmt.Sscanf(r.Header.Get("Authorization"), "Bearer local-fixture-%d", &id)
				entered <- id
				if id == 11 {
					aCalls.Add(1)
					if tc.phase == "eof" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							_ = conn.Close()
						}
						return
					}
					if tc.phase == "body" || tc.phase == "first_output" || tc.phase == "phase_budget" || tc.phase == "shared_budget" {
						w.Header().Set("Content-Type", "text/event-stream")
						w.(http.Flusher).Flush()
					}
					if tc.phase == "usage" || tc.phase == "failed" {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
						w.(http.Flusher).Flush()
						if tc.phase == "usage" {
							timer := time.NewTimer(1800 * time.Millisecond)
							defer timer.Stop()
							select {
							case <-timer.C:
							case <-r.Context().Done():
								return
							case <-stop:
								return
							}
						} else {
							_, _ = io.WriteString(w, "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_failed\",\"status\":\"failed\",\"error\":{\"code\":\"invalid_request_error\",\"message\":\"fixture upstream failure\"},\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n")
						}
						return
					}
					if tc.phase == "output" {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"GROUP_A_VISIBLE\"}\n\n")
						w.(http.Flusher).Flush()
						timer := time.NewTimer(1100 * time.Millisecond)
						defer timer.Stop()
						select {
						case <-timer.C:
						case <-stop:
						case <-r.Context().Done():
						}
						return
					}
					select {
					case <-r.Context().Done():
						select {
						case aCanceled <- time.Now():
						default:
						}
					case <-stop:
					}
					return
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
					// Last group can remain healthy beyond the bounded silent window.
					w.(http.Flusher).Flush()
					timer := time.NewTimer(window + 3*time.Second)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-stop:
						return
					case <-r.Context().Done():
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
			cfg.Gateway.StreamKeepaliveInterval = 1
			cfg.Concurrency.PingInterval = 1
			cfg.Gateway.StreamDataIntervalTimeout = 8
			cfg.Gateway.Scheduling.FallbackWaitTimeout = 8 * time.Second
			cfg.Gateway.Scheduling.FallbackMaxWaiting = 10
			if tc.phase == "queue" {
				acquired, err := cache.AcquireAccountSlot(context.Background(), 11, 1, "fixture-other-request")
				require.NoError(t, err)
				require.True(t, acquired)
				t.Cleanup(func() { _ = cache.ReleaseAccountSlot(context.Background(), 11, "fixture-other-request") })
			}
			cfg.Gateway.OpenAIPassthroughAllowTimeoutHeaders = tc.forwardTimeout
			if tc.phase == "phase_budget" {
				cfg.Gateway.OpenAIPreOutputBudgetSeconds = 1
			} else if tc.phase == "shared_budget" {
				cfg.Gateway.OpenAIPreOutputBudgetSeconds = 2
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
			router.POST("/v1/responses", func(c *gin.Context) {
				state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
				state.StartResponseWindow(c.Request.Context(), window)
				h.Responses(c)
			})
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
			if tc.phase == "header" || tc.phase == "body" || tc.phase == "first_output" || tc.phase == "queue" {
				if tc.phase != "queue" {
					select {
					case <-entered:
					case <-ctx.Done():
						t.Fatal("group A was not reached")
					}
				}
				if tc.cancel {
					cancel()
				} else if tc.phase != "first_output" {
					// A remains hung beyond the first 1s heartbeat. No downstream
					// headers may escape before the 1.4s group cutover.
					timer := time.NewTimer(1150 * time.Millisecond)
					select {
					case got := <-response:
						t.Fatalf("early response during silent window: status=%v err=%v", got.response, got.err)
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
			if tc.phase == "header" || tc.phase == "body" {
				select {
				case canceled := <-aCanceled:
					// Measure the gateway, not interpreter startup or SDK teardown.
					started = <-admitted
					elapsed := canceled.Sub(started)
					t.Logf("A canceled %v after HTTP ingress", elapsed)
					require.Less(t, elapsed, window, "A must be canceled before the global window is exhausted")
				case <-time.After(time.Second):
					t.Fatal("A was not canceled before cleanup")
				}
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
					for !strings.Contains(prefix.String(), ":") {
						line, err := reader.ReadString('\n')
						require.NoError(t, err)
						prefix.WriteString(line)
					}
					require.NotContains(t, prefix.String(), "GROUP_B_VISIBLE")
					require.Less(t, time.Since(started), window+2*time.Second, "heartbeat must resume while B is still waiting")
				}
				if tc.wantB || tc.phase == "healthy" {
					for !strings.Contains(prefix.String(), "GROUP_B_VISIBLE") {
						line, err := reader.ReadString('\n')
						require.NoError(t, err, prefix.String())
						prefix.WriteString(line)
					}
					require.NotContains(t, prefix.String(), "response.completed")
					if tc.wantB {
						require.NotContains(t, prefix.String(), ": keepalive")
						if tc.realSDK { // CombinedOutput also waits for the Python process to exit.
							require.Less(t, (<-bStarted).Sub(started), window, "B must start within the shared window")
						} else {
							require.Less(t, time.Since(started), window+time.Second, "B must start within the shared window")
						}
					}
					releaseB()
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
					}
				}
				if tc.phase == "output" {
					require.Contains(t, body, "GROUP_A_VISIBLE")
				}
				if tc.phase == "healthy" {
					require.Contains(t, body, ":")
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
				require.NoError(t, cache.ReleaseAccountSlot(context.Background(), 11, "fixture-other-request"))
			}
			counts, err := keySlots.GetAPIKeyConcurrencyBatch(context.Background(), []int64{7})
			require.NoError(t, err)
			require.Zero(t, counts[7])
			userCount, err := cache.GetUserConcurrency(context.Background(), 8)
			require.NoError(t, err)
			require.Zero(t, userCount)
			for _, account := range []int64{11, 12} {
				count, err := cache.GetAccountConcurrency(context.Background(), account)
				require.NoError(t, err)
				require.Zero(t, count)
			}
		})
	}
}
