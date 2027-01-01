//go:build unit

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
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

type failoverIntegrationUsers struct {
	service.UserRepository
	user *service.User
}

func (r *failoverIntegrationUsers) GetByID(context.Context, int64) (*service.User, error) {
	copy := *r.user
	return &copy, nil
}

type failoverIntegrationKeys struct {
	service.APIKeyRepository
	key    *service.APIKey
	reads  int
	revoke bool
}

func (r *failoverIntegrationKeys) GetByKey(context.Context, string) (*service.APIKey, error) {
	r.reads++
	copy := *r.key
	if r.revoke && r.reads > 1 {
		copy.Status = "disabled"
	}
	return &copy, nil
}
func (r *failoverIntegrationKeys) GetByKeyForAuth(ctx context.Context, key string) (*service.APIKey, error) {
	return r.GetByKey(ctx, key)
}
func (r *failoverIntegrationKeys) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

type failoverIntegrationGroups struct {
	service.GroupRepository
	groups map[int64]*service.Group
}

func (r *failoverIntegrationGroups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return r.groups[id], nil
}
func (r *failoverIntegrationGroups) GetByIDLite(ctx context.Context, id int64) (*service.Group, error) {
	return r.GetByID(ctx, id)
}

type failoverIntegrationPolicy struct{ onlyFirst bool }

func (failoverIntegrationPolicy) APIKeyMultiGroupEnabled(context.Context) (bool, error) {
	return true, nil
}
func (failoverIntegrationPolicy) APIKeyGroupFailoverEnabled(context.Context) bool { return true }
func (p failoverIntegrationPolicy) ProbeAPIKeyGroup(_ context.Context, group *service.Group, _, _ string) (service.APIKeyGroupAvailability, error) {
	return service.APIKeyGroupAvailability{Available: !p.onlyFirst || group.ID == 1}, nil
}

type affinityIntegrationPolicy struct {
	failoverIntegrationPolicy
	cache service.RouteGroupBindingCache
}

func (p affinityIntegrationPolicy) RouteGroupBindings() service.RouteGroupBindingCache {
	return p.cache
}

// Multiple HTTP requests share only the real Redis-backed affinity store. The
// source group/account recover before request two; the cached successful pair
// must win without changing authorization or publishing partial/error results.
type affinityBrokenClient struct {
	*httptest.ResponseRecorder
	mode string
}

func (w *affinityBrokenClient) Write(p []byte) (int, error) {
	if w.mode == "short" {
		return len(p) / 2, nil
	}
	if w.mode == "write" {
		return 0, errors.New("fixture client write failed")
	}
	return w.ResponseRecorder.Write(p)
}
func (w *affinityBrokenClient) FlushError() error {
	if w.mode == "flush" {
		return errors.New("fixture client flush failed")
	}
	w.ResponseRecorder.Flush()
	return nil
}

