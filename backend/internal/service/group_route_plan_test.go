package service

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type qualityPolicyStub bool

func (p qualityPolicyStub) APIKeyMultiGroupEnabled(context.Context) (bool, error) { return true, nil }
func (p qualityPolicyStub) APIKeyGroupQualityRoutingEnabled(context.Context) bool { return bool(p) }

type routeBindingFake struct {
	values map[string]string
	fail   bool
}

func (b *routeBindingFake) GetRouteGroupBinding(_ context.Context, k string) (string, error) {
	if b.fail {
		return "", errors.New("redis offline")
	}
	return b.values[k], nil
}
func (b *routeBindingFake) SetRouteGroupBinding(_ context.Context, k, v string, _ time.Duration) error {
	if b.fail {
		return errors.New("redis offline")
	}
	b.values[k] = v
	return nil
}
func (b *routeBindingFake) DeleteRouteGroupBinding(_ context.Context, k, v string) error {
	if b.values[k] == v {
		delete(b.values, k)
	}
	return nil
}

type qualityRouterStub struct {
	multiGroupRouterStub
	bindings *routeBindingFake
}

func (r qualityRouterStub) RouteGroupBindings() RouteGroupBindingCache { return r.bindings }

func routeFixture() (*APIKeyService, *APIKey, *routeBindingFake, *fakeRouteQualitySource) {
	groups := map[int64]*Group{1: {ID: 1, Status: StatusActive, RateMultiplier: 1}, 2: {ID: 2, Status: StatusActive, RateMultiplier: 1.1}}
	primary := int64(1)
	key := &APIKey{ID: 11, UserID: 7, GroupID: &primary, GroupIDs: []int64{1, 2}, Group: groups[1], User: &User{ID: 7, Balance: 10}}
	bindings := &routeBindingFake{values: map[string]string{}}
	src := &fakeRouteQualitySource{snapshot: map[int64]GroupRouteQualitySnapshot{}}
	svc := &APIKeyService{groupRepo: multiGroupRepoStub{groups: groups}, groupPolicy: qualityPolicyStub(true), groupRouter: qualityRouterStub{multiGroupRouterStub{1: {Available: true}, 2: {Available: true}}, bindings}, groupRouteQuality: NewGroupRouteQualityCache(src)}
	return svc, key, bindings, src
}
func setRouteQuality(t *testing.T, svc *APIKeyService, src *fakeRouteQualitySource, one, two float64) {
	t.Helper()
	for id, success := range map[int64]float64{1: one, 2: two} {
		src.snapshot[id] = GroupRouteQualitySnapshot{ByModel: map[string]GroupRouteQuality{"fixture-model": {SuccessRate: success, CacheRate: success, TTFTMs: 1000, Samples: 100, ObservedAt: time.Now()}}}
	}
	require.NoError(t, svc.groupRouteQuality.Refresh(context.Background()))
}
func selectQualityRoute(t *testing.T, svc *APIKeyService, key *APIKey, session string) (*APIKey, *GroupRouteRequest) {
	t.Helper()
	ctx, request := WithGroupRouteRequest(context.Background(), session, "/v1/responses:POST:auto")
	got, err := svc.SelectRequestGroup(ctx, key, []string{"fixture-model"}, "token", nil, nil, true)
	require.NoError(t, err)
	ConfirmGroupRouteServed(ctx, got)
	return got, request
}
func TestGroupQualityRouteLiveSelectionAndAffinity(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	got, _ := selectQualityRoute(t, svc, key, "fixture-session")
	require.EqualValues(t, 2, *got.GroupID)
	require.EqualValues(t, 1, *key.GroupID, "shared auth must not mutate")
	setRouteQuality(t, svc, src, 1, 0.8)
	got, request := selectQualityRoute(t, svc, key, "fixture-session")
	require.EqualValues(t, 2, *got.GroupID, "healthy session stays put")
	got, _ = selectQualityRoute(t, svc, key, "new-session")
	require.EqualValues(t, 1, *got.GroupID)
	request.ForgetOnFailure(context.Background())
	got, _ = selectQualityRoute(t, svc, key, "fixture-session")
	require.EqualValues(t, 1, *got.GroupID, "failure permits fresh scoring")
	require.Len(t, bindings.values, 2)
	for k := range bindings.values {
		require.Len(t, k, 64)
		require.NotContains(t, k, "fixture-session")
	}
}
func TestGroupQualityRouteCannotBypassGates(t *testing.T) {
	for _, mode := range []string{"revoked", "inactive", "model", "capacity", "busy", "price", "unhealthy"} {
		t.Run(mode, func(t *testing.T) {
			svc, key, _, src := routeFixture()
			setRouteQuality(t, svc, src, 0, 1)
			got, _ := selectQualityRoute(t, svc, key, "session")
			require.EqualValues(t, 2, *got.GroupID)
			setRouteQuality(t, svc, src, 1, 0.8)
			group := requireQualityGroups(t, svc)[2]
			switch mode {
			case "revoked":
				group.IsExclusive = true
			case "inactive":
				group.Status = "inactive"
			case "model":
				svc.userGroupRateRepo = multiGroupRateStub{denied: map[int64][]string{2: {"fixture-model"}}}
			case "capacity":
				requireQualityRouter(t, svc).multiGroupRouterStub[2] = APIKeyGroupAvailability{}
			case "busy":
				requireQualityRouter(t, svc).multiGroupRouterStub[2] = APIKeyGroupAvailability{Available: true, Busy: true}
			case "price":
				group.RateMultiplier = 5
			case "unhealthy":
				setRouteQuality(t, svc, src, 1, 0.1)
			}
			got, _ = selectQualityRoute(t, svc, key, "session")
			require.EqualValues(t, 1, *got.GroupID)
		})
	}
}
func TestGroupQualityRouteLegacyAndRedisFailure(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	svc.groupPolicy = qualityPolicyStub(false)
	got, _ := selectQualityRoute(t, svc, key, "session")
	require.EqualValues(t, 1, *got.GroupID)
	require.Empty(t, bindings.values)
	svc.groupPolicy = qualityPolicyStub(true)
	bindings.fail = true
	got, _ = selectQualityRoute(t, svc, key, "session")
	require.EqualValues(t, 2, *got.GroupID)
	ctx, request := WithGroupRouteRequest(context.Background(), "session", "ws")
	request.PreserveOwner = true
	got, err := svc.SelectRequestGroup(ctx, key, []string{"fixture-model"}, "token", nil, nil, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, *got.GroupID)
	got, err = svc.SelectRequestGroup(ctx, key, nil, "token", nil, nil, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, *got.GroupID, "model-less WS keeps old choice")
}
func TestGroupQualityLowSampleStaleAndUnknownModel(t *testing.T) {
	svc, key, _, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	for _, mode := range []string{"low", "stale", "future", "other"} {
		q := src.snapshot[2].ByModel["fixture-model"]
		q.ObservedAt = time.Now()
		q.Samples = 100
		switch mode {
		case "low":
			q.Samples = 19
		case "stale":
			q.ObservedAt = time.Now().Add(-6 * time.Minute)
		case "future":
			q.ObservedAt = time.Now().Add(time.Minute)
		case "other":
			q.Model = "other"
		}
		snapshot := GroupRouteQualitySnapshot{ByModel: map[string]GroupRouteQuality{"fixture-model": q}}
		if mode == "other" {
			snapshot.ByModel = map[string]GroupRouteQuality{"other": q}
		}
		_, known := snapshot.lookup("fixture-model")
		require.False(t, known, mode)
	}
	svc.groupRouteQuality.fetchedAt = time.Now().Add(-6 * time.Minute)
	// Prevent a refresh in this check: verifies failure throttling can't revive old data.
	svc.groupRouteQuality.lastAttempt = time.Now()
	got, _ := selectQualityRoute(t, svc, key, "")
	require.EqualValues(t, 1, *got.GroupID)
}
func TestGroupQualityBindingFailureDoesNotDeleteNewChoice(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	_, r := selectQualityRoute(t, svc, key, "session")
	bindings.values[r.bindingKey] = "new-concurrent-choice"
	r.ForgetOnFailure(context.Background())
	require.Equal(t, "new-concurrent-choice", bindings.values[r.bindingKey])
}
func BenchmarkGroupRouteRanking20(b *testing.B) {
	ids := make([]int64, 20)
	scores := map[int64]float64{}
	for i := range ids {
		ids[i] = int64(i + 1)
		scores[ids[i]] = float64(i) / 20
	}
	b.ReportAllocs()
	for b.Loop() {
		rankRouteGroups(ids, scores)
	}
}

