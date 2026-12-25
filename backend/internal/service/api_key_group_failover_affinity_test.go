package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type failoverAffinityBindings struct {
	*routeBindingFake
	reads, writes int
	ttl           time.Duration
}

func (b *failoverAffinityBindings) ReadRouteGroupBinding(ctx context.Context, k string) (string, error) {
	b.reads++
	return b.GetRouteGroupBinding(ctx, k)
}
func (b *failoverAffinityBindings) CompareAndSwapRouteGroupBinding(_ context.Context, k, expected, value string, ttl time.Duration) (bool, error) {
	if b.fail {
		return false, errors.New("fixture cache unavailable")
	}
	if old := b.values[k]; old != "" && old != expected {
		return false, nil
	}
	b.values[k], b.ttl = value, ttl
	b.writes++
	return true, nil
}

type failoverAffinityRouter struct {
	multiGroupRouterStub
	bindings *failoverAffinityBindings
}

func (r failoverAffinityRouter) RouteGroupBindings() RouteGroupBindingCache { return r.bindings }
func affinityGroups(s *APIKeyService) map[int64]*Group {
	repo, ok := s.groupRepo.(multiGroupRepoStub)
	if !ok {
		panic("groupRepo is not a multiGroupRepoStub")
	}
	return repo.groups
}
func failoverAffinityFixture() (*APIKeyService, *APIKey, *failoverAffinityBindings, failoverAffinityRouter) {
	s, k, b, _ := routeFixture()
	for _, g := range affinityGroups(s) {
		g.Platform = PlatformOpenAI
	}
	cache := &failoverAffinityBindings{routeBindingFake: b}
	r := failoverAffinityRouter{multiGroupRouterStub{1: {Available: true}, 2: {Available: true}}, cache}
	s.groupRouter = r
	s.groupPolicy = qualityPolicyStub(false)
	return s, k, cache, r
}
func newFailoverAffinityContext(t *testing.T, k *APIKey, session, model, scope, kind string, enabled bool) context.Context {
	t.Helper()
	s := NewAPIKeyGroupFailover()
	body, _ := json.Marshal(map[string]any{"model": model, "input": "standalone text"})
	require.Equal(t, enabled, s.Activate(k, body, enabled))
	ctx, r := WithGroupRouteRequest(WithAPIKeyGroupFailover(context.Background(), s), session, scope)
	r.FailoverSessionKind = kind
	return ctx
}
func selectAffinityGroup(t *testing.T, s *APIKeyService, k *APIKey, ctx context.Context, model string) *APIKey {
	t.Helper()
	got, err := s.SelectRequestGroup(ctx, k, []string{model}, "token", nil, func(k *APIKey) bool { return !APIKeyGroupFailoverFromContext(ctx).Excludes(*k.GroupID) }, true)
	require.NoError(t, err)
	APIKeyGroupFailoverFromContext(ctx).Select(got)
	return got
}
func confirmAffinity(ctx context.Context, k *APIKey, id int64) {
	ConfirmGroupFailoverServed(ctx, k, &Account{ID: id, Platform: PlatformOpenAI, GroupIDs: []int64{*k.GroupID}})
}