func TestGroupFailoverSessionAffinityLiveHTTP(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough_%v_stream_%v", passthrough, stream), func(t *testing.T) {
				mr := miniredis.RunT(t)
				rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { _ = rdb.Close() })
				cache := repository.NewGatewayCache(rdb)
				cfg := &config.Config{}
				cfg.Default.RateMultiplier = 1
				cfg.Security.URLAllowlist.AllowPrivateHosts = true
				cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				cfg.Gateway.DisableOpenAITransportErrorCooldown = true
				cfg.Gateway.ResponseHeaderTimeout = 5
				cfg.Gateway.StreamDataIntervalTimeout = 5
				cfg.Gateway.MaxAccountSwitches = 3
				slotsCache := repository.NewConcurrencyCache(rdb, 60, 60)
				slots := service.NewConcurrencyService(slotsCache)
				groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
					1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1},
					2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2},
					3: {ID: 3, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 3},
				}}
				user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100, Concurrency: 1}
				users := &failoverIntegrationUsers{user: user}
				primary := int64(1)
				key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-local-affinity-fixture", Status: service.StatusActive, GroupID: &primary, GroupIDs: []int64{1, 2, 3}, Group: groups.groups[1], User: user, AllowLongContext: true, ConcurrencyLimit: 1}
				keysRepo := &failoverIntegrationKeys{key: key}
				keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
				policy := affinityIntegrationPolicy{cache: cache.(service.RouteGroupBindingCache)}
				keys.SetGroupPolicy(policy)
				keys.SetGroupRouter(policy)
				keys.SetConcurrencyService(slots)
				var phase atomic.Int32
				calls := make(chan int64, 64)
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var id int64
					_, err := fmt.Sscanf(r.Header.Get("Authorization"), "Bearer local-affinity-%d", &id)
					if err != nil {
						t.Error(err)
						http.Error(w, "fixture credential", 500)
						return
					}
					calls <- id
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						return
					}
					var input map[string]any
					if json.Unmarshal(body, &input) != nil {
						t.Error("invalid upstream fixture JSON")
						return
					}
					if _, ok := input["previous_response_id"]; ok {
						t.Error("ownership request was replayed")
					}
					p := phase.Load()
					if (p == 0 && id != 22) || (p == 2 && (id == 21 || id == 22)) || (p == 5 && id == 22) || p == 3 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(503)
						_, _ = io.WriteString(w, `{"error":{"type":"server_error","message":"controlled failure"}}`)
						return
					}
					status := "completed"
					event := "response.completed"
					if p == 4 || p == 7 {
						status = "incomplete"
						event = "response.incomplete"
					}
					response := fmt.Sprintf(`{"id":"resp_affinity_%d","object":"response","model":"gpt-5.1","status":"%s","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fixture success","annotations":[]}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`, id, status)
					if input["stream"] == true {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"fixture success\"}\n\n")
						w.(http.Flusher).Flush()
						if p != 6 {
							_, _ = fmt.Fprintf(w, "event: %s\ndata: {\"type\":\"%s\",\"response\":%s}\n\n", event, event, response)
						}
						_, _ = io.WriteString(w, "data: [DONE]\n\n")
					} else {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, response)
					}
				}))
				t.Cleanup(upstream.Close)
				accounts := &failoverIntegrationAccounts{firstAvailable: true, groupAccounts: map[int64][]service.Account{}}
				for _, id := range []int64{11, 12, 21, 22, 31} {
					group := id / 10
					a := service.Account{ID: id, Priority: int(id % 10), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{group}, Credentials: map[string]any{"api_key": fmt.Sprintf("local-affinity-%d", id), "base_url": upstream.URL}, Extra: map[string]any{"openai_passthrough": passthrough}}
					accounts.groupAccounts[group] = append(accounts.groupAccounts[group], a)
				}
				rpm := repository.NewUserRPMCache(rdb)
				billing := service.NewBillingCacheService(nil, users, nil, keysRepo, rpm, nil, cfg, nil)
				t.Cleanup(billing.Stop)
				usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 64)}
				settlement := &failoverAcceptanceBilling{commands: make(chan service.UsageBillingCommand, 64)}
				gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, cache, cfg, nil, slots, service.NewBillingService(cfg, nil), nil, billing, repository.NewHTTPUpstream(cfg), &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
				t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
				t.Cleanup(gateway.CloseOpenAIWSPool)
				h := handler.NewOpenAIGatewayHandler(gateway, slots, billing, keys, nil, nil, nil, nil, cfg)
				logCore, logs := observer.New(zap.DebugLevel)
				router := gin.New()
				router.Use(func(c *gin.Context) {
					c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), zap.New(logCore)))
					c.Next()
				})
				router.Use(middleware.Recovery())
				router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
				router.POST("/v1/responses", h.Responses)
				srv := ProvideHTTPServer(cfg, router, NewLifecycle())
				done := make(chan struct{}, 1)
				ingress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					defer func() { done <- struct{}{} }()
					srv.Handler.ServeHTTP(w, r)
				}))
				t.Cleanup(ingress.Close)
				do := func(session, model, tier string, wantStatus int, want []int64) {
					t.Helper()
					payload := map[string]any{"model": model, "input": "next standalone turn", "stream": stream}
					if tier != "" {
						payload["service_tier"] = tier
					}
					b, _ := json.Marshal(payload)
					req, _ := http.NewRequest("POST", ingress.URL+"/v1/responses", strings.NewReader(string(b)))
					req.Header.Set("Authorization", "Bearer "+key.Key)
					req.Header.Set("Content-Type", "application/json")
					if session != "" {
						req.Header.Set("Session-Id", session)
					}
					res, err := ingress.Client().Do(req)
					require.NoError(t, err)
					wire, err := io.ReadAll(res.Body)
					_ = res.Body.Close()
					require.NoError(t, err)
					select {
					case <-done:
					case <-time.After(5 * time.Second):
						t.Fatal("handler did not unwind")
					}
					require.Equal(t, wantStatus, res.StatusCode, string(wire))
					var actual []int64
					for len(calls) > 0 {
						actual = append(actual, <-calls)
					}
					require.Equal(t, want, actual, string(wire))
					for _, id := range []int64{11, 12, 21, 22, 31} {
						n, e := slotsCache.GetAccountConcurrency(context.Background(), id)
						require.NoError(t, e)
						require.Zero(t, n)
					}
					n, e := slotsCache.GetUserConcurrency(context.Background(), user.ID)
					require.NoError(t, e)
					require.Zero(t, n)
					require.Zero(t, logs.FilterMessageSnippet("panic").Len(), "no recovered fixture panic")
				}
				do("session-a", "gpt-5.1", "", 200, []int64{11, 12, 21, 22})
				bindingKeys := func() []string {
					out := []string{}
					for _, k := range mr.Keys() {
						if strings.HasPrefix(k, "route_group:v1:failover:v1:") {
							out = append(out, k)
						}
					}
					return out
				}
				require.Len(t, bindingKeys(), 1)
				bindingKey := bindingKeys()[0]
				original, err := mr.Get(bindingKey)
				require.NoError(t, err)
				var bound struct {
					Group    int64  `json:"group"`
					Account  int64  `json:"account"`
					Revision string `json:"revision"`
				}
				require.NoError(t, json.Unmarshal([]byte(original), &bound))
				require.EqualValues(t, 2, bound.Group)
				require.EqualValues(t, 22, bound.Account)
				require.NotEmpty(t, bound.Revision)
				phase.Store(1)
				mr.FastForward(10 * time.Minute)
				do("session-a", "gpt-5.1", "", 200, []int64{22}) // A and B1 recover; do not bounce
				require.Equal(t, time.Hour, mr.TTL(bindingKey))
				phase.Store(0)
				do("session-account-recovery", "gpt-5.1", "", 200, []int64{11, 12, 21, 22})
				phase.Store(5)
				do("session-account-recovery", "gpt-5.1", "", 200, []int64{22, 21})
				phase.Store(1)
				do("session-account-recovery", "gpt-5.1", "", 200, []int64{21})
				phase.Store(0)
				do("session-group-recovery", "gpt-5.1", "", 200, []int64{11, 12, 21, 22})
				phase.Store(2)
				do("session-group-recovery", "gpt-5.1", "", 200, []int64{22, 21, 11})
				phase.Store(1)
				do("session-group-recovery", "gpt-5.1", "", 200, []int64{11})
				do("session-b", "gpt-5.1", "", 200, []int64{11})
				do("session-a", "gpt-other", "", 200, []int64{11})
				do("session-a", "gpt-5.1", "priority", 200, []int64{11})
				key.ID = 9
				do("session-a", "gpt-5.1", "", 200, []int64{11})
				key.ID = 7
				do("", "gpt-5.1", "", 200, []int64{11})
				original, err = mr.Get(bindingKey)
				require.NoError(t, err)
				phase.Store(3)
				mr.FastForward(10 * time.Minute)
				do("session-a", "gpt-5.1", "", 502, []int64{22, 21, 11, 12, 31})
				current, err := mr.Get(bindingKey)
				require.NoError(t, err)
				require.Equal(t, original, current)
				require.Equal(t, 50*time.Minute, mr.TTL(bindingKey), "failed retries do not extend affinity")
				phase.Store(4)
				do("session-a", "gpt-5.1", "", 200, []int64{22})
				require.Equal(t, 50*time.Minute, mr.TTL(bindingKey), "incomplete 200 is not success")
				if stream {
					for _, phaseID := range []int32{6, 7} {
						phase.Store(phaseID)
						do("session-a", "gpt-5.1", "", 200, []int64{22})
						require.Equal(t, 50*time.Minute, mr.TTL(bindingKey), "bare DONE or incomplete+DONE is not success")
					}
				}
				phase.Store(1)
				for _, mode := range []string{"write", "short", "flush"} {
					if !stream && mode == "flush" {
						continue
					}
					before := len(bindingKeys())
					r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.1","input":"delivery failure","stream":%v}`, stream)))
					r.Header.Set("Authorization", "Bearer "+key.Key)
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("Session-Id", "delivery-failure-"+mode)
					srv.Handler.ServeHTTP(&affinityBrokenClient{ResponseRecorder: httptest.NewRecorder(), mode: mode}, r)
					require.NoError(t, r.Context().Err(), "failure must not rely on context cancellation")
					require.Equal(t, before, len(bindingKeys()), "delivery error may not publish affinity")
					var delivered []int64
					for len(calls) > 0 {
						delivered = append(delivered, <-calls)
					}
					require.Equal(t, []int64{11}, delivered)
				}
				groups.groups[2].Status = "inactive"
				do("session-a", "gpt-5.1", "", 200, []int64{11})
				groups.groups[2].Status = service.StatusActive
				do("session-a", "gpt-5.1", "", 200, []int64{11})
				// Reestablish B with a fresh label, then let the binding expire.
				phase.Store(0)
				do("session-expiry", "gpt-5.1", "", 200, []int64{11, 12, 21, 22})
				mr.FastForward(61 * time.Minute)
				phase.Store(1)
				do("session-expiry", "gpt-5.1", "", 200, []int64{11})
				key.Status = "disabled"
				do("session-a", "gpt-5.1", "", 401, nil)
			})
		}
	}
}

type failoverIntegrationAccounts struct {
	service.AccountRepository
	selected       []int64
	firstAvailable bool
	allUnavailable bool
	beforeSelect   func(int64)
	beforeGet      func(int64)
	account        service.Account
	groupAccounts  map[int64][]service.Account
}

func (r *failoverIntegrationAccounts) ListSchedulableByGroupIDAndPlatform(_ context.Context, id int64, _ string) ([]service.Account, error) {
	r.selected = append(r.selected, id)
	if r.beforeSelect != nil {
		r.beforeSelect(id)
	}
	if r.allUnavailable || (id == 1 && !r.firstAvailable) {
		return nil, nil
	}
	if r.groupAccounts != nil {
		return r.groupAccounts[id], nil
	}
	a := r.account
	a.GroupIDs = []int64{id}
	return []service.Account{a}, nil
}
func (r *failoverIntegrationAccounts) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	// The terminal no-account path performs a separate authoritative diagnosis.
	// Do not let an unimplemented embedded interface hide it behind panic->502.
	return nil, nil
}
func (r *failoverIntegrationAccounts) GetOpenAITurnAdmission(ctx context.Context, id int64) (*service.Account, *service.Account, error) {
	if r.groupAccounts != nil {
		a, err := r.GetByID(ctx, id)
		return a, nil, err
	}
	a := r.account
	return &a, nil, nil
}
func (r *failoverIntegrationAccounts) GetByID(_ context.Context, id int64) (*service.Account, error) {
	if r.beforeGet != nil {
		r.beforeGet(id)
	}
	if r.groupAccounts != nil {
		for _, accounts := range r.groupAccounts {
			for _, a := range accounts {
				if a.ID == id {
					return &a, nil
				}
			}
		}
		return nil, errors.New("fixture account not found")
	}
	a := r.account
	return &a, nil
}