func TestGroupQualityBindingRequiresSuccessfulActualGroup(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	ctx, _ := WithGroupRouteRequest(context.Background(), "session", "http")
	got, err := svc.SelectRequestGroup(ctx, key, []string{"fixture-model"}, "token", nil, nil, true)
	require.NoError(t, err)
	require.Empty(t, bindings.values, "selection is not service success")
	ConfirmGroupRouteServed(ctx, key)
	require.Empty(t, bindings.values, "fallback or other group cannot bind selected group")
	ConfirmGroupRouteServed(ctx, got)
	require.Len(t, bindings.values, 1)
}

type routeSubscriptionStub struct{ UserSubscriptionRepository }

func (routeSubscriptionStub) GetActiveByUserIDAndGroupID(_ context.Context, userID, groupID int64) (*UserSubscription, error) {
	return &UserSubscription{UserID: userID, GroupID: groupID, Status: StatusActive}, nil
}
func TestGroupQualityUsesUserOverrideAndPeakRateForBinding(t *testing.T) {
	svc, key, _, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	svc.userGroupRateRepo = multiGroupRateStub{rates: map[int64]float64{2: 0.25}}
	got, r := selectQualityRoute(t, svc, key, "session")
	require.EqualValues(t, 2, *got.GroupID)
	require.Contains(t, r.selected, "2:0.25:", "effective user rate, not group default")
	// Peak calculation remains in SelectRequestGroup before the quality layer.
	group := requireQualityGroups(t, svc)[2]
	group.SubscriptionType = SubscriptionTypeSubscription
	group.PeakRateEnabled = true
	group.PeakStart = "00:00"
	group.PeakEnd = "23:59"
	group.PeakRateMultiplier = 3
	svc.userSubRepo = routeSubscriptionStub{}
	got, r = selectQualityRoute(t, svc, key, "session")
	require.EqualValues(t, 2, *got.GroupID)
	want := 0.25 * group.PeakMultiplierAt(time.Now())
	require.Equal(t, routeBindingValue(apiKeyGroupCandidate{key: got, rate: want}), r.selected)
}
func TestGroupQualityBindingIsolatesKeyModelProtocolTier(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	for _, scope := range []string{"responses:POST:auto", "responses:POST:priority", "responses:GET:", "messages:POST:"} {
		ctx, _ := WithGroupRouteRequest(context.Background(), "same-session", scope)
		got, err := svc.SelectRequestGroup(ctx, key, []string{"fixture-model"}, "token", nil, nil, true)
		require.NoError(t, err)
		ConfirmGroupRouteServed(ctx, got, "fixture-model")
	}
	copyKey := *key
	copyKey.ID++
	selectQualityRoute(t, svc, &copyKey, "same-session")
	require.Len(t, bindings.values, 5)
}

