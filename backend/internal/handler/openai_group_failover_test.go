//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type groupFailoverAccountRepo struct {
	openAIWSFailoverHandlerAccountRepoStub
	groups       []int64
	filterGroups bool
}

func (r *groupFailoverAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]service.Account, error) {
	r.groups = append(r.groups, groupID)
	if r.filterGroups {
		var out []service.Account
		for _, a := range r.accounts {
			for _, id := range a.GroupIDs {
				if id == groupID {
					out = append(out, a)
					break
				}
			}
		}
		return out, nil
	}
	if groupID == 3131 {
		return nil, nil
	}
	return r.ListSchedulableByPlatform(ctx, platform)
}

type groupFailoverUpstream struct {
	service.HTTPUpstream
	status    int
	calls     []int64
	err       error
	statuses  map[int64]int
	afterCall func(int64)
}

func (u *groupFailoverUpstream) Do(_ *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, id)
	if u.afterCall != nil {
		u.afterCall(id)
	}
	if u.err != nil {
		return nil, u.err
	}
	status := u.status
	if value, ok := u.statuses[id]; ok {
		status = value
	}
	body := `{"id":"resp_group_2","object":"response","model":"gpt-5.1","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	if status >= 400 {
		body = `{"error":{"message":"upstream failure"}}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func newGroupFailoverHandler(t *testing.T, upstream *groupFailoverUpstream) (*OpenAIGatewayHandler, *groupFailoverAccountRepo) {
	return newGroupFailoverHandlerWithConcurrency(t, upstream, nil)
}

func newGroupFailoverHandlerWithConcurrency(t *testing.T, upstream *groupFailoverUpstream, concurrency *service.ConcurrencyService) (*OpenAIGatewayHandler, *groupFailoverAccountRepo) {
	t.Helper()
	if concurrency == nil {
		concurrency = service.NewConcurrencyService(nil)
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.SimpleMode.GroupIsolation = true
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.DisableOpenAITransportErrorCooldown = true
	repo := &groupFailoverAccountRepo{openAIWSFailoverHandlerAccountRepoStub: openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{{
		ID: 9911, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{3132},
		Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"},
		Extra:       map[string]any{"openai_passthrough": true},
	}}}}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, nil, cfg, nil, concurrency,
		service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billing,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	h.maxAccountSwitches = 1
	return h, repo
}

func groupFailoverContext(t *testing.T, state *service.APIKeyGroupFailover, groupID int64, body string, enabled bool) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	key := &service.APIKey{ID: 99, UserID: 100, AllowLongContext: true, GroupID: &groupID, GroupIDs: []int64{3131, 3132},
		User: &service.User{ID: 100, Status: service.StatusActive}, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive}}
	ctx := service.WithAPIKeyGroupFailover(context.Background(), state)
	ctx = context.WithValue(ctx, ctxkey.Group, key.Group)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyAPIKey), key)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 0})
	state.Activate(key, []byte(body), enabled)
	state.Select(key)
	return c, writer
}

func TestOpenAIGroupFailoverFirstCapacityMissBeforeBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	u := &groupFailoverUpstream{status: 200}
	h, repo := newGroupFailoverHandler(t, u)
	state := service.NewAPIKeyGroupFailover()
	body := `{"model":"gpt-5.1","input":"hello","stream":false}`
	c, rec := groupFailoverContext(t, state, 3131, body, true)
	// No initialized billing configuration: invoking billing would panic. A
	// certified miss must not execute billing or increment RPM at all.
	billing := h.billingCacheService
	h.billingCacheService = &service.BillingCacheService{}
	h.Responses(c)
	require.Equal(t, 503, rec.Code, rec.Body.String())
	require.True(t, state.CertifiedMiss(), rec.Body.String())
	require.Empty(t, u.calls)
	require.Contains(t, repo.groups, int64(3131))
	require.Equal(t, []byte(body), state.Next(context.Background()))
	h.billingCacheService = billing
	c, rec = groupFailoverContext(t, state, 3132, body, true)
	h.Responses(c)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, []int64{9911}, u.calls)
	require.False(t, state.CertifiedMiss())
	require.Nil(t, state.Next(context.Background()))
}