type failoverIntegrationRPM struct {
	service.UserRPMCache
	calls  int
	groups []int64
}

func (r *failoverIntegrationRPM) IncrementUserRPM(context.Context, int64) (int, error) {
	r.calls++
	return r.calls, nil
}
func (r *failoverIntegrationRPM) GetUserRPM(context.Context, int64) (int, error) { return r.calls, nil }
func (r *failoverIntegrationRPM) IncrementUserGroupRPM(_ context.Context, _ int64, id int64) (int, error) {
	r.groups = append(r.groups, id)
	return 1, nil
}

type failoverIntegrationUsage struct {
	service.UsageLogRepository
	logs     chan *service.UsageLog
	overflow atomic.Bool
}

func (r *failoverIntegrationUsage) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	select {
	case r.logs <- log:
		return true, nil
	default:
		r.overflow.Store(true)
		return false, errors.New("fixture usage buffer overflow")
	}
}

type failoverIntegrationBilling struct {
	service.UsageBillingRepository
	calls atomic.Int32
}

func (r *failoverIntegrationBilling) Apply(context.Context, *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.calls.Add(1)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

type failoverIntegrationTransport struct {
	service.HTTPUpstream
	calls  int
	status int
}

func (u *failoverIntegrationTransport) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	body := `{"id":"resp_fixture","object":"response","model":"gpt-5.1","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	if u.status >= 400 {
		body = `{"error":{"message":"upstream failed"}}`
	}
	return &http.Response{StatusCode: u.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type failoverIntegrationAutoCredit struct {
	service.AutoCreditRepository
	user  *service.User
	calls int
}

func (r *failoverIntegrationAutoCredit) CanRecover(context.Context, int64, string) (bool, error) {
	return true, nil
}
func (r *failoverIntegrationAutoCredit) EvaluateAdmission(context.Context, int64, int64) (*service.AutoCreditResult, error) {
	r.calls++
	r.user.Balance = 100
	return &service.AutoCreditResult{Balance: "100"}, nil
}

func TestGroupFailoverProvideHTTPServerRealAuthAndHandler(t *testing.T) {
	for _, mode := range []string{"success", "upstream_failure", "revoked", "auto_credit"} {
		t.Run(mode, func(t *testing.T) {
			upstreamFailure := mode == "upstream_failure"
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
				1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, RPMLimit: 100},
				2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2, RPMLimit: 100},
			}}
			user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100}
			users := &failoverIntegrationUsers{user: user}
			keysRepo := &failoverIntegrationKeys{revoke: mode == "revoked"}
			id := int64(1)
			key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-fixture-integration", Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups.groups[1], User: user, AllowLongContext: true}
			keysRepo.key = key
			keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
			keys.SetGroupPolicy(failoverIntegrationPolicy{})
			keys.SetGroupRouter(failoverIntegrationPolicy{})
			credit := &failoverIntegrationAutoCredit{user: user}
			if mode == "auto_credit" {
				user.Balance = 0
				keys.SetAutoCredit(credit, nil)
			}
			accounts := &failoverIntegrationAccounts{firstAvailable: upstreamFailure, account: service.Account{ID: 9911, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{1, 2}, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"}, Extra: map[string]any{"openai_passthrough": true}}}
			rpm := &failoverIntegrationRPM{}
			billing := service.NewBillingCacheService(nil, users, nil, keysRepo, rpm, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 8)}
			settlement := &failoverIntegrationBilling{}
			upstream := &failoverIntegrationTransport{status: 200}
			if upstreamFailure {
				upstream.status = 503
			}
			gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := handler.NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, keys, nil, nil, nil, nil, cfg)
			router := gin.New()
			attempts, releases := 0, 0
			router.Use(func(c *gin.Context) { attempts++; defer func() { releases++ }(); c.Next() })
			router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
			router.POST("/v1/responses", h.Responses)
			srv := ProvideHTTPServer(cfg, router, NewLifecycle())
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"hello","stream":false}`))
			req.Header.Set("Authorization", "Bearer "+key.Key)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.Handler.ServeHTTP(rec, req)
			require.Equal(t, attempts, releases)
			if mode == "auto_credit" {
				require.Equal(t, 1, credit.calls)
				require.Equal(t, 1, attempts, "monetary recovery closes the preparation-only retry window")
				require.Equal(t, 503, rec.Code, rec.Body.String())
				require.Zero(t, upstream.calls)
				require.Zero(t, settlement.calls.Load())
				require.Empty(t, usage.logs)
				return
			}
			if mode == "revoked" {
				require.Equal(t, 401, rec.Code, rec.Body.String())
				require.Equal(t, 2, attempts)
				require.Equal(t, 2, keysRepo.reads, "retry must bypass the first auth snapshot")
				require.Zero(t, upstream.calls)
				require.Zero(t, rpm.calls)
				require.Zero(t, settlement.calls.Load())
				require.Empty(t, usage.logs)
				return
			}
			if upstreamFailure {
				require.GreaterOrEqual(t, rec.Code, 400, rec.Body.String())
				require.Equal(t, 2, attempts)
				require.Equal(t, []int64{1, 1, 2, 2}, accounts.selected, "each group reselects once with its failed account excluded")
				require.Equal(t, 2, upstream.calls)
				require.Empty(t, usage.logs)
				require.Zero(t, settlement.calls.Load())
			} else {
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Equal(t, 2, attempts)
				require.Equal(t, 1, upstream.calls)
				require.Contains(t, accounts.selected, int64(1))
				require.Contains(t, accounts.selected, int64(2))
				select {
				case log := <-usage.logs:
					require.NotNil(t, log.GroupID)
					require.EqualValues(t, 2, *log.GroupID)
					require.EqualValues(t, 1, settlement.calls.Load())
				case <-time.After(3 * time.Second):
					t.Fatal("usage was not recorded")
				}
			}
			require.Equal(t, 1, rpm.calls, "global user RPM increments once per HTTP request")
			if upstreamFailure {
				require.Equal(t, []int64{1, 2}, rpm.groups)
			} else {
				require.Len(t, rpm.groups, 1)
			}
		})
	}
}

// The live-network acceptance test deliberately keeps durable repositories in
// memory. Ingress, upstream transport, Redis protocol/Lua slot operations and
// RPM counters are real code paths; miniredis is not a production Redis server.
type failoverAcceptanceSettings struct {
	service.SettingRepository
	enabled bool
}

func (r *failoverAcceptanceSettings) GetValue(_ context.Context, key string) (string, error) {
	switch key {
	case service.SettingKeyAPIKeyMultiGroupEnabled:
		return "true", nil
	case service.SettingKeyAPIKeyGroupFailoverEnabled:
		return fmt.Sprint(r.enabled), nil
	default:
		return "", service.ErrSettingNotFound
	}
}

type failoverAcceptanceBilling struct {
	service.UsageBillingRepository
	commands chan service.UsageBillingCommand
	overflow atomic.Bool
}

func (r *failoverAcceptanceBilling) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	select {
	case r.commands <- *cmd:
		return &service.UsageBillingApplyResult{Applied: true}, nil
	default:
		r.overflow.Store(true)
		return nil, errors.New("fixture billing buffer overflow")
	}
}

type failoverAcceptanceObservation struct {
	Phase string
	Group int64
	Slots [3]int // key, user, account
	Error string
}

func TestGroupFailoverLiveHTTPAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name               string
		enabled            bool
		stream             bool
		upstreamStatus     int
		errorPayload       string
		metered, native    bool
		onlyFirstRoutable  bool
		inputTokens        int
		requestBytes       int
		ingressLimit       int64
		memoryBudget       int64
		path               string
		allUnavailable     bool
		allFailing         bool
		transportFailure   string
		twoAccounts        bool
		recoverWithinGroup bool
		stateful           string
		wantStatus         int
		wantAttempts       int
		wantGroups         []int64
		wantUserRPM        int
	}{
		{name: "switch_off", wantStatus: 503, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "switch_on", enabled: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "stream_switch_on", enabled: true, stream: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "upstream_503_disabled", upstreamStatus: 503, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "upstream_503_cross_group", enabled: true, upstreamStatus: 503, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "upstream_503_stream_cross_group", enabled: true, stream: true, upstreamStatus: 503, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "upstream_400_cross_group", enabled: true, upstreamStatus: 400, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "upstream_401_cross_group", enabled: true, upstreamStatus: 401, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "upstream_429_cross_group", enabled: true, upstreamStatus: 429, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "connection_closed_cross_group", enabled: true, transportFailure: "eof", wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "header_timeout_cross_group", enabled: true, transportFailure: "timeout", wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "same_group_second_account_recovers", enabled: true, upstreamStatus: 503, twoAccounts: true, recoverWithinGroup: true, wantStatus: 200, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "held_error_second_account_recovers", enabled: true, upstreamStatus: 400, twoAccounts: true, recoverWithinGroup: true, wantStatus: 200, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "only_eligible_account_then_next_group", enabled: true, upstreamStatus: 502, twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "no_routable_alternative_second_account_recovers", enabled: true, onlyFirstRoutable: true, upstreamStatus: 503, twoAccounts: true, recoverWithinGroup: true, wantStatus: 200, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "off_second_account_recovers", upstreamStatus: 503, twoAccounts: true, recoverWithinGroup: true, wantStatus: 200, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "two_accounts_exhausted_before_next_group", enabled: true, upstreamStatus: 503, twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "two_header_timeouts_before_next_group", enabled: true, transportFailure: "timeout", twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "all_upstreams_503", enabled: true, upstreamStatus: 503, allFailing: true, wantStatus: 502, wantAttempts: 3, wantGroups: []int64{1, 2, 3}, wantUserRPM: 1},
		{name: "three_groups_exhausted", enabled: true, allUnavailable: true, wantStatus: 503, wantAttempts: 3, wantGroups: []int64{1, 2, 3}},
		{name: "hosted_tools_ineligible", enabled: true, stateful: "tools", wantStatus: 503, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_passthrough", enabled: true, upstreamStatus: 502, metered: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_native", enabled: true, upstreamStatus: 502, metered: true, native: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_sse_passthrough", enabled: true, upstreamStatus: 200, stream: true, metered: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_sse_native", enabled: true, upstreamStatus: 200, stream: true, metered: true, native: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_buffered_passthrough", enabled: true, upstreamStatus: 200, metered: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "metered_buffered_native", enabled: true, upstreamStatus: 200, metered: true, native: true, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "invalid_client_request", enabled: true, upstreamStatus: 400, errorPayload: `{"error":{"type":"invalid_request_error","message":"invalid input"}}`, wantStatus: 400, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		// Passthrough deliberately sanitizes upstream 403 to 502. The gateway
		// must decide using the upstream payload, not that downstream status.
		{name: "session_blocked", enabled: true, upstreamStatus: 403, errorPayload: `{"error":{"code":"session_blocked_by_cyber_policy","message":"session blocked"}}`, wantStatus: 502, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "session_blocked_native", enabled: true, native: true, upstreamStatus: 403, errorPayload: `{"error":{"code":"session_blocked_by_cyber_policy","message":"session blocked"}}`, wantStatus: 403, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "upstream_403_cross_group", enabled: true, upstreamStatus: 403, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "large_sdk_502", enabled: true, upstreamStatus: 502, stream: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "large_sdk_empty_pool", enabled: true, stream: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "responses_alias_502", path: "/responses", enabled: true, upstreamStatus: 502, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "codex_alias_502", path: "/backend-api/codex/responses", enabled: true, upstreamStatus: 502, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "one_million_502", inputTokens: 1_000_000, enabled: true, upstreamStatus: 502, stream: true, twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "one_million_empty_pool", inputTokens: 1_000_000, enabled: true, stream: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "one_million_binary_native_429", inputTokens: 1 << 20, enabled: true, native: true, upstreamStatus: 429, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "at_former_replay_limit", enabled: true, requestBytes: 32 << 20, upstreamStatus: 502, twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "above_former_replay_limit", enabled: true, requestBytes: (32 << 20) + 1, upstreamStatus: 502, twoAccounts: true, wantStatus: 200, wantAttempts: 2, wantGroups: []int64{1, 2}, wantUserRPM: 1},
		{name: "above_ingress_limit", enabled: true, requestBytes: 1025, ingressLimit: 1024, wantStatus: http.StatusRequestEntityTooLarge, wantAttempts: 1},
		{name: "insufficient_replay_memory", enabled: true, requestBytes: 1 << 20, memoryBudget: 4 << 20, upstreamStatus: 502, twoAccounts: true, recoverWithinGroup: true, wantStatus: 200, wantAttempts: 1, wantGroups: []int64{1}, wantUserRPM: 1},
		{name: "unowned_continuation_rejected", enabled: true, stateful: "previous_response_id", wantStatus: 400, wantAttempts: 1},
		{name: "owned_continuation_unavailable", enabled: true, stateful: "owned_previous_response_id", wantStatus: 409, wantAttempts: 1, wantUserRPM: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			redisServer := miniredis.RunT(t)
			redisServer.SetTime(time.Now())
			rdb := redis.NewClient(&redis.Options{Addr: redisServer.Addr(), MaxRetries: -1})
			t.Cleanup(func() { _ = rdb.Close() })
			slotCache := repository.NewConcurrencyCacheWithAPIKeyTTL(rdb, 15, 900, 120)
			keySlots, ok := slotCache.(service.APIKeyConcurrencyCache)
			require.True(t, ok)
			slots := service.NewConcurrencyService(slotCache)
			logCore, observedLogs := observer.New(zap.DebugLevel)
			var diagnosticOverflow atomic.Bool
			observations := make(chan failoverAcceptanceObservation, 64)
			observe := func(phase string, group int64) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				keyCounts, keyErr := keySlots.GetAPIKeyConcurrencyBatch(ctx, []int64{7})
				userCount, userErr := slotCache.GetUserConcurrency(ctx, 8)
				accountCount, accountErr := slotCache.GetAccountConcurrency(ctx, 9911)
				if tc.twoAccounts {
					for _, id := range []int64{9912, 9921} {
						count, err := slotCache.GetAccountConcurrency(ctx, id)
						accountCount += count
						accountErr = errors.Join(accountErr, err)
					}
				}
				observation := failoverAcceptanceObservation{Phase: phase, Group: group, Slots: [3]int{keyCounts[7], userCount, accountCount}}
				if err := errors.Join(keyErr, userErr, accountErr); err != nil {
					observation.Error = err.Error()
				}
				select {
				case observations <- observation:
				default:
					diagnosticOverflow.Store(true)
				}
			}
			var upstreamCalls, selectedGroup atomic.Int32
			upstreamRequests := make(chan string, 16)
			accountOrder := make(chan int64, 16)
			completeStream := make(chan struct{})
			releaseStream := sync.OnceFunc(func() { close(completeStream) })
			defer releaseStream()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamCalls.Add(1)
				observe("upstream", 0)
				if r.URL.Path != "/v1/responses" || r.Method != http.MethodPost {
					t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
				}
				accountID := int64(9911)
				if tc.twoAccounts {
					if _, err := fmt.Sscanf(r.Header.Get("Authorization"), "Bearer local-upstream-fixture-%d", &accountID); err != nil {
						t.Error(err)
					}
				} else if r.Header.Get("Authorization") != "Bearer local-upstream-fixture" {
					t.Error("upstream did not receive the account's fixture credential")
				}
				select {
				case accountOrder <- accountID:
				default:
					diagnosticOverflow.Store(true)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("upstream request body: %v", err)
				}
				select {
				case upstreamRequests <- string(body):
				default:
					diagnosticOverflow.Store(true)
				}
				if selectedGroup.Load() == 1 && tc.transportFailure != "" {
					switch tc.transportFailure {
					case "eof":
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_ = conn.Close()
					case "timeout":
						select {
						case <-r.Context().Done():
						case <-time.After(5 * time.Second):
							t.Error("upstream timeout did not cancel connection")
						}
					}
					return
				}
				if tc.upstreamStatus != 0 && (selectedGroup.Load() == 1 || tc.allFailing) && !(tc.recoverWithinGroup && accountID == 9912) {
					if tc.metered && tc.upstreamStatus == http.StatusOK {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = fmt.Fprintln(w, `event: response.failed`)
						_, _ = fmt.Fprintln(w, `data: {"type":"response.failed","response":{"id":"resp_partial","status":"failed","error":{"type":"server_error","code":"server_error","message":"partial execution"},"model":"gpt-5.1","service_tier":"priority","usage":{"input_tokens":7,"output_tokens":3}}}`)
						_, _ = fmt.Fprintln(w)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					if tc.name == "held_error_second_account_recovers" {
						w.Header().Set("Retry-After", "15")
					}
					w.WriteHeader(tc.upstreamStatus)
					failure := tc.errorPayload
					if tc.metered {
						failure = `{"error":{"type":"server_error","message":"partial execution"},"model":"gpt-5.1","service_tier":"priority","usage":{"input_tokens":7,"output_tokens":3}}`
					} else if failure == "" {
						failure = `{"error":{"type":"server_error","message":"controlled upstream failure"}}`
					}
					_, _ = io.WriteString(w, failure)
					return
				}
				completed := `{"id":"resp_local_acceptance","object":"response","model":"gpt-5.1","status":"completed","output":[{"id":"msg_local","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"LOCAL_GROUP_2_OK","annotations":[]}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`
				if tc.inputTokens > 0 {
					completed = strings.Replace(completed, `"input_tokens":10`, fmt.Sprintf(`"input_tokens":%d`, tc.inputTokens), 1)
					completed = strings.Replace(completed, `"total_tokens":15`, fmt.Sprintf(`"total_tokens":%d`, tc.inputTokens+5), 1)
				}
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_local_acceptance\",\"object\":\"response\",\"model\":\"gpt-5.1\",\"status\":\"in_progress\",\"output\":[]}}\n\n")
					w.(http.Flusher).Flush()
					_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_local\",\"output_index\":0,\"content_index\":0,\"delta\":\"LOCAL_GROUP_2_OK\"}\n\n")
					w.(http.Flusher).Flush()
					// Completion cannot be produced until the downstream client has
					// observed the delta: this proves incremental SSE delivery.
					timer := time.NewTimer(5 * time.Second)
					defer timer.Stop()
					select {
					case <-completeStream:
					case <-r.Context().Done():
						return
					case <-timer.C:
						t.Error("client did not receive the flushed SSE delta before completion")
						return
					}
					_, _ = fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", completed)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, completed)
			}))
			t.Cleanup(upstream.Close)

			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			// Local-only test configuration; production URL restrictions are unchanged.
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.StreamDataIntervalTimeout = 5
			if tc.transportFailure == "timeout" {
				cfg.Gateway.OpenAIResponseHeaderTimeout = 1
			}
			cfg.Gateway.DisableOpenAITransportErrorCooldown = true
			settings := service.NewSettingService(&failoverAcceptanceSettings{enabled: tc.enabled}, nil)
			groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
				1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, RPMLimit: 100},
				2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2, RPMLimit: 100},
				3: {ID: 3, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 3, RPMLimit: 100},
			}}
			user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100, Concurrency: 1}
			users := &failoverIntegrationUsers{user: user}
			id := int64(1)
			key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-local-network-fixture", Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2, 3}, Group: groups.groups[1], User: user, AllowLongContext: true, ConcurrencyLimit: 1}
			keysRepo := &failoverIntegrationKeys{key: key}
			keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
			keys.SetGroupPolicy(settings)
			// Simulate the intended race: group probe succeeds, actual group-1
			// selection finds no accounts. This is not a status-code retry trigger.
			keys.SetGroupRouter(failoverIntegrationPolicy{onlyFirst: tc.onlyFirstRoutable})
			keys.SetConcurrencyService(slots)
			accounts := &failoverIntegrationAccounts{firstAvailable: tc.upstreamStatus != 0 || tc.transportFailure != "", allUnavailable: tc.allUnavailable,
				beforeSelect: func(id int64) { selectedGroup.Store(int32(id)); observe("scheduler", id) },
				account:      service.Account{ID: 9911, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{1, 2, 3}, Credentials: map[string]any{"api_key": "local-upstream-fixture", "base_url": upstream.URL}, Extra: map[string]any{"openai_passthrough": true}},
			}
			if tc.native {
				accounts.account.Extra = map[string]any{"openai_passthrough": false, "openai_responses_supported": true}
			}
			if tc.metered {
				accounts.account.Extra[service.OpenAIResponseTierBillingEnabledKey] = true
			}
			if tc.twoAccounts {
				accounts.groupAccounts = make(map[int64][]service.Account)
				for i, id := range []int64{9911, 9912, 9921} {
					a := accounts.account
					a.ID, a.Priority = id, i+1
					if tc.name == "only_eligible_account_then_next_group" && id == 9912 {
						a.Schedulable = false
					}
					group := int64(1)
					if id == 9921 {
						group = 2
					}
					a.GroupIDs = []int64{group}
					a.Credentials = map[string]any{"api_key": fmt.Sprintf("local-upstream-fixture-%d", id), "base_url": upstream.URL}
					accounts.groupAccounts[group] = append(accounts.groupAccounts[group], a)
				}
			}
			var continuationCache service.GatewayCache
			if tc.stateful == "owned_previous_response_id" {
				// Preserve both tenant and provider ownership, but make its owner
				// unavailable. The real scheduler must read it, not fail ownership.
				accounts.account.Schedulable = false
				accounts.beforeGet = func(int64) { observe("owner_scheduler", 1) }
				continuationCache = repository.NewGatewayCache(rdb)
				store := service.NewOpenAIWSStateStore(continuationCache)
				require.NoError(t, store.BindResponseAccount(context.Background(), 1, "resp_owned_local_fixture", 9911, time.Minute))
				require.NoError(t, store.BindHTTPResponseOwner(context.Background(), 1, "resp_owned_local_fixture", user.ID, key.ID, time.Minute))
			}
			rpm := repository.NewUserRPMCache(rdb)
			// Check the real reservation lifetime, not just the number of usage rows.
			checkHolds := tc.name == "large_sdk_empty_pool" || tc.name == "three_groups_exhausted" || tc.name == "large_sdk_502" || tc.metered || tc.inputTokens > 0
			var cache service.BillingCache
			holds := &chatGroupBilling{BillingCache: repository.NewBillingCache(rdb), events: make(chan string, 16)}
			if checkHolds {
				cfg.Billing.InflightReservation.Enabled = true
				require.NoError(t, holds.SetUserBalance(context.Background(), user.ID, user.Balance))
				cache = holds
			}
			billing := service.NewBillingCacheService(cache, users, nil, keysRepo, rpm, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 8)}
			settlement := &failoverAcceptanceBilling{commands: make(chan service.UsageBillingCommand, 8)}
			gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, continuationCache, cfg, nil, slots, service.NewBillingService(cfg, nil), nil, billing, repository.NewHTTPUpstream(cfg), &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := handler.NewOpenAIGatewayHandler(gateway, slots, billing, keys, nil, nil, nil, nil, cfg)
			router := gin.New()
			var attempts atomic.Int32
			router.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), zap.New(logCore)))
				c.Next()
			})
			router.Use(middleware.Recovery())
			if tc.ingressLimit == 0 {
				tc.ingressLimit = 256 << 20
			}
			if tc.memoryBudget == 0 {
				tc.memoryBudget = 256 << 20
			}
			router.Use(middleware.RequestBodyLimit(tc.ingressLimit, pkghttputil.NewBodyMemoryBudget(tc.memoryBudget)))
			router.Use(func(c *gin.Context) {
				attempts.Add(1)
				observe("attempt_start", 0)
				defer observe("attempt_end", 0)
				c.Next()
			})
			router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
			router.POST("/v1/responses", func(c *gin.Context) {
				if tc.stateful != "" && service.APIKeyGroupFailoverFromContext(c.Request.Context()).Active() {
					t.Error("stateful request incorrectly entered group-failover preparation")
				}
				h.Responses(c)
			})
			router.POST("/responses", h.Responses)
			router.POST("/backend-api/codex/responses", h.Responses)
			srv := ProvideHTTPServer(cfg, router, NewLifecycle())
			finished := make(chan struct{})
			ingress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(finished)
				srv.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(ingress.Close)
			payload := map[string]any{"model": "gpt-5.1", "input": "local acceptance probe", "stream": tc.stream}
			if tc.metered {
				payload["reasoning"] = map[string]any{"effort": "high"}
			}
			if tc.stateful == "tools" {
				payload["tools"] = []any{map[string]any{"type": "web_search"}}
			}
			if tc.stateful == "previous_response_id" {
				payload["previous_response_id"] = "resp_unowned_local_fixture"
			}
			if tc.stateful == "owned_previous_response_id" {
				payload["previous_response_id"] = "resp_owned_local_fixture"
				owned, err := gateway.ValidateOpenAIHTTPResponseOwner(context.Background(), 1, "resp_owned_local_fixture", user.ID, key.ID)
				require.NoError(t, err)
				require.True(t, owned)
			}
			// Repetition with a leading space preserves the o200k_base boundary:
			// IDs 185558 and 23670. These counts refer to the text, not JSON framing.
			switch tc.inputTokens {
			case 1_000_000:
				payload["model"], payload["input"] = "gpt-6.3-astra", strings.Repeat(" 世界", tc.inputTokens)
			case 1 << 20:
				payload["input"] = strings.Repeat(" transportation", tc.inputTokens)
			}
			if strings.HasPrefix(tc.name, "large_sdk_") {
				tc.requestBytes = 619401
				payload["model"] = "gpt-6.3-astra"
				payload["tools"] = []any{map[string]any{"type": "function", "name": "fixture_tool", "parameters": map[string]any{"type": "object"}}}
			}
			if tc.requestBytes > 0 {
				payload["input"] = ""
				prefix, err := json.Marshal(payload)
				require.NoError(t, err)
				payload["input"] = strings.Repeat("x", tc.requestBytes-len(prefix))
			}
			body, err := json.Marshal(payload)
			require.NoError(t, err)
			if tc.requestBytes > 0 {
				require.Len(t, body, tc.requestBytes)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			path := tc.path
			if path == "" {
				path = "/v1/responses"
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingress.URL+path, strings.NewReader(string(body)))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+key.Key)
			req.Header.Set("Content-Type", "application/json")
			if tc.requestBytes > 0 || tc.inputTokens > 0 {
				req.Header.Set("User-Agent", "AsyncOpenAI/Python 3.77.0")
				req.Header.Set("X-Stainless-Async", "async:asyncio")
				req.Header.Set("X-Stainless-Read-Timeout", "600")
			}
			res, err := ingress.Client().Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			reader := bufio.NewReader(res.Body)
			var prefix strings.Builder
			if tc.stream && res.StatusCode == http.StatusOK && !tc.metered {
				for {
					line, readErr := reader.ReadString('\n')
					prefix.WriteString(line)
					require.NoError(t, readErr)
					if strings.Contains(line, `"delta":"LOCAL_GROUP_2_OK"`) {
						break
					}
				}
				require.NotContains(t, prefix.String(), "response.completed")
				releaseStream()
			}
			tail, err := io.ReadAll(reader)
			_ = res.Body.Close()
			require.NoError(t, err)
			responseBody := append([]byte(prefix.String()), tail...)
			select {
			case <-finished:
			case <-ctx.Done():
				t.Fatal("HTTP handler did not finish cleanup")
			}
			require.Zero(t, observedLogs.FilterMessage("openai.responses_panic_recovered").Len(), "handler recovered a panic: %+v", observedLogs.All())
			require.False(t, usage.overflow.Load())
			require.False(t, settlement.overflow.Load())
			require.Equal(t, tc.wantStatus, res.StatusCode, string(responseBody))
			if tc.name == "session_blocked" {
				require.Contains(t, string(responseBody), "Upstream access denied")
				require.NotContains(t, string(responseBody), "session blocked")
			}
			if tc.upstreamStatus == 503 && tc.wantStatus != 200 {
				require.JSONEq(t, `{"error":{"type":"upstream_error","message":"Upstream service temporarily unavailable"}}`, string(responseBody))
			}
			if tc.stateful == "owned_previous_response_id" {
				require.Contains(t, string(responseBody), "encrypted_agent_recovery_owner_unavailable")
				require.NotContains(t, string(responseBody), "previous_response_id is not available for this user")
			}
			require.EqualValues(t, tc.wantAttempts, attempts.Load())
			if checkHolds {
				// Reservations belong to admitted groups, not individual accounts.
				// An empty pool is detected before billing.
				wantHolds := tc.wantAttempts
				if tc.upstreamStatus == 0 {
					wantHolds = int(upstreamCalls.Load())
				}
				for range wantHolds {
					require.Eventually(t, func() bool { return len(holds.events) >= 2 }, 2*time.Second, time.Millisecond)
					start, end := <-holds.events, <-holds.events
					require.True(t, strings.HasPrefix(start, "+"))
					require.Equal(t, "-"+start[1:], end)
				}
				require.Empty(t, holds.events)
			}
			selected := make([]int64, 0)
			for _, group := range accounts.selected {
				if len(selected) == 0 || selected[len(selected)-1] != group {
					selected = append(selected, group)
				}
			}
			if len(tc.wantGroups) == 0 {
				require.Empty(t, selected)
			} else {
				require.Equal(t, tc.wantGroups, selected)
			}
			observe("request_end", 0)
			close(observations)
			var upstreamObservations, schedulerObservations, ownerObservations int
			for observation := range observations {
				require.Empty(t, observation.Error)
				switch observation.Phase {
				case "upstream":
					upstreamObservations++
					require.Equal(t, [3]int{1, 1, 1}, observation.Slots, "%+v", observation)
				case "owner_scheduler":
					ownerObservations++
					require.Equal(t, [3]int{1, 1, 0}, observation.Slots, "%+v", observation)
				case "scheduler":
					schedulerObservations++
					require.Equal(t, [3]int{1, 1, 0}, observation.Slots, "%+v", observation)
				default:
					require.Equal(t, [3]int{}, observation.Slots, "slots must be released before a fresh attempt: %+v", observation)
				}
			}
			if tc.stateful == "owned_previous_response_id" {
				require.Positive(t, ownerObservations, "owned continuation must reach actual account selection")
			}
			require.False(t, diagnosticOverflow.Load(), "diagnostic buffer overflow; no events may be silently dropped")
			require.Equal(t, len(accounts.selected), schedulerObservations)
			require.EqualValues(t, upstreamCalls.Load(), upstreamObservations)
			userRPM, err := rpm.GetUserRPM(context.Background(), user.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantUserRPM, userRPM)
			group1RPM, err := rpm.GetUserGroupRPM(context.Background(), user.ID, 1)
			require.NoError(t, err)
			group2RPM, err := rpm.GetUserGroupRPM(context.Background(), user.ID, 2)
			require.NoError(t, err)
			var usageGroup int64
			var actualCost, rate float64
			if tc.wantStatus == 200 && !tc.metered {
				require.Contains(t, string(responseBody), "LOCAL_GROUP_2_OK")
				wantCalls, wantGroup1RPM := 1, 0
				if tc.upstreamStatus != 0 || tc.transportFailure != "" {
					wantCalls, wantGroup1RPM = 2, 1
				}
				wantGroup, wantGroup2RPM := int64(2), 1
				if tc.twoAccounts && tc.name != "only_eligible_account_then_next_group" {
					wantCalls++
				}
				if tc.recoverWithinGroup {
					wantGroup, wantGroup2RPM, wantCalls = 1, 0, 2
				}
				require.Empty(t, res.Header.Get("Retry-After"), "do not leak a failed account's header on success")
				require.EqualValues(t, wantCalls, upstreamCalls.Load())
				require.Equal(t, wantGroup1RPM, group1RPM)
				require.Equal(t, wantGroup2RPM, group2RPM)
				if tc.twoAccounts {
					var actual []int64
					for len(accountOrder) > 0 {
						actual = append(actual, <-accountOrder)
					}
					want := []int64{9911, 9912}
					if tc.name == "only_eligible_account_then_next_group" {
						want = []int64{9911, 9921}
					} else if !tc.recoverWithinGroup {
						want = append(want, 9921)
					}
					require.Equal(t, want, actual, "all in-group attempts must precede the next group")
				}
				if tc.stream {
					require.Contains(t, res.Header.Get("Content-Type"), "text/event-stream")
					require.Contains(t, string(responseBody), "response.completed")
				}
				require.Len(t, usage.logs, 1)
				log := <-usage.logs
				require.NotNil(t, log.GroupID)
				usageGroup, actualCost, rate = *log.GroupID, log.ActualCost, log.RateMultiplier
				require.Equal(t, wantGroup, usageGroup)
				require.Equal(t, float64(wantGroup), rate)
				require.Equal(t, max(10, tc.inputTokens), log.InputTokens)
				require.Equal(t, 5, log.OutputTokens)
				require.InDelta(t, log.TotalCost*rate, actualCost, 1e-8)
				if tc.transportFailure == "timeout" {
					wantCost := 0.0004
					if tc.twoAccounts {
						wantCost = 0.0006
					}
					require.InDelta(t, wantCost, actualCost, 1e-8, "preserve every submitted header-timeout surcharge across fresh attempts")
				}
				require.Len(t, settlement.commands, 1)
				cmd := <-settlement.commands
				require.Equal(t, key.ID, cmd.APIKeyID)
				require.Equal(t, user.ID, cmd.UserID)
				require.InDelta(t, actualCost, cmd.BalanceCost, 1e-8)
			} else if tc.metered {
				require.EqualValues(t, 1, upstreamCalls.Load())
				require.Zero(t, group2RPM)
				require.Len(t, usage.logs, 1)
				log := <-usage.logs
				require.NotNil(t, log.GroupID)
				usageGroup, actualCost, rate = *log.GroupID, log.ActualCost, log.RateMultiplier
				require.EqualValues(t, 1, usageGroup)
				require.Equal(t, 7, log.InputTokens)
				require.Equal(t, 3, log.OutputTokens)
				require.NotNil(t, log.ServiceTier)
				require.Equal(t, "priority", *log.ServiceTier)
				require.NotNil(t, log.UpstreamResponseModel)
				require.Equal(t, "gpt-5.1", *log.UpstreamResponseModel)
				require.NotNil(t, log.ReasoningEffort)
				require.Equal(t, "high", *log.ReasoningEffort)
				require.True(t, log.SLAExcluded, "metered failures must not count as successful requests")
				require.InDelta(t, 0.000125, actualCost, 1e-8, "priority rate must apply to the observed tokens")
				require.Len(t, settlement.commands, 1)
				require.InDelta(t, actualCost, (<-settlement.commands).BalanceCost, 1e-8)
			} else {
				require.Empty(t, usage.logs)
				require.Empty(t, settlement.commands)
				if tc.allFailing {
					require.Equal(t, 1, group1RPM)
					require.Equal(t, 1, group2RPM)
					require.EqualValues(t, 3, upstreamCalls.Load())
				} else {
					require.Zero(t, group2RPM)
				}
				if tc.upstreamStatus != 0 {
					require.Positive(t, upstreamCalls.Load(), "503 must come from an actual upstream HTTP response")
				} else {
					require.Zero(t, upstreamCalls.Load())
				}
			}
			require.EqualValues(t, upstreamCalls.Load(), len(upstreamRequests))
			for len(upstreamRequests) > 0 {
				var sent map[string]any
				require.NoError(t, json.Unmarshal([]byte(<-upstreamRequests), &sent))
				require.True(t, payload["input"] == sent["input"], "upstream input differs from the original text")
			}
			if tc.inputTokens > 0 {
				t.Logf("LONG_INPUT text_tokens=%d request_bytes=%d inputs_verified=%d", tc.inputTokens, len(body), upstreamCalls.Load())
			}
			t.Logf("LIVE_HTTP status=%d attempts=%d selected_groups=%v owner_reads=%d upstream_calls=%d user_rpm=%d group_rpm=[%d,%d] usage_group=%d rate=%.1f billed=%.8f slots_after=[0,0,0]", res.StatusCode, attempts.Load(), selected, ownerObservations, upstreamCalls.Load(), userRPM, group1RPM, group2RPM, usageGroup, rate, actualCost)
		})
	}
}