func TestGroupQualityWSModelChangeCannotBindUnservedHandshakeModel(t *testing.T) {
	svc, key, bindings, src := routeFixture()
	setRouteQuality(t, svc, src, 0, 1)
	ctx, _ := WithGroupRouteRequest(context.Background(), "session", "/v1/responses:GET:")
	got, err := svc.SelectRequestGroup(ctx, key, []string{"fixture-model"}, "token", nil, nil, false)
	require.NoError(t, err)
	ConfirmGroupRouteServed(ctx, got, "other-model")
	require.Empty(t, bindings.values)
	ConfirmGroupRouteServed(ctx, got, "fixture-model")
	require.Len(t, bindings.values, 1)
}

type boundedQualityProbe struct {
	entered chan struct{}
	calls   atomic.Int32
}

func (p *boundedQualityProbe) ProbeAPIKeyGroup(ctx context.Context, _ *Group, _, _ string) (APIKeyGroupAvailability, error) {
	p.calls.Add(1)
	p.entered <- struct{}{}
	<-ctx.Done()
	return APIKeyGroupAvailability{}, ctx.Err()
}
func TestGroupQualityAdditionalScansHaveFixedConcurrencyBudget(t *testing.T) {
	svc, key, _, _ := routeFixture()
	probe := &boundedQualityProbe{entered: make(chan struct{}, 8)}
	svc.groupRouter = probe
	candidate := apiKeyGroupCandidate{key: key, rate: 1}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = svc.qualityRouteGroup(context.Background(), key, []apiKeyGroupCandidate{candidate}, []string{"fixture-model"}, "token")
		}()
	}
	for range 8 {
		<-probe.entered
	}
	for range 100 {
		_, handled, err := svc.qualityRouteGroup(context.Background(), key, []apiKeyGroupCandidate{candidate}, []string{"fixture-model"}, "token")
		require.NoError(t, err)
		require.False(t, handled, "busy quality scanner yields to legacy without starting another probe")
	}
	require.EqualValues(t, 8, probe.calls.Load())
	wg.Wait()
	require.Zero(t, svc.groupQualityActive.Load())
}

func requireQualityGroups(t *testing.T, svc *APIKeyService) map[int64]*Group {
	t.Helper()
	repo, ok := svc.groupRepo.(multiGroupRepoStub)
	require.True(t, ok)
	return repo.groups
}
func requireQualityRouter(t *testing.T, svc *APIKeyService) qualityRouterStub {
	t.Helper()
	router, ok := svc.groupRouter.(qualityRouterStub)
	require.True(t, ok)
	return router
}