type groupFailoverAuditProbe struct {
	groups              []int64
	block, panicOnCheck bool
}

func (p *groupFailoverAuditProbe) Check(_ context.Context, request securityaudit.Request) (*securityaudit.LegacyDecision, error) {
	p.groups = append(p.groups, *request.GroupID)
	if p.panicOnCheck {
		panic("fixture audit panic")
	}
	return &securityaudit.LegacyDecision{Allowed: !p.block, Blocked: p.block, StatusCode: 403, Message: "fixture audit"}, nil
}

func TestOpenAIGroupFailoverAuditAndUserLease(t *testing.T) {
	for _, mode := range []string{"allow", "deny", "panic"} {
		t.Run(mode, func(t *testing.T) {
			u := &groupFailoverUpstream{status: 200}
			cache := &concurrencyCacheMock{
				acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
				acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
			}
			h, repo := newGroupFailoverHandlerWithConcurrency(t, u, service.NewConcurrencyService(cache))
			repo.accounts[0].Concurrency = 1
			probe := &groupFailoverAuditProbe{block: mode == "deny", panicOnCheck: mode == "panic"}
			h.securityAuditCoordinator = securityaudit.NewCoordinator(probe, nil)
			state := service.NewAPIKeyGroupFailover()
			body := `{"model":"gpt-5.1","input":"hello","stream":false}`
			c, rec := groupFailoverContext(t, state, 3131, body, true)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
			h.Responses(c)
			require.Equal(t, 503, rec.Code)
			require.Empty(t, probe.groups, "failed group must not dispatch audit/moderation")
			require.EqualValues(t, 1, atomic.LoadInt32(&cache.releaseUserCalled))
			require.NotNil(t, state.Next(context.Background()))
			c, rec = groupFailoverContext(t, state, 3132, body, true)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
			h.Responses(c)
			require.Equal(t, []int64{3132}, probe.groups, "audit runs once in final target scope")
			require.EqualValues(t, 2, atomic.LoadInt32(&cache.releaseUserCalled))
			require.EqualValues(t, 1, atomic.LoadInt32(&cache.releaseAccountCalled), "audit success/rejection/panic releases selected account once")
			require.False(t, state.CertifiedMiss())
			if mode == "allow" {
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Len(t, u.calls, 1)
			} else {
				require.GreaterOrEqual(t, rec.Code, 400)
				require.Empty(t, u.calls)
			}
		})
	}
}

func TestOpenAIGroupFailoverUpstreamErrors(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 408, 409, 422, 429, 500, 502, 503, 504, 529} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			u := &groupFailoverUpstream{status: status}
			h, _ := newGroupFailoverHandler(t, u)
			state := service.NewAPIKeyGroupFailover()
			c, rec := groupFailoverContext(t, state, 3132, `{"model":"gpt-5.1","input":"hello","stream":false}`, true)
			h.Responses(c)
			require.Len(t, u.calls, 1)
			require.True(t, state.CertifiedMiss(), rec.Body.String())
			require.NotNil(t, state.Next(context.Background()))
		})
	}
	for _, tc := range []struct {
		name  string
		err   error
		retry bool
	}{
		{"connection", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("fixture connection refused")}, true},
		{"deadline", context.DeadlineExceeded, true},
		{"eof", io.EOF, true},
		{"local_failure", errors.New("local dependency unavailable"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &groupFailoverUpstream{err: tc.err}
			h, _ := newGroupFailoverHandler(t, u)
			state := service.NewAPIKeyGroupFailover()
			c, rec := groupFailoverContext(t, state, 3132, `{"model":"gpt-5.1","input":"hello","stream":false}`, true)
			h.Responses(c)
			require.NotEmpty(t, u.calls)
			require.Equal(t, tc.retry, state.CertifiedMiss(), rec.Body.String())
		})
	}
}