const failoverFixtureBody = `{"model":"fixture","input":"hello"}`

func failoverFixtureKey(group int64, count int) *service.APIKey {
	ids := make([]int64, count)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	return &service.APIKey{ID: 7, UserID: 8, GroupID: &group, GroupIDs: ids,
		Group: &service.Group{ID: group, Platform: service.PlatformOpenAI},
		User:  &service.User{ID: 8}}
}

func TestGroupFailoverHTTPFreshAttemptsAndReleaseOrder(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var events []string
	attempts := 0
	router.Use(func(c *gin.Context) {
		attempts++
		n := attempts
		_, exists := c.Get("attempt-only")
		require.False(t, exists, "Gin state must not leak between attempts")
		require.Empty(t, c.GetHeader("X-Attempt-Only"))
		c.Set("attempt-only", true)
		c.Request.Header.Set("X-Attempt-Only", "mutated")
		events = append(events, fmt.Sprintf("auth%d", n))
		defer func() { events = append(events, fmt.Sprintf("release%d", n)) }()
		c.Next()
	})
	router.POST("/v1/responses", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.Equal(t, failoverFixtureBody, string(body))
		state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
		key := failoverFixtureKey(int64(attempts), 2)
		require.True(t, state.Activate(key, body, true))
		state.Select(key)
		if attempts == 1 {
			require.True(t, state.CapacityMiss(c.Request.Context()))
			c.Header("X-Abandoned", "must-not-leak")
			c.JSON(503, gin.H{"error": "local capacity"})
			return
		}
		require.True(t, state.Excludes(1))
		state.Close()
		c.JSON(200, gin.H{"result": "served"})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(failoverFixtureBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	groupFailoverHandler(router).ServeHTTP(rec, req)
	require.Equal(t, 200, rec.Code)
	require.JSONEq(t, `{"result":"served"}`, rec.Body.String())
	require.Empty(t, rec.Header().Get("X-Abandoned"))
	require.Empty(t, req.Header.Get("X-Attempt-Only"))
	require.Equal(t, []string{"auth1", "release1", "auth2", "release2"}, events)
}

func TestGroupFailoverOnlyExactAliasPaths(t *testing.T) {
	for _, uri := range []string{"/v1/v1/responses", "/responses?", "/responses?a=b", "/%72esponses", "//responses", "/chat/completions"} {
		req := httptest.NewRequest(http.MethodPost, uri, nil)
		req.URL.Path = "/v1/responses"
		groupFailoverHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			require.Nil(t, service.APIKeyGroupFailoverFromContext(r.Context()), uri)
		})).ServeHTTP(httptest.NewRecorder(), req)
	}
}