func TestGroupFailoverAffinitySuccessfulPairStableIndependentOfQuality(t *testing.T) {
	for _, quality := range []bool{false, true} {
		t.Run(map[bool]string{false: "quality_off", true: "quality_on"}[quality], func(t *testing.T) {
			svc, key, cache, router := failoverAffinityFixture()
			svc.groupPolicy = qualityPolicyStub(quality)
			router.multiGroupRouterStub[1] = APIKeyGroupAvailability{}
			ctx := newFailoverAffinityContext(t, key, "session-a", "fixture-model", "/v1/responses:POST:auto", "session", true)
			got := selectAffinityGroup(t, svc, key, ctx, "fixture-model")
			require.EqualValues(t, 2, *got.GroupID)
			require.Empty(t, cache.values, "selection is not success")
			APIKeyGroupFailoverFromContext(ctx).OutputStarted()
			confirmAffinity(ctx, got, 202)
			require.Equal(t, time.Hour, cache.ttl)
			require.Equal(t, 1, cache.writes)
			router.multiGroupRouterStub[1] = APIKeyGroupAvailability{Available: true}
			router.multiGroupRouterStub[2] = APIKeyGroupAvailability{Available: true, Busy: true, Load: 1}
			affinityGroups(svc)[1].RateMultiplier = .01
			affinityGroups(svc)[2].RateMultiplier = 5
			ctx = newFailoverAffinityContext(t, key, "session-a", "fixture-model", "/v1/responses:POST:auto", "session", true)
			got = selectAffinityGroup(t, svc, key, ctx, "fixture-model")
			require.EqualValues(t, 2, *got.GroupID, "recovered/cheaper/idle group must not steal active session")
			a := groupFailoverAffinityFromContext(ctx)
			require.NotContains(t, a.key, "session-a")
			gw := &OpenAIGatewayService{}
			account, err := gw.getStickySessionAccountID(ctx, got.GroupID, a.key)
			require.NoError(t, err)
			require.EqualValues(t, 202, account)
			require.NoError(t, gw.setStickySessionAccountID(ctx, got.GroupID, a.key, 203, time.Minute))
			require.NoError(t, gw.setStickySessionAccountIDIfUnchanged(ctx, got.GroupID, a.key, 203, time.Minute))
			require.NoError(t, gw.refreshStickySessionTTL(ctx, got.GroupID, a.key, time.Minute))
			require.NoError(t, gw.deleteStickySessionAccountID(ctx, got.GroupID, a.key))
			require.Equal(t, 1, cache.writes)
			confirmAffinity(ctx, got, 203)
			require.Equal(t, 2, cache.writes, "new successful account replaces pair")
		})
	}
}
func TestGroupFailoverAffinityIsolationAndGates(t *testing.T) {
	for _, mode := range []string{"same", "key", "user", "session", "model", "protocol", "tier", "identity_kind", "absent", "disabled", "owner", "revoked", "inactive", "model_denied", "unavailable", "cache_error"} {
		t.Run(mode, func(t *testing.T) {
			svc, key, cache, router := failoverAffinityFixture()
			router.multiGroupRouterStub[1] = APIKeyGroupAvailability{}
			ctx := newFailoverAffinityContext(t, key, "s", "m", "/v1/responses:POST:auto", "session", true)
			confirmAffinity(ctx, selectAffinityGroup(t, svc, key, ctx, "m"), 202)
			router.multiGroupRouterStub[1] = APIKeyGroupAvailability{Available: true}
			session, model, scope, kind, enabled := "s", "m", "/v1/responses:POST:auto", "session", true
			switch mode {
			case "key":
				key.ID++
			case "user":
				key.UserID++
			case "session":
				session = "different"
			case "model":
				model = "m-other"
			case "protocol":
				scope = "/other:POST:auto"
			case "tier":
				scope = "/v1/responses:POST:priority"
			case "identity_kind":
				kind = "thread"
			case "absent":
				session = ""
			case "disabled":
				enabled = false
			case "revoked":
				affinityGroups(svc)[2].IsExclusive = true
			case "inactive":
				affinityGroups(svc)[2].Status = "inactive"
			case "model_denied":
				svc.userGroupRateRepo = multiGroupRateStub{denied: map[int64][]string{2: {"m"}}}
			case "unavailable":
				router.multiGroupRouterStub[2] = APIKeyGroupAvailability{}
			case "cache_error":
				cache.fail = true
			}
			ctx = newFailoverAffinityContext(t, key, session, model, scope, kind, enabled)
			if mode == "owner" {
				r, _ := ctx.Value(groupRouteRequestKey{}).(*GroupRouteRequest)
				r.PreserveOwner = true
			}
			got := selectAffinityGroup(t, svc, key, ctx, model)
			want := int64(1)
			if mode == "same" {
				want = 2
			}
			require.Equal(t, want, *got.GroupID)
			if mode == "cache_error" {
				cache.fail = false
				confirmAffinity(ctx, got, 101)
				require.Equal(t, 1, cache.writes, "unknown observation cannot overwrite")
			}
		})
	}
}
func TestGroupFailoverAffinityAccountSchedulers(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		t.Run(advanced, func(t *testing.T) {
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			svc, key, cache, router := failoverAffinityFixture()
			router.multiGroupRouterStub[1] = APIKeyGroupAvailability{}
			ctx := newFailoverAffinityContext(t, key, "s", "gpt-5.1", "scope", "session", true)
			got := selectAffinityGroup(t, svc, key, ctx, "gpt-5.1")
			confirmAffinity(ctx, got, 202)
			ctx = newFailoverAffinityContext(t, key, "s", "gpt-5.1", "scope", "session", true)
			got = selectAffinityGroup(t, svc, key, ctx, "gpt-5.1")
			repo := &schedulerTestOpenAIAccountRepo{accounts: []Account{
				{ID: 201, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, GroupIDs: []int64{2}},
				{ID: 202, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 9, GroupIDs: []int64{2}},
			}}
			gw := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: repo, cache: &schedulerTestGatewayCache{}, concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced, "true")}
			hash := groupFailoverAffinitySessionHash(ctx)
			for _, excluded := range []map[int64]struct{}{nil, {202: {}}} {
				selection, _, err := gw.SelectAccountWithScheduler(ctx, got.GroupID, "", hash, "gpt-5.1", excluded, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.NotNil(t, selection)
				require.NotNil(t, selection.Account)
				want := int64(202)
				if excluded != nil {
					want = 201
				}
				require.Equal(t, want, selection.Account.ID)
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
				require.Equal(t, 1, cache.writes, "selection may not publish a failed candidate")
			}
		})
	}
}

