//go:build unit && issue1077

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/regional/ledger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	ws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type issue1077Repo struct {
	openAIWSFailoverHandlerAccountRepoStub
	stateWrites []int64
}

func (r *issue1077Repo) SetError(_ context.Context, id int64, _ string) error {
	r.stateWrites = append(r.stateWrites, id)
	return nil
}
func (r *issue1077Repo) SetTempUnschedulable(_ context.Context, id int64, _ time.Time, _ string) error {
	r.stateWrites = append(r.stateWrites, id)
	return nil
}
func (r *issue1077Repo) UpdateExtra(context.Context, int64, map[string]any) error { return nil }
func (r *issue1077Repo) UpdateSessionWindow(context.Context, int64, *time.Time, *time.Time, string) error {
	return nil
}

// Records the exact identity used by each durable boundary. A canceled A hold
// cannot be started or completed as B's request.
type issue1077Ledger struct {
	mu                sync.Mutex
	reserved          []ledger.Reservation
	started, canceled []string
	events            []ledger.Event
	cancelErr         error
}

func (l *issue1077Ledger) Reserve(_ context.Context, r ledger.Reservation) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reserved = append(l.reserved, r)
	return true, nil
}
func (l *issue1077Ledger) Start(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.started = append(l.started, id)
	return nil
}
func (l *issue1077Ledger) CancelBeforeStart(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.canceled = append(l.canceled, id)
	return l.cancelErr
}
func (l *issue1077Ledger) Complete(_ context.Context, e ledger.Event) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
	return nil
}

type issue1077HTTPCase struct {
	// Nil preserves the existing accelerated WS fixture and its HTTP-replay guard.
	acceleration, legacyCompatibility *bool

	wantInput                                                                        string
	rejectBeforeSelection                                                            bool
	input                                                                            string
	disableLegacy, disableOwnerBinding                                               bool
	name, refusal, extra, streamFailure                                              string
	turnState                                                                        string
	handshakeState, noEligible, followup                                             bool
	knownUsage                                                                       bool
	before                                                                           []string
	status, switches                                                                 int
	prewarm, metered, cancelFail, cancelClient, committed, failB, wantB, streamQuota bool
}

type issue1077AccountSlot struct {
	accountID int64
	requestID string
}

// Observe the real scheduler's cache boundary, including the identity released
// by the handler after each attempt, without changing the shared fake's defaults.
type issue1077ConcurrencyCache struct {
	*helperConcurrencyCacheStub
	accountAcquired, accountReleased []issue1077AccountSlot
}

func (s *issue1077ConcurrencyCache) AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
	acquired, err := s.helperConcurrencyCacheStub.AcquireAccountSlot(ctx, accountID, maxConcurrency, requestID)
	if acquired && err == nil {
		s.mu.Lock()
		s.accountAcquired = append(s.accountAcquired, issue1077AccountSlot{accountID, requestID})
		s.mu.Unlock()
	}
	return acquired, err
}

func (s *issue1077ConcurrencyCache) ReleaseAccountSlot(ctx context.Context, accountID int64, requestID string) error {
	s.mu.Lock()
	s.accountReleased = append(s.accountReleased, issue1077AccountSlot{accountID, requestID})
	s.mu.Unlock()
	return s.helperConcurrencyCacheStub.ReleaseAccountSlot(ctx, accountID, requestID)
}

// The explicit transport matrix sends ordinary OAuth HTTP requests through the
// same loopback peer as WS. The client refuses every non-fixture destination.
type issue1077HTTPUpstream struct {
	client *http.Client
}

func (u *issue1077HTTPUpstream) Do(r *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	wantToken := map[int64]string{1: "Bearer fixture-A", 2: "Bearer fixture-B"}[accountID]
	if wantToken == "" || r.Header.Get("Authorization") != wantToken {
		return nil, errors.New("fixture account and HTTP credential identity disagree")
	}
	return u.client.Do(r)
}

func (u *issue1077HTTPUpstream) DoWithTLS(r *http.Request, p string, a int64, c int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, a, c)
}