func TestGroupFailoverHTTPNeverRetriesOutputOrUpstreamErrors(t *testing.T) {
	for _, mode := range []string{"502", "503", "flush", "sse", "headers", "empty200"} {
		t.Run(mode, func(t *testing.T) {
			router := gin.New()
			attempts := 0
			router.POST("/v1/responses", func(c *gin.Context) {
				attempts++
				state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
				key := failoverFixtureKey(1, 3)
				require.True(t, state.Activate(key, []byte(failoverFixtureBody), true))
				state.Select(key)
				switch mode {
				case "502", "503":
					state.Close() // the handler closes eligibility before upstream dispatch
					if mode == "502" {
						c.String(502, "upstream")
					} else {
						c.String(503, "upstream")
					}
				case "flush":
					c.Writer.Flush()
				case "sse":
					c.String(200, ": heartbeat\n\n")
					c.Writer.Flush()
				case "headers":
					c.Writer.WriteHeader(204)
					c.Writer.WriteHeaderNow()
				case "empty200":
					c.Writer.WriteHeader(200)
					c.Writer.WriteHeaderNow()
				}
				require.False(t, state.CapacityMiss(c.Request.Context()))
			})
			rec := httptest.NewRecorder()
			groupFailoverHandler(router).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(failoverFixtureBody)))
			require.Equal(t, 1, attempts)
		})
	}
}