func TestGroupFailoverAffinityCompletionMarkers(t *testing.T) {
	for _, body := range []string{`{"status":"completed"}`, `{"status":"incomplete"}`, `{"status":"failed"}`, `{}`, `{"status":"completed","error":{}}`, `invalid`} {
		svc, key, _, _ := failoverAffinityFixture()
		ctx := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
		got := selectAffinityGroup(t, svc, key, ctx, "m")
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil).WithContext(ctx)
		account := &Account{ID: 101, Platform: PlatformOpenAI, GroupIDs: []int64{*got.GroupID}}
		markGroupFailoverJSONCompleted(c, account, []byte(body))
		require.Equal(t, body == `{"status":"completed"}`, GroupFailoverResponseCompleted(c, 101, false))
		require.False(t, GroupFailoverResponseCompleted(c, 102, false))
		require.False(t, GroupFailoverResponseCompleted(c, 101, true))
	}
}

func TestGroupFailoverAffinityStreamCompletionDoesNotTrustDone(t *testing.T) {
	for _, events := range [][]string{
		{`[DONE]`},
		{`{"type":"response.incomplete","response":{"status":"incomplete"}}`, `[DONE]`},
		{`{"type":"response.completed","response":{"status":"completed"}}`, `[DONE]`},
		{`{"type":"response.completed","response":{"status":"completed"}}`, `{"type":"response.incomplete","response":{"status":"incomplete"}}`, `[DONE]`},
	} {
		svc, key, _, _ := failoverAffinityFixture()
		ctx := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
		selectAffinityGroup(t, svc, key, ctx, "m")
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil).WithContext(ctx)
		for _, event := range events {
			observeGroupFailoverStreamTerminal(c, &Account{ID: 101}, []byte(event))
		}
		MarkOpsStreamCompleted(c, 101) // old observability may treat DONE as success
		want := len(events) == 2 && events[0] == `{"type":"response.completed","response":{"status":"completed"}}`
		require.Equal(t, want, GroupFailoverResponseCompleted(c, 101, true), events)
		markGroupFailoverJSONCompleted(c, &Account{ID: 101}, []byte(`{"status":"completed"}`))
		require.True(t, GroupFailoverResponseCompleted(c, 101, false))
		resetGroupFailoverCompletion(c) // next Forward, even with the same account
		observeGroupFailoverStreamTerminal(c, &Account{ID: 101}, []byte(`[DONE]`))
		require.False(t, GroupFailoverResponseCompleted(c, 101, true))
		require.False(t, GroupFailoverResponseCompleted(c, 101, false))
	}
}

func TestGroupFailoverAffinityLateAttemptCannotOverwriteNewWinner(t *testing.T) {
	svc, key, cache, _ := failoverAffinityFixture()
	ctx := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
	got := selectAffinityGroup(t, svc, key, ctx, "m")
	confirmAffinity(ctx, got, 101)
	stale := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
	selectAffinityGroup(t, svc, key, stale, "m")
	newer := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
	newGot := selectAffinityGroup(t, svc, key, newer, "m")
	confirmAffinity(newer, newGot, 102)
	s := APIKeyGroupFailoverFromContext(stale)
	require.True(t, s.CapacityMiss(stale))
	body := s.Next(stale)
	require.NotNil(t, body)
	require.True(t, s.Activate(key, body, true))
	stale, r := WithGroupRouteRequest(stale, "s", "scope")
	r.FailoverSessionKind = "session"
	fallback := selectAffinityGroup(t, svc, key, stale, "m")
	require.EqualValues(t, 2, *fallback.GroupID)
	confirmAffinity(stale, fallback, 202)
	require.Equal(t, 2, cache.writes, "late fallback must retain original CAS baseline")
	fresh := newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
	selectAffinityGroup(t, svc, key, fresh, "m")
	require.EqualValues(t, 102, groupFailoverAffinityFromContext(fresh).value.AccountID)
	// Return to the original pair under a new revision (ABA). The old request
	// must still not replace it with its own late successful result.
	freshGot := selectAffinityGroup(t, svc, key, fresh, "m")
	confirmAffinity(fresh, freshGot, 101)
	confirmAffinity(stale, fallback, 202)
	require.Equal(t, 3, cache.writes)
	fresh = newFailoverAffinityContext(t, key, "s", "m", "scope", "session", true)
	selectAffinityGroup(t, svc, key, fresh, "m")
	cancelCtx, cancel := context.WithCancel(fresh)
	cancel()
	confirmAffinity(cancelCtx, newGot, 103)
	ConfirmGroupFailoverServed(fresh, newGot, &Account{ID: 103, Platform: PlatformOpenAI, GroupIDs: []int64{2}})
	APIKeyGroupFailoverFromContext(fresh).Close()
	confirmAffinity(fresh, newGot, 103)
	require.Equal(t, 3, cache.writes)
}