func TestIssue1077HandlerSamePOST(t *testing.T) {
	runIssue1077HandlerSamePOST(t, []issue1077HTTPCase{
		{name: "stream_quota", switches: 1, streamQuota: true},
		{name: "credential", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, wantB: true},
		{name: "quota", status: 429, refusal: `{"error":{"type":"usage_limit_reached"}}`, switches: 1, wantB: true},
		{name: "function", status: 401, refusal: `{"error":{"code":"token_revoked"}}`, extra: `,"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}]`, switches: 1, wantB: true},
		{name: "prewarm", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, prewarm: true, wantB: true},
		{name: "metered", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, metered: true, wantB: true},
		{name: "cancel_hold_unknown", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, metered: true, cancelFail: true},
		{name: "budget_zero", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`},
		{name: "B_rejected", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, failB: true, wantB: true},
		{name: "client_cancel", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, cancelClient: true},
		{name: "committed", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, switches: 1, committed: true},
		{name: "relay", status: 401, refusal: `{"error":{"type":"authentication_error"}}`, switches: 1},
		{name: "bare", status: 401, refusal: `Unauthorized`, switches: 1},
		{name: "proxy", status: 401, refusal: `{"error":{"code":"proxy_authentication_required","type":"authentication_error"}}`, switches: 1},
		{name: "quota_conflict", status: 429, refusal: `{"error":{"code":"rate_limit_exceeded","type":"usage_limit_reached"}}`, switches: 1},
		{name: "bound_vector_store", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, extra: `,"tools":[{"type":"file_search","vector_store_ids":["vs_A"]}]`, switches: 1},
		{name: "bound_container", status: 401, refusal: `{"error":{"code":"invalid_api_key"}}`, extra: `,"tools":[{"type":"code_interpreter","container":"container_A"}]`, switches: 1},
	})
}

// Shared production Responses -> Forward -> disposable HTTP/SSE or WS peer.
func runIssue1077HandlerSamePOST(t *testing.T, cases []issue1077HTTPCase) {
	gin.SetMode(gin.TestMode)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var aHandshakes, bHandshakes, aGenerations, bGenerations atomic.Int32
			var aHTTPPosts, bHTTPPosts, aUpgrades, bUpgrades, invalidTransport atomic.Int32
			var mu sync.Mutex
			var bWire, aWire [][]byte
			var aHeaders, bHeaders http.Header
			var accepted, closed atomic.Int32
			completion := `{"type":"response.completed","response":{"id":"resp_issue1077","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":2}}}`
			if tc.acceleration != nil {
				completion = `{"type":"response.completed","response":{"id":"resp_issue1126_B","created_at":1700000000,"model":"gpt-5.4","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fixture B completed"}]}],"usage":{"input_tokens":7,"output_tokens":2}}}`
			}

			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				isA := r.Header.Get("Authorization") == "Bearer fixture-A"
				upgrade := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
				if upgrade && r.Method == http.MethodGet {
					if isA {
						aUpgrades.Add(1)
					} else {
						bUpgrades.Add(1)
					}
				} else if !upgrade && r.Method == http.MethodPost {
					if isA {
						aHTTPPosts.Add(1)
					} else {
						bHTTPPosts.Add(1)
					}
				} else {
					invalidTransport.Add(1)
				}
				mu.Lock()
				if isA {
					aHeaders = r.Header.Clone()
				} else {
					bHeaders = r.Header.Clone()
				}
				mu.Unlock()
				if tc.handshakeState {
					w.Header().Set("X-Codex-Turn-State", fmt.Sprintf("state-%t", isA))
				}
				if isA {
					aHandshakes.Add(1)
				}
				if tc.acceleration != nil {
					requestID := "req_issue1126_B"
					if isA {
						requestID = "req_issue1126_A"
					}
					w.Header().Set("X-Request-Id", requestID)
				}
				if !upgrade {
					if tc.acceleration == nil || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
						invalidTransport.Add(1)
						http.Error(w, "unexpected fixture HTTP transport", http.StatusBadRequest)
						return
					}
					raw, err := io.ReadAll(r.Body)
					if err != nil {
						invalidTransport.Add(1)
						http.Error(w, "fixture body read failed", http.StatusBadRequest)
						return
					}
					mu.Lock()
					if isA {
						aWire = append(aWire, append([]byte(nil), raw...))
					} else {
						bWire = append(bWire, append([]byte(nil), raw...))
					}
					mu.Unlock()
					if isA {
						if tc.streamFailure != "" {
							aGenerations.Add(1)
							flusher, ok := w.(http.Flusher)
							if !ok {
								invalidTransport.Add(1)
								http.Error(w, "fixture SSE flushing unavailable", http.StatusInternalServerError)
								return
							}
							w.Header().Set("Content-Type", "text/event-stream")
							for _, frame := range append(append([]string(nil), tc.before...), tc.streamFailure) {
								_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", gjson.Get(frame, "type").String(), frame)
								flusher.Flush()
							}
							_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
							return // A really accepted one HTTP generation before its SSE refusal.
						}
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(tc.status)
						_, _ = w.Write([]byte(tc.refusal))
						return // HTTP refusal requires exactly one actual A POST.
					}
					bHandshakes.Add(1)
					bGenerations.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "event: response.completed\ndata: %s\n\ndata: [DONE]\n\n", completion)
					return
				}
				if isA && !tc.streamQuota && tc.streamFailure == "" {
					if tc.cancelClient {
						cancel()
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.refusal))
					return // no upgraded socket: A receives zero prewarm/generation frames
				}
				if !isA {
					bHandshakes.Add(1)
				}
				if tc.failB {
					w.WriteHeader(401)
					_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key"}}`))
					return
				}
				conn, err := ws.Accept(w, r, &ws.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				accepted.Add(1)
				defer conn.CloseNow()
				defer closed.Add(1)
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					if isA && tc.streamFailure != "" {
						aGenerations.Add(1)
						mu.Lock()
						aWire = append(aWire, append([]byte(nil), raw...))
						mu.Unlock()
						for _, frame := range tc.before {
							_ = conn.Write(r.Context(), ws.MessageText, []byte(frame))
						}
						if tc.cancelClient {
							cancel()
						}
						if tc.streamFailure == "close" {
							return
						}
						if tc.streamFailure == "timeout" {
							_, _, _ = conn.Read(r.Context()) // wait for the gateway's bounded read deadline to close the lease
							return
						}
						_ = conn.Write(r.Context(), ws.MessageText, []byte(tc.streamFailure))
						return
					}
					if tc.streamQuota {
						aGenerations.Add(1)
						_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"response.created","response":{"id":"resp_quota1077"}}`))
						_ = conn.Write(r.Context(), ws.MessageText, []byte(`{"type":"error","status_code":429,"error":{"type":"usage_limit_reached","message":"private fixture upstream body"}}`))
						return
					}
					if gjson.GetBytes(raw, "generate").Type != gjson.False {
						bGenerations.Add(1)
						mu.Lock()
						bWire = append(bWire, append([]byte(nil), raw...))
						mu.Unlock()
					}
					response := completion
					if tc.followup {
						output := `[{"type":"function_call","id":"fc_fixture","call_id":"call_fixture","name":"lookup","arguments":"{\"n\":9007199254740993}","status":"completed"}]`
						if bGenerations.Load() > 1 {
							output = `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]`
						}
						response = fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_issue1099_%d","model":"gpt-5.4","status":"completed","output":%s,"usage":{"input_tokens":7,"output_tokens":2}}}`, bGenerations.Load(), output)
					}
					if err := conn.Write(r.Context(), ws.MessageText, []byte(response)); err != nil {
						return
					}
				}
			}))
			t.Cleanup(peer.Close)
			target, err := url.Parse(peer.URL)
			require.NoError(t, err)
			transport := &http.Transport{}
			t.Cleanup(transport.CloseIdleConnections)
			previous := http.DefaultClient
			http.DefaultClient = &http.Client{Transport: incompleteRegionalTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "chatgpt.com" {
					return nil, errors.New("fixture refuses external traffic")
				}
				local := r.Clone(r.Context())
				local.URL.Scheme, local.URL.Host, local.Host = target.Scheme, target.Host, target.Host
				return transport.RoundTrip(local)
			})}
			t.Cleanup(func() { http.DefaultClient = previous })
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Runtime.Role = config.RuntimeRoleGateway
			cfg.Default.RateMultiplier = 1
			cfg.Gateway.OpenAILegacyCompatibilityMode = true
			if tc.disableLegacy {
				cfg.Gateway.OpenAILegacyCompatibilityMode = false
			}
			if tc.legacyCompatibility != nil {
				cfg.Gateway.OpenAILegacyCompatibilityMode = *tc.legacyCompatibility
			}
			cfg.Gateway.DisableEncryptedAgentOwnerBinding = tc.disableOwnerBinding
			cfg.Gateway.OpenAIWS.Enabled, cfg.Gateway.OpenAIWS.OAuthEnabled = true, true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2, cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true, true
			cfg.Gateway.OpenAIWS.PrewarmGenerateEnabled = tc.prewarm
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 2
			groupID := int64(777)
			a := service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID}, Credentials: map[string]any{"access_token": "fixture-A", "chatgpt_account_id": "fixture-account-A"}, Extra: map[string]any{"openai_oauth_responses_websockets_v2_enabled": true, "openai_oauth_responses_websockets_v2_mode": service.OpenAIWSIngressModeCtxPool, "openai_oauth_ws_sse_acceleration": true}}
			if tc.acceleration != nil {
				a.Extra["openai_oauth_ws_sse_acceleration"] = *tc.acceleration
				require.Equal(t, !tc.disableLegacy, cfg.Gateway.OpenAILegacyCompatibilityMode)
				require.True(t, cfg.Gateway.DisableEncryptedAgentOwnerBinding)
			}
			b := a
			b.ID = 2
			b.Priority = 1
			b.Credentials = map[string]any{"access_token": "fixture-B", "chatgpt_account_id": "fixture-account-B"}
			accounts := []service.Account{a, b}
			if tc.noEligible {
				accounts = accounts[:1]
			}
			repo := &issue1077Repo{openAIWSFailoverHandlerAccountRepoStub: openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			meterLedger := &issue1077Ledger{}
			if tc.cancelFail {
				meterLedger.cancelErr = errors.New("cancel ACK unknown")
			}
			var options []service.OpenAIGatewayOption
			if tc.metered {
				options = append(options, service.WithRegionalMetering(&service.RegionalMetering{Ledger: meterLedger, Readiness: func(context.Context) error { return nil }, Admit: func(_ context.Context, k *service.APIKey, a *service.Account, _ []byte) (ledger.Reservation, ledger.Price, error) {
					return ledger.Reservation{RequestID: fmt.Sprintf("same-post-account-%d", a.ID), UserID: k.UserID, APIKeyID: k.ID, AccountID: a.ID, AdmittedAt: time.Now().Add(-time.Millisecond)}, ledger.Price{Model: "gpt-5.4", Input: 1_000_000_000, Output: 2_000_000_000, MaxInput: 1000, MaxOutput: 100}, nil
				}}))
			}
			var up service.HTTPUpstream = &incompleteRegionalHTTP{}
			if tc.acceleration != nil {
				up = &issue1077HTTPUpstream{client: http.DefaultClient}
			}
			slots := &issue1077ConcurrencyCache{helperConcurrencyCacheStub: &helperConcurrencyCacheStub{accountSeq: []bool{true, true, true}, userSeq: []bool{true, true}}}
			concurrency := service.NewConcurrencyService(slots)
			var gatewayConcurrency *service.ConcurrencyService
			if tc.acceleration != nil {
				// A nil scheduler service fabricates Acquired=true with a no-op
				// release. The explicit matrix must acquire real cache slots.
				gatewayConcurrency = concurrency
			}
			gateway := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, nil, cfg, nil, gatewayConcurrency, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), nil, up, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, options...)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			if tc.streamFailure != "" {
				defer func() {
					gateway.CloseOpenAIWSPool()
					require.Eventually(t, func() bool { return closed.Load() == accepted.Load() }, time.Second, time.Millisecond, "all accepted disposable WS leases close, including negatives")
				}()
			}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			h := NewOpenAIGatewayHandler(gateway, concurrency, billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = tc.switches
			key := &service.APIKey{ID: 7772, UserID: 7773, AllowLongContext: true, GroupID: &groupID, User: &service.User{ID: 7773, Status: service.StatusActive}, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive}}
			router := gin.New()
			if tc.streamQuota {
				setupOpsErrorLogTestQueue(t, 4)
				ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
				router.Use(OpsErrorLoggerMiddleware(ops))
			}
			var posts atomic.Int32
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), key)
				subject := middleware.AuthSubject{UserID: key.UserID}
				if tc.acceleration != nil {
					subject.Concurrency = 1 // Exercise a real bounded user slot in the transport matrix.
				}
				c.Set(string(middleware.ContextKeyUser), subject)
				if tc.committed {
					c.Writer.WriteHeaderNow()
				}
			})
			router.POST("/v1/responses", func(c *gin.Context) { posts.Add(1); h.Responses(c) })
			body := `{"model":"gpt-5.4","prompt_cache_key":"fixture1099-cache","input":[{"role":"user","content":"synthetic text"}],"max_output_tokens":10,"stream":true` + tc.extra + `}`
			if tc.input != "" {
				body = `{"model":"gpt-5.4","prompt_cache_key":"fixture1099-cache","input":` + tc.input + `,"max_output_tokens":10,"stream":true` + tc.extra + `}`
			}
			if tc.metered {
				body = `{"model":"gpt-5.4","input":"synthetic text","max_output_tokens":10,"stream":true}`
			}
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Session-Id", "fixture1099-session")
			if tc.turnState != "" {
				request.Header.Set("X-Codex-Turn-State", tc.turnState)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, request)
			func() {
				slots.mu.Lock()
				defer slots.mu.Unlock()
				require.Equal(t, slots.accountAcquireCalls, slots.accountReleaseCalls, "all attempted account slots released")
				if tc.acceleration != nil {
					attempts := 1
					if tc.wantB {
						attempts++
					}
					require.Equal(t, attempts, slots.accountAcquireCalls, "exactly one slot per attempted account")
					require.Len(t, slots.accountAcquired, attempts)
					require.Equal(t, int64(1), slots.accountAcquired[0].accountID, "A owns the first slot")
					if tc.wantB {
						require.Equal(t, int64(2), slots.accountAcquired[1].accountID, "B owns the second slot")
						require.NotEqual(t, slots.accountAcquired[0].requestID, slots.accountAcquired[1].requestID, "A and B have distinct slot leases")
					}
					for _, slot := range slots.accountAcquired {
						require.NotEmpty(t, slot.requestID, "each acquired account slot has a real lease identity")
					}
					require.Equal(t, slots.accountAcquired, slots.accountReleased, "each account releases its own slot exactly once in attempt order")
					require.Equal(t, 1, slots.userAcquireCalls, "one client request owns one user slot")
					require.Equal(t, slots.userAcquireCalls, slots.userReleaseCalls, "the user slot is released")
					require.Equal(t, 1, slots.apiKeyTrackCalls, "one client request tracks one API key slot")
					require.Equal(t, slots.apiKeyTrackCalls, slots.apiKeyReleaseCalls, "API key slots are released")
					require.Equal(t, []int64{key.ID}, slots.apiKeyTrackIDs, "the tracked slot belongs to the client API key")
				}
			}()
			require.EqualValues(t, 1, posts.Load())
			t.Logf("fixture wire result: status=%d A=%d B=%d body=%s", rec.Code, aHandshakes.Load(), bHandshakes.Load(), rec.Body.String())
			if tc.rejectBeforeSelection {
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Contains(t, rec.Body.String(), "previous_response_id is not available for this user")
				require.Zero(t, aHandshakes.Load())
				require.Zero(t, bHandshakes.Load())
				require.Zero(t, aGenerations.Load())
				require.Zero(t, bGenerations.Load())
				require.Empty(t, usage.created)
				return
			}
			if tc.name == "bound_vector_store" || tc.name == "bound_container" {
				require.Zero(t, bHandshakes.Load())
				require.Zero(t, bGenerations.Load())
				return
			}
			require.EqualValues(t, 1, aHandshakes.Load(), "ISSUE1077_HANDLER_SAME_POST")
			if tc.streamQuota {
				require.EqualValues(t, 1, aGenerations.Load())
				require.Zero(t, bHandshakes.Load(), "sent quota request cannot replay")
				require.Equal(t, 200, rec.Code)
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.failed"`))
				require.NotContains(t, rec.Body.String(), `"type":"error"`)
				require.NotContains(t, rec.Body.String(), "private fixture")
				require.Equal(t, int64(1), OpsErrorLogQueueLength())
				job := <-opsErrorLogQueue
				require.Equal(t, 429, job.entry.StatusCode)
				require.Equal(t, "upstream_transport", job.entry.ErrorSource)
				require.Equal(t, "provider", job.entry.ErrorOwner)
				require.Nil(t, job.entry.UpstreamStatusCode, "WS semantic 429 is not an HTTP handshake status")
				require.Equal(t, int64(200), gjson.Get(job.entry.ErrorBody, "error.wire_status").Int())
				require.Equal(t, int64(429), gjson.Get(job.entry.ErrorBody, "error.status").Int())
				return
			}
			if tc.wantB {
				require.EqualValues(t, 1, bHandshakes.Load(), "ISSUE1077_HANDLER_SAME_POST ISSUE1099_SAME_POST: B must be reached in the original POST")
			}
			if tc.acceleration != nil {
				require.Zero(t, invalidTransport.Load())
				wantBAttempts := int32(0)
				if tc.wantB {
					wantBAttempts = 1
				}
				if *tc.acceleration {
					require.EqualValues(t, 1, aUpgrades.Load(), "A refusal is an actual WS Upgrade response")
					require.Equal(t, wantBAttempts, bUpgrades.Load(), "B must use accelerated WS when replay is allowed")
					require.Zero(t, aHTTPPosts.Load(), "401/429 must not fall back to same-account HTTP")
					require.Zero(t, bHTTPPosts.Load(), "B must not silently fall back to HTTP")
				} else {
					require.EqualValues(t, 1, aHTTPPosts.Load(), "HTTP refusal requires one actual A POST")
					require.Equal(t, wantBAttempts, bHTTPPosts.Load(), "only safe replay sends B one HTTP POST")
					require.Zero(t, aUpgrades.Load(), "acceleration off must never dial A WS")
					require.Zero(t, bUpgrades.Load(), "acceleration off must never dial B WS")
				}
				if tc.status == http.StatusUnauthorized && tc.name != "unknown_401_no_replay" {
					require.Equal(t, []int64{1}, repo.stateWrites, "A credential state changes exactly once; B is untouched")
				} else if tc.status == http.StatusTooManyRequests {
					require.Equal(t, []int64{1}, repo.rateLimitedIDs, "A quota state changes exactly once; B is untouched")
					require.Empty(t, repo.stateWrites, "quota refusal must not become a credential error")
					require.NotNil(t, repo.accounts[0].RateLimitResetAt)
					require.Greater(t, time.Until(*repo.accounts[0].RateLimitResetAt), 4*time.Minute, "quota reset survives either transport")
				}
				mu.Lock()
				if !*tc.acceleration || tc.streamFailure != "" {
					require.Len(t, aWire, 1)
					require.JSONEq(t, tc.wantInput, gjson.GetBytes(aWire[0], "input").Raw, "A receives the complete history before refusal")
				}
				mu.Unlock()
			}
			if tc.streamFailure != "" {
				require.EqualValues(t, 1, aGenerations.Load())
				if !tc.cancelClient && strings.Contains(tc.streamFailure, "usage_limit_reached") {
					require.Contains(t, repo.rateLimitedIDs, int64(1), "ISSUE1099_COOLDOWN: both error envelope forms cool A")
					if strings.Contains(tc.streamFailure, "resets_in_seconds") {
						require.Greater(t, time.Until(*repo.accounts[0].RateLimitResetAt), 4*time.Minute, "nested quota reset must survive normalization")
					}
				}
			} else {
				require.Zero(t, aGenerations.Load(), "A handshake refusal receives zero generation/prewarm frames")
			}
			if !tc.wantB {
				if tc.acceleration != nil {
					require.NotContains(t, rec.Body.String(), `"type":"response.completed"`)
					require.Empty(t, usage.created, "no fabricated usage for a rejected attempt with unknown consumption")
					if tc.name == "unknown_401_no_replay" {
						require.Empty(t, repo.stateWrites, "unknown 401 must not mark selected credentials")
						require.Empty(t, repo.rateLimitedIDs)
					}
					if tc.name == "delivered_no_replay" {
						require.Contains(t, rec.Body.String(), "already delivered")
					}
				}
				if tc.streamFailure != "" {
					require.Zero(t, bGenerations.Load(), "unsafe or exhausted POST cannot submit B")
					if !tc.cancelClient {
						terminal := strings.Count(rec.Body.String(), `"type":"response.failed"`)
						if rec.Code >= 400 {
							terminal++
						}
						require.Equal(t, 1, terminal, "failure must have one terminal")
						if rec.Code >= 400 {
							require.Contains(t, rec.Header().Get("Content-Type"), "application/json", "uncommitted failure must have matching wire format")
							require.Empty(t, rec.Header().Get("X-Accel-Buffering"), "JSON failures must not retain prepared streaming headers")
						}
					}
				}
				if tc.name == "relay" || tc.name == "bare" || tc.name == "proxy" {
					require.Empty(t, repo.stateWrites, "relay/proxy refusal must not mutate selected credential state")
				}
				if tc.metered && tc.streamFailure != "" {
					require.Len(t, meterLedger.reserved, 1)
					require.Equal(t, []string{"same-post-account-1"}, meterLedger.started, "regional negative must actually submit A")
					require.Empty(t, meterLedger.canceled, "a sent attempt cannot be certified unsent")
					require.Empty(t, meterLedger.events, "unknown final usage retains the hold")
					require.Empty(t, usage.created, "no fabricated zero usage")
				}
				if tc.metered && tc.streamFailure == "" {
					require.Len(t, meterLedger.reserved, 1)
					require.Equal(t, []string{"same-post-account-1"}, meterLedger.canceled)
					require.Empty(t, meterLedger.started)
					require.Empty(t, meterLedger.events)
				}
				require.Zero(t, bHandshakes.Load(), "unsafe/budget-limited request must not reach B")
				require.Zero(t, bGenerations.Load())
				return
			}
			require.EqualValues(t, 1, bHandshakes.Load(), "ISSUE1077_HANDLER_SAME_POST ISSUE1099_SAME_POST: B must be reached in the original POST")
			if tc.status == 401 {
				require.Contains(t, repo.stateWrites, int64(1), "explicit credential rejection applies the existing account policy")
			}
			if tc.failB {
				require.Zero(t, bGenerations.Load())
				return
			}
			require.EqualValues(t, 1, bGenerations.Load())
			require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.completed"`))
			require.NotContains(t, rec.Body.String(), "response.failed")
			if tc.acceleration != nil {
				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
				require.NotContains(t, rec.Body.String(), `"type":"error"`)
				require.NotContains(t, rec.Body.String(), "token_invalidated")
				require.NotContains(t, rec.Body.String(), "usage_limit_reached")
				require.NotContains(t, rec.Body.String(), "codex.rate_limits")
				var completed []string
				for _, line := range strings.Split(rec.Body.String(), "\n") {
					if data := strings.TrimSpace(strings.TrimPrefix(line, "data:")); strings.HasPrefix(line, "data:") && gjson.Get(data, "type").String() == "response.completed" {
						completed = append(completed, data)
					}
				}
				require.Len(t, completed, 1, "exactly one B success terminal in the original POST")
				require.JSONEq(t, completion, completed[0], "B output and usage survive both transports")
				// A completed historical lookup is input, never a new client tool invocation.
				for _, line := range strings.Split(rec.Body.String(), "\n") {
					if !strings.HasPrefix(line, "data:") {
						continue
					}
					data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
					require.NotEqual(t, "function_call", gjson.Get(data, "item.type").String())
					require.NotContains(t, gjson.Get(data, "type").String(), "function_call_arguments")
					for _, item := range gjson.Get(data, "response.output").Array() {
						require.NotEqual(t, "function_call", item.Get("type").String(), "completed historical tool must not execute again")
					}
				}
			}
			if tc.streamFailure != "" {
				require.NotContains(t, rec.Body.String(), "codex.rate_limits", "A control metadata must stay private")
				if tc.handshakeState {
					require.Equal(t, "state-false", rec.Header().Get("X-Codex-Turn-State"), "only B handshake state may be delivered")
				}
			}
			mu.Lock()
			require.Len(t, bWire, 1)
			if tc.acceleration != nil {
				require.Equal(t, "Bearer fixture-A", aHeaders.Get("Authorization"))
				require.Equal(t, "Bearer fixture-B", bHeaders.Get("Authorization"))
				require.Equal(t, "fixture-account-A", aHeaders.Get("Chatgpt-Account-Id"))
				require.Equal(t, "fixture-account-B", bHeaders.Get("Chatgpt-Account-Id"))
				if *tc.acceleration {
					if tc.streamFailure == "" {
						require.Empty(t, aWire, "refused WS Upgrade receives zero response.create frames")
					}
					require.Equal(t, "response.create", gjson.GetBytes(bWire[0], "type").String())
				} else {
					require.Len(t, aWire, 1)
					require.JSONEq(t, tc.wantInput, gjson.GetBytes(aWire[0], "input").Raw, "HTTP A POST preserves complete history too")
					require.False(t, gjson.GetBytes(bWire[0], "type").Exists(), "HTTP body is a Responses request, not a WS frame")
				}
			}
			if tc.streamFailure != "" && (tc.acceleration == nil || *tc.acceleration) {
				require.Len(t, aWire, 1)
				require.Empty(t, bHeaders.Get("X-Codex-Turn-State"), "B must not inherit A handshake state")
				require.NotEqual(t, aHeaders.Get("Session-Id"), bHeaders.Get("Session-Id"), "account identity namespaces differ")
				require.NotEqual(t, gjson.GetBytes(aWire[0], "prompt_cache_key").String(), gjson.GetBytes(bWire[0], "prompt_cache_key").String(), "cache namespaces differ")
			}
			require.Len(t, bWire, 1)
			if tc.metered {
				require.Equal(t, "synthetic text", gjson.GetBytes(bWire[0], "input.0.content").String())
			} else {
				wantInput := gjson.Get(body, "input").Raw
				if tc.wantInput != "" {
					wantInput = tc.wantInput
				}
				require.JSONEq(t, wantInput, gjson.GetBytes(bWire[0], "input").Raw)
			}
			if tc.extra != "" {
				if instructions := gjson.Get(body, "instructions"); instructions.Exists() {
					require.Equal(t, instructions.String(), gjson.GetBytes(bWire[0], "instructions").String())
				} else {
					require.NotEmpty(t, gjson.GetBytes(bWire[0], "instructions").String(), "Codex adds its default instructions when omitted")
				}
				require.JSONEq(t, gjson.Get(body, "tools").Raw, gjson.GetBytes(bWire[0], "tools").Raw)
			}
			mu.Unlock()
			if tc.metered {
				require.Len(t, meterLedger.reserved, 2)
				require.Equal(t, []string{"same-post-account-1"}, meterLedger.canceled)
				require.Equal(t, []string{"same-post-account-2"}, meterLedger.started)
				require.Len(t, meterLedger.events, 1, "B settles exactly once")
				require.Equal(t, "same-post-account-2", meterLedger.events[0].Usage.EventID)
				require.Equal(t, int64(2), meterLedger.events[0].Usage.AccountID)
				require.Equal(t, int64(7), meterLedger.events[0].InputTokens)
				require.Equal(t, int64(2), meterLedger.events[0].OutputTokens)
				require.Equal(t, int64(2), meterLedger.reserved[1].AccountID)
				require.Empty(t, usage.created, "legacy usage must not double-bill a metered result")
			} else {
				if tc.knownUsage {
					select {
					case log := <-usage.created:
						require.Equal(t, int64(1), log.AccountID, "known A usage must survive the actual RecordUsage path")
						require.Equal(t, 3, log.InputTokens)
						require.Equal(t, 1, log.OutputTokens)
					case <-time.After(3 * time.Second):
						t.Fatal("missing A known usage")
					}
				}
				select {
				case log := <-usage.created:
					require.Equal(t, int64(2), log.AccountID)
					require.Equal(t, 7, log.InputTokens)
					require.Equal(t, 2, log.OutputTokens)
					if tc.acceleration != nil {
						require.Equal(t, key.ID, log.APIKeyID)
						require.Equal(t, key.UserID, log.UserID)
						wantRequestID := "req_issue1126_B"
						if *tc.acceleration {
							wantRequestID = "resp_issue1126_B"
						}
						require.Equal(t, wantRequestID, log.RequestID, "usage belongs to the successful B attempt")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missing B usage")
				}
				require.Empty(t, usage.created, "each known attempt must create usage exactly once; unknown A has no row")
			}
			if tc.followup {
				followBody := `{"model":"gpt-5.4","stream":true,"instructions":"fixture instruction","tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"n":{"type":"integer","maximum":9007199254740993}}}}],"input":[{"role":"user","content":"synthetic text"},{"type":"function_call","call_id":"call_fixture","name":"lookup","arguments":"{\"n\":9007199254740993}","status":"completed"},{"type":"function_call_output","call_id":"call_fixture","output":"fixture result"}]}`
				followReq := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", strings.NewReader(followBody))
				followReq.Header = request.Header.Clone()
				followRec := httptest.NewRecorder()
				router.ServeHTTP(followRec, followReq)
				require.Contains(t, followRec.Body.String(), `"type":"response.completed"`, "next tool turn must complete on B")
				require.NotContains(t, followRec.Body.String(), "response.failed")
				require.EqualValues(t, 2, posts.Load())
				require.EqualValues(t, 1, aGenerations.Load())
				require.EqualValues(t, 2, bGenerations.Load(), "one submit for each actual B turn")
				mu.Lock()
				require.Len(t, bWire, 2)
				require.Equal(t, "fc_fixture", gjson.GetBytes(bWire[1], "input.1.call_id").String(), "Codex normalizes legacy function call IDs")
				require.Equal(t, "fc_fixture", gjson.GetBytes(bWire[1], "input.2.call_id").String(), "tool output must retain the same normalized call identity")
				require.Equal(t, "fixture result", gjson.GetBytes(bWire[1], "input.2.output").String())
				require.Equal(t, "9007199254740993", gjson.GetBytes(bWire[1], "tools.0.parameters.properties.n.maximum").Raw)
				mu.Unlock()
				select {
				case log := <-usage.created:
					require.Equal(t, int64(2), log.AccountID)
				case <-time.After(3 * time.Second):
					t.Fatal("missing tool-turn usage")
				}
				require.Empty(t, usage.created)
				slots.mu.Lock()
				require.Equal(t, slots.accountAcquireCalls, slots.accountReleaseCalls, "tool-turn slots released")
				slots.mu.Unlock()
			}
			gateway.CloseOpenAIWSPool()
			if tc.acceleration != nil {
				wantClosed := bUpgrades.Load()
				if tc.streamFailure != "" {
					wantClosed += aUpgrades.Load()
				}
				require.Equal(t, wantClosed, accepted.Load(), "only successful Upgrades open disposable WS leases")
				require.Eventually(t, func() bool { return closed.Load() == accepted.Load() }, time.Second, time.Millisecond, "accepted WS leases are released; refused Upgrade and HTTP open no lease")
			}
			if tc.streamFailure == "" {
				return
			}
			require.Eventually(t, func() bool { return closed.Load() == accepted.Load() }, time.Second, time.Millisecond, "all accepted disposable WS leases close")
		})
	}
}