func TestOpenAIGroupFailoverPrefersOtherAccountsInGroup(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		maxSwitches                               int
		recoverSecond, poolRetry, cancel, enabled bool
		want                                      []int64
		cross                                     bool
	}{
		{"same_group_recovers", 3, true, false, false, true, []int64{9911, 9912}, false},
		{"candidate_exhausted", 3, false, false, false, true, []int64{9911, 9912}, true},
		{"switch_cap", 1, false, false, false, true, []int64{9911, 9912}, true},
		{"no_account_switch_budget", 0, false, false, false, true, []int64{9911}, true},
		{"other_account_before_pool_retry", 3, true, true, false, true, []int64{9911, 9912}, false},
		{"only_available_pool_account", 3, false, true, false, true, []int64{9911}, true},
		{"held_error_recovers", 3, true, false, false, true, []int64{9911, 9912}, false},
		{"held_error_exhausted", 3, false, false, false, true, []int64{9911, 9912}, true},
		{"last_group_recovers", 3, true, false, false, true, []int64{9911, 9912}, false},
		{"same_account_recovers", 3, false, true, false, true, []int64{9911, 9911}, false},
		{"later_local_error_not_certified", 3, false, false, false, true, []int64{9911, 9912}, false},
		{"disabled_preserves_legacy", 3, false, true, false, false, []int64{9911, 9911, 9912}, false},
		{"cancel_stops_all_retries", 3, false, false, true, true, []int64{9911}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &groupFailoverUpstream{status: 503, statuses: map[int64]int{9921: 200}}
			if strings.HasPrefix(tc.name, "held_error_") {
				u.status = http.StatusBadRequest // unclassified upstream rejection, not an invalid client request
			}
			if tc.recoverSecond {
				u.statuses[9912] = 200
			}
			cache := &concurrencyCacheMock{
				acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
				acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
			}
			h, repo := newGroupFailoverHandlerWithConcurrency(t, u, service.NewConcurrencyService(cache))
			h.maxAccountSwitches = tc.maxSwitches
			repo.filterGroups = true
			base := repo.accounts[0]
			repo.accounts = nil
			for i, id := range []int64{9911, 9912, 9921} {
				a := base
				a.ID, a.Priority, a.Concurrency = id, i+1, 1
				a.GroupIDs = []int64{3131}
				if id == 9921 {
					a.GroupIDs = []int64{3132}
				}
				a.Credentials = map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"}
				if id == 9912 && tc.name == "only_available_pool_account" {
					a.Schedulable = false // two configured accounts, just one eligible
				}
				if id == 9911 && tc.poolRetry {
					a.Credentials["pool_mode"] = true
					a.Credentials["pool_mode_retry_count"] = float64(1)
					a.Credentials["pool_mode_retry_status_codes"] = []any{float64(503)}
				}
				repo.accounts = append(repo.accounts, a)
			}
			if tc.name == "switch_cap" {
				extra := repo.accounts[1]
				extra.ID, extra.Priority = 9913, 3
				repo.accounts = append(repo.accounts, extra)
				u.statuses[9913] = 200 // healthy but must not bypass the old switch budget
			}
			state := service.NewAPIKeyGroupFailover()
			body := `{"model":"gpt-5.1","input":"hello","stream":false}`
			if tc.name == "last_group_recovers" || tc.name == "same_account_recovers" {
				groupFailoverContext(t, state, 3132, body, true)
				require.True(t, state.CapacityMiss(context.Background()))
				require.NotNil(t, state.Next(context.Background()))
			}
			c, rec := groupFailoverContext(t, state, 3131, body, tc.enabled)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
			ctx, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			u.afterCall = func(id int64) {
				require.False(t, state.CertifiedMiss(), "cross-group must not be certified while the old account loop is still sending")
				if tc.name == "same_account_recovers" && len(u.calls) == 2 {
					u.statuses[9911] = 200
				}
				if tc.name == "later_local_error_not_certified" && id == 9912 {
					u.err = errors.New("local fixture dependency failure")
				}
				if tc.cancel {
					cancel()
				}
			}
			h.Responses(c)
			require.Equal(t, tc.want, u.calls)
			require.Equal(t, tc.cross, state.CertifiedMiss(), rec.Body.String())
			require.EqualValues(t, len(tc.want), atomic.LoadInt32(&cache.releaseAccountCalled))
			require.EqualValues(t, 1, atomic.LoadInt32(&cache.releaseUserCalled))
			if !tc.cross && (tc.recoverSecond || tc.name == "same_account_recovers") {
				require.Equal(t, 200, rec.Code, rec.Body.String())
			}
			if !tc.cross {
				require.Nil(t, state.Next(ctx))
				return
			}
			require.Equal(t, []byte(body), state.Next(ctx))
			c, rec = groupFailoverContext(t, state, 3132, body, tc.enabled)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
			h.Responses(c)
			require.Equal(t, 200, rec.Code, rec.Body.String())
			require.Equal(t, append(tc.want, int64(9921)), u.calls)
			require.EqualValues(t, len(u.calls), atomic.LoadInt32(&cache.releaseAccountCalled))
			require.EqualValues(t, 2, atomic.LoadInt32(&cache.releaseUserCalled))
		})
	}
}