func TestGroupFailoverHTTPExhaustionAndCancellationPreserveError(t *testing.T) {
	for _, tc := range []struct {
		name         string
		groups, want int
		cancel       bool
	}{
		{"two_groups", 2, 2, false}, {"all_five", 5, 5, false}, {"all_twenty", 20, 20, false}, {"canceled", 3, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			router := gin.New()
			attempts, released := 0, 0
			router.Use(func(c *gin.Context) { defer func() { released++ }(); c.Next() })
			router.POST("/v1/responses", func(c *gin.Context) {
				attempts++
				state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
				key := failoverFixtureKey(int64(attempts), tc.groups)
				require.True(t, state.Activate(key, []byte(failoverFixtureBody), true))
				state.Select(key)
				require.True(t, state.CapacityMiss(c.Request.Context()))
				c.String(503, "capacity-%d", attempts)
				if tc.cancel {
					cancel()
				}
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(failoverFixtureBody)).WithContext(ctx)
			groupFailoverHandler(router).ServeHTTP(rec, req)
			require.Equal(t, tc.want, attempts)
			require.Equal(t, attempts, released)
			require.Equal(t, 503, rec.Code)
			require.Equal(t, fmt.Sprintf("capacity-%d", attempts), rec.Body.String())
		})
	}
}