type issue1077BridgeHTTP struct {
	service.HTTPUpstream
	mu       sync.Mutex
	accounts []int64
	bodies   [][]byte
	control  string
	onSecond func(context.Context)
}

func (u *issue1077BridgeHTTP) Do(r *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.accounts = append(u.accounts, accountID)
	u.bodies = append(u.bodies, append([]byte(nil), raw...))
	if len(u.accounts) == 2 {
		if u.onSecond != nil {
			u.onSecond(r.Context())
		}
		if u.control == "after_output" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" + "data: {\"type\":\"error\",\"status_code\":401,\"error\":{\"code\":\"invalid_api_key\",\"type\":\"authentication_error\"}}\n\n"))}, nil
		}
		refusal := `{"error":{"code":"invalid_api_key","type":"authentication_error"}}`
		if u.control == "relay" {
			refusal = `{"error":{"type":"authentication_error"}}`
		}
		return &http.Response{StatusCode: 401, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(refusal))}, nil
	}
	id := "resp_first1077"
	output := `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first-ok"}]},{"type":"function_call","call_id":"call1077","name":"lookup","arguments":"{}","status":"completed"}]`
	if len(u.accounts) > 2 {
		id = "resp_second1077"
		output = `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"second-ok"}]}]`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(`data: {"type":"response.completed","response":{"id":"` + id + `","status":"completed","output":` + output + `,"usage":{"input_tokens":7,"output_tokens":2}}}` + "\n\n"))}, nil
}
func (u *issue1077BridgeHTTP) DoWithTLS(r *http.Request, p string, a int64, c int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, a, c)
}