// A full queue can expire inside the last cache poll, not just in the timer select.
type groupQueuePollCache struct {
	helperConcurrencyCacheStub
	poll func(context.Context) error
}

func (s *groupQueuePollCache) AcquireAccountSlot(ctx context.Context, _ int64, _ int, _ string) (bool, error) {
	s.accountAcquireCalls++
	return false, s.poll(ctx)
}

func TestOpenAIGroupFailoverAccountQueuePollDeadline(t *testing.T) {
	for _, mode := range []string{"poll", "immediate", "parent", "client_deadline", "dependency", "cache_error", "disabled", "last_group"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state := service.NewAPIKeyGroupFailover()
				defer state.Close()
				body := `{"model":"gpt-5.1","input":"hello","stream":true}`
				if mode == "last_group" {
					groupFailoverContext(t, state, 3132, body, true)
					require.True(t, state.CapacityMiss(t.Context()))
					require.NotNil(t, state.Next(t.Context()))
				}
				c, _ := groupFailoverContext(t, state, 3131, body, mode != "disabled")
				parent, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
				defer cancel()
				c.Request = c.Request.WithContext(parent)
				wait := time.Second
				if mode == "client_deadline" {
					wait = 3 * time.Second
				}
				cacheErr := errors.New("cache unavailable")
				cache := &groupQueuePollCache{}
				cache.poll = func(ctx context.Context) error {
					if cache.accountAcquireCalls == 1 && mode != "immediate" {
						return nil // full; wait for the first backoff
					}
					switch mode {
					case "dependency":
						return context.DeadlineExceeded // cache's own deadline, queue still live
					case "parent":
						cancel()
					}
					<-ctx.Done()
					if mode == "cache_error" {
						return cacheErr
					}
					return ctx.Err()
				}
				helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, 0)
				started := false
				release, err := helper.AcquireAccountSlotWithWaitTimeout(c, 12, 1, wait, true, &started)
				require.Nil(t, release)
				require.False(t, started)
				switch mode {
				case "parent":
					require.ErrorIs(t, err, context.Canceled)
				case "cache_error":
					require.ErrorIs(t, err, cacheErr)
				case "dependency", "client_deadline", "disabled", "last_group":
					require.ErrorIs(t, err, context.DeadlineExceeded)
				default:
					var capacity *ConcurrencyError
					require.ErrorAs(t, err, &capacity)
					require.True(t, capacity.IsTimeout)
					require.Equal(t, "account", capacity.SlotType)
					require.True(t, groupAccountCapacityMiss(c, started))
				}
			})
		})
	}
}

func TestOpenAIGroupFailoverDisabledWrittenCanceled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{"disabled", "flushed", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			u := &groupFailoverUpstream{status: 502}
			h, _ := newGroupFailoverHandler(t, u)
			state := service.NewAPIKeyGroupFailover()
			group := int64(3131)
			c, rec := groupFailoverContext(t, state, group, `{"model":"gpt-5.1","input":"hello","stream":false}`, mode != "disabled")
			if mode == "flushed" {
				c.Writer.Flush()
			}
			if mode == "canceled" {
				ctx, cancel := context.WithCancel(c.Request.Context())
				cancel()
				c.Request = c.Request.WithContext(ctx)
			}
			h.Responses(c)
			require.False(t, state.CertifiedMiss(), rec.Body.String())
			require.Nil(t, state.Next(context.Background()))
			require.Empty(t, u.calls)
		})
	}
}