func TestGroupFailoverHTTPPendingErrorFlushPreserves503(t *testing.T) {
	for _, mode := range []string{"gateway_flush", "closed_flush", "unwrap_flush"} {
		t.Run(mode, func(t *testing.T) {
			router := gin.New()
			attempts := 0
			router.POST("/v1/responses", func(c *gin.Context) {
				attempts++
				state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
				key := failoverFixtureKey(1, 3)
				require.True(t, state.Activate(key, []byte(failoverFixtureBody), true))
				state.Select(key)
				require.True(t, state.CapacityMiss(c.Request.Context()))
				c.Header("X-Local-Capacity", "preserved")
				c.String(503, "local capacity exhausted")
				require.True(t, state.CertifiedMiss())
				switch mode {
				case "gateway_flush":
					require.NoError(t, service.FlushGatewayResponse(c.Writer))
				case "closed_flush":
					state.Close()
					c.Writer.Flush()
				case "unwrap_flush":
					unwrapper, ok := c.Writer.(interface{ Unwrap() http.ResponseWriter })
					require.True(t, ok)
					attempt := unwrapper.Unwrap()
					underlying := attempt.(interface{ Unwrap() http.ResponseWriter }).Unwrap()
					require.NoError(t, http.NewResponseController(underlying).Flush())
				}
				require.False(t, state.CertifiedMiss())
			})
			rec := httptest.NewRecorder()
			groupFailoverHandler(router).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(failoverFixtureBody)))
			require.Equal(t, 1, attempts)
			require.Equal(t, 503, rec.Code)
			require.Equal(t, "local capacity exhausted", rec.Body.String())
			require.Equal(t, "preserved", rec.Header().Get("X-Local-Capacity"))
			require.True(t, rec.Flushed)
		})
	}
}

func TestGroupFailoverHTTPRecoveredCleanupPanicIsTerminal(t *testing.T) {
	for _, failure := range []any{"fixture cleanup failure", &net.OpError{Op: "write", Err: &os.SyscallError{Syscall: "write", Err: errors.New("broken pipe")}}} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			router := gin.New()
			router.Use(middleware.Recovery())
			attempts := 0
			router.Use(func(c *gin.Context) {
				attempts++
				c.Next()
				panic(failure)
			})
			router.POST("/v1/responses", func(c *gin.Context) {
				state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
				require.True(t, state.Activate(failoverFixtureKey(int64(attempts), 3), []byte(failoverFixtureBody), true))
				state.Select(failoverFixtureKey(int64(attempts), 3))
				require.True(t, state.CapacityMiss(c.Request.Context()))
				c.String(503, "local capacity")
			})
			rec := httptest.NewRecorder()
			groupFailoverHandler(router).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(failoverFixtureBody)))
			require.Equal(t, 1, attempts, "a recovered middleware/cleanup panic must never authorize replay")
			require.Equal(t, 503, rec.Code)
		})
	}
}

func TestGroupFailoverHTTPTargetPolicyDenialIsTerminal(t *testing.T) {
	router := gin.New()
	attempts, forwarded := 0, 0
	router.Use(func(c *gin.Context) {
		attempts++
		if attempts == 2 {
			c.AbortWithStatusJSON(403, gin.H{"error": "target policy"})
			return
		}
		c.Next()
	})
	router.POST("/v1/responses", func(c *gin.Context) {
		state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
		key := failoverFixtureKey(1, 3)
		require.True(t, state.Activate(key, []byte(failoverFixtureBody), true))
		state.Select(key)
		if state.CapacityMiss(c.Request.Context()) {
			c.String(503, "capacity")
			return
		}
		forwarded++
	})
	rec := httptest.NewRecorder()
	groupFailoverHandler(router).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(failoverFixtureBody)))
	require.Equal(t, 2, attempts)
	require.Zero(t, forwarded)
	require.Equal(t, 403, rec.Code)
	require.JSONEq(t, `{"error":"target policy"}`, rec.Body.String())
}