func TestIssue1077HandlerBridgeLater401(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		for _, control := range []string{"success", "bound_tool", "bound_reference", "orphan_tool", "after_output", "cancel", "relay"} {
			t.Run(fmt.Sprintf("automatic=%v/%s", automatic, control), func(t *testing.T) {
				up := &issue1077BridgeHTTP{control: control}
				repo := &issue1077Repo{}
				headers := http.Header{"Session-Id": {"fixture-bridge1077"}}
				h := newOpenAIWSPassthroughHandlerHarnessWithKey(t, "http://fixture.invalid", headers,
					map[string]string{service.SettingKeyCyberSessionBlockEnabled: "false", service.SettingKeyOpenAI400OmitEncryptedHistoryEnabled: "false", service.SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "false"}, nil,
					func(k *service.APIKey) { k.AllowLongContext = true },
					func(a *service.Account, cfg *config.Config, transport *service.HTTPUpstream, ar *service.AccountRepository) {
						a.ID = 1
						a.Priority = 0
						a.Type = service.AccountTypeOAuth
						a.Credentials = map[string]any{"access_token": "fixture-A"}
						a.Extra = map[string]any{"openai_oauth_responses_websockets_v2_enabled": true, "openai_oauth_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge}
						if automatic {
							a.Extra["openai_oauth_responses_websockets_v2_mode"] = service.OpenAIWSIngressModeCtxPool
						}
						cfg.Gateway.OpenAIWS.OAuthEnabled = true
						cfg.Gateway.OpenAILegacyCompatibilityMode = true
						cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
						cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
						cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = 15 << 20
						cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 64 << 20
						cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 30
						cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 30
						cfg.Gateway.MaxAccountSwitches = 1
						b := *a
						b.ID = 2
						b.Priority = 1
						b.Credentials = map[string]any{"access_token": "fixture-B"}
						repo.accounts = []service.Account{*a, b}
						*ar = repo
						*transport = up
					})
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				text := "first"
				if automatic {
					text = strings.Repeat("x", 24<<20)
				}
				first, _ := json.Marshal(map[string]any{"type": "response.create", "model": "gpt-5.4", "input": []any{map[string]any{"role": "user", "content": text}}, "tools": []any{map[string]any{"type": "function", "name": "lookup", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}}})
				if control == "bound_tool" {
					var value map[string]any
					require.NoError(t, json.Unmarshal(first, &value))
					value["tools"] = []any{map[string]any{"type": "file_search", "vector_store_ids": []string{"vs_A"}}}
					first, _ = json.Marshal(value)
				}
				require.NoError(t, h.clientConn.Write(ctx, ws.MessageText, first))
				readCompleted := func(id string) {
					for i := 0; i < 10; i++ {
						_, raw, err := h.clientConn.Read(ctx)
						require.NoError(t, err, "ISSUE1077_BRIDGE_LATER_401")
						require.NotEqual(t, "error", gjson.GetBytes(raw, "type").String(), string(raw))
						if gjson.GetBytes(raw, "type").String() == "response.completed" {
							require.Equal(t, id, gjson.GetBytes(raw, "response.id").String())
							return
						}
					}
					t.Fatal("missing completion")
				}
				readCompleted("resp_first1077")
				second := `{"type":"response.create","model":"gpt-5.4","previous_response_id":"resp_first1077","input":[{"type":"function_call_output","call_id":"call1077","output":"second"}]}`
				if control == "orphan_tool" {
					second = strings.ReplaceAll(second, "call1077", "missing_call")
				}
				if control == "bound_reference" {
					second = `{"type":"response.create","model":"gpt-5.4","previous_response_id":"resp_first1077","input":[{"type":"item_reference","id":"private_A"},{"role":"user","content":"second"}]}`
				}
				if control == "cancel" {
					reached := make(chan struct{})
					up.mu.Lock()
					up.onSecond = func(upstream context.Context) { close(reached); <-upstream.Done() }
					up.mu.Unlock()
					require.NoError(t, h.clientConn.Write(ctx, ws.MessageText, []byte(second)))
					select {
					case <-reached:
					case <-ctx.Done():
						t.Fatal("second HTTP request not reached")
					}
					_ = h.clientConn.CloseNow()
				} else {
					require.NoError(t, h.clientConn.Write(ctx, ws.MessageText, []byte(second)))
					if control == "success" {
						readCompleted("resp_second1077")
					} else {
						failed := false
						for i := 0; i < 10; i++ {
							_, raw, err := h.clientConn.Read(ctx)
							if err != nil {
								failed = true
								break
							}
							kind := gjson.GetBytes(raw, "type").String()
							require.NotEqual(t, "response.completed", kind, "unsafe second turn must never complete on B")
							if kind == "error" || kind == "response.failed" {
								failed = true
								break
							}
						}
						require.True(t, failed, "unsafe continuation must be explicitly refused")
					}
				}
				issue600Finish(t, h, headers)
				if control == "cancel" {
					require.Zero(t, h.requestLogs.FilterMessage("openai.websocket_current_turn_failover_retry").Len(), "departed client must not prepare a current-turn retry")
				}
				up.mu.Lock()
				defer up.mu.Unlock()
				if control != "success" {
					require.NotContains(t, up.accounts, int64(2), "bound/tool/output/canceled/relay request cannot reach B")
					require.LessOrEqual(t, len(up.accounts), 2)
					return
				}
				require.Equal(t, []int64{1, 1, 2}, up.accounts, "only current turn may execute on B once")
				require.False(t, gjson.GetBytes(up.bodies[2], "previous_response_id").Exists())
				require.JSONEq(t, gjson.GetBytes(first, "tools").Raw, gjson.GetBytes(up.bodies[2], "tools").Raw, "B must receive the original client function declarations")
				input := gjson.GetBytes(up.bodies[2], "input").Array()
				require.Len(t, input, 4)
				require.Equal(t, text, input[0].Get("content").String())
				require.Equal(t, "assistant", input[1].Get("role").String())
				require.Equal(t, "function_call", input[2].Get("type").String())
				require.Equal(t, "function_call_output", input[3].Get("type").String())
				require.Equal(t, "call1077", input[2].Get("call_id").String())
				require.Equal(t, "call1077", input[3].Get("call_id").String())
			})
		}
	}
}
