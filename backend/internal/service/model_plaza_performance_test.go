//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlazaPerformanceWeightedWindow(t *testing.T) {
	start := time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)
	got := buildPlazaPerformance(start, []PlazaPerformanceHour{
		{Start: start.Add(-time.Hour), Success: 99},
		{Start: start, Success: 1, Errors: 1, TTFTSum: 200, TTFTCount: 1, DurationSum: 500, DurationCount: 1},
		{Start: start.Add(time.Hour), Errors: 2},
		{Start: start.Add(2 * time.Hour), TTFTSum: 1, TTFTCount: 1},
		{Start: start.Add(23 * time.Hour), Success: 6, TTFTSum: 1000, TTFTCount: 3, DurationSum: 1500, DurationCount: 4},
		{Start: start.Add(24 * time.Hour), Errors: 99},
	})
	require.Equal(t, start, got.Start)
	require.Equal(t, 3600, got.BucketSeconds)
	require.Len(t, got.Buckets, 24)
	require.Equal(t, 50.0, *got.Buckets[0].SuccessRate)
	require.Equal(t, 0.0, *got.Buckets[1].SuccessRate)
	require.Nil(t, got.Buckets[1].AvgTTFTMS)
	require.Nil(t, got.Buckets[1].AvgLatencyMS)
	require.Equal(t, PlazaPerformanceMetrics{}, got.Buckets[2])
	require.Equal(t, 100.0, *got.Buckets[23].SuccessRate)
	require.Equal(t, 70.0, *got.Summary.SuccessRate)
	require.Equal(t, 300.0, *got.Summary.AvgTTFTMS)
	require.Equal(t, 400.0, *got.Summary.AvgLatencyMS)
	require.Equal(t, PlazaPerformanceMetrics{}, buildPlazaPerformance(start, nil).Summary)
}

func TestPlazaPerformanceOutputRate(t *testing.T) {
	start := time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)
	hours := []PlazaPerformanceHour{
		{Start: start, Success: 10, DurationCount: 10, DurationSum: 10000, TTFTSum: 5000, TTFTCount: 10, OutputTokens: 500},
		{Start: start.Add(time.Hour), Success: 5, DurationCount: 5, DurationSum: 30000, OutputTokens: 600},
		{Start: start.Add(2 * time.Hour), Errors: 5},
	}
	got := buildPlazaPerformance(start, hours)
	require.Equal(t, 50.0, *got.Buckets[0].OutputTokensPerSecond)
	require.Nil(t, got.Buckets[1].OutputTokensPerSecond)
	require.Nil(t, got.Buckets[2].OutputTokensPerSecond)
	// The two successful hours contribute 1,100 tokens in 40 seconds including TTFT.
	require.Equal(t, 27.5, *got.Summary.OutputTokensPerSecond)
	require.Equal(t, 75.0, *got.Summary.SuccessRate)

	for _, h := range []PlazaPerformanceHour{
		{Success: 9, Errors: 1, DurationCount: 9, DurationSum: 3000, OutputTokens: 80},
		{Success: 10, DurationCount: 9, DurationSum: 3000, OutputTokens: 80},
		{Success: 10, DurationCount: 11, DurationSum: 3000, OutputTokens: 80},
		{Success: 10, DurationCount: 10, OutputTokens: 80},
		{Success: 10, DurationCount: 10, DurationSum: 3000},
		{Errors: 10},
	} {
		require.Nil(t, h.Summary().OutputTokensPerSecond, "%+v", h)
	}
	hours[1].DurationCount--
	hours[0].DurationCount++
	require.Nil(t, buildPlazaPerformance(start, hours).Summary.OutputTokensPerSecond)
}

type plazaPerformanceSpy struct {
	ModelPlazaPerformanceRepository
	pairs   []PlazaPerformanceModel
	groupID int64
	calls   int
}

func (r *plazaPerformanceSpy) Hourly(_ context.Context, groupID int64, _ time.Time, pairs []PlazaPerformanceModel) ([]PlazaPerformanceHour, error) {
	r.groupID, r.pairs = groupID, pairs
	r.calls++
	return nil, nil
}

func TestPlazaPerformanceRestrictsToCurrentViewerAndGroupCatalog(t *testing.T) {
	g := &Group{ID: 10, Status: StatusActive, Platform: PlatformComposite, IsExclusive: true}
	ch := plazaPricedChannel(1, "shared", []int64{10, 20}, PlatformOpenAI, "a", "b", "blocked", "price-only", ChannelMonitorV2OtherModel)
	ch.ModelPricing = append(ch.ModelPricing, ChannelModelPricing{Platform: PlatformAnthropic, Models: []string{"a", "c"}, InputPrice: testPtrFloat64(1e-6)})
	accounts := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "a", "b", "blocked", "account-only", ChannelMonitorV2OtherModel), plazaMappedAccount(2, PlatformAnthropic, "a", "c")},
		20: {plazaMappedAccount(3, PlatformOpenAI, "price-only")},
	}}
	plaza := &ModelPlazaService{
		groupRepo: multiGroupRepoStub{groups: map[int64]*Group{10: g}},
		channelRepo: &mockChannelRepository{
			getChannelIDByGroupIDFn: func(_ context.Context, id int64) (int64, error) { require.Equal(t, g.ID, id); return 1, nil },
			getByIDFn:               func(_ context.Context, id int64) (*Channel, error) { require.Equal(t, ch.ID, id); return &ch, nil },
		},
		gatewayService: &GatewayService{accountRepo: accounts},
	}
	user := &User{ID: 7}
	restrictions := &deniedModelsRateRepoStub{denied: map[int64][]string{10: {"blocked*"}}}
	keys := &APIKeyService{userRepo: &visibilityUserRepo{user: user}, userSubRepo: &visibilitySubRepo{}, userGroupRateRepo: restrictions}
	repo := &plazaPerformanceSpy{}
	svc := NewModelPlazaPerformanceService(plaza, repo, keys)
	rt := ModelPlazaRuntime{Enabled: true, Mode: ModelPlazaModeV2, PerformanceEnabled: true, Monitor: ChannelMonitorRuntime{Enabled: true, Mode: ChannelMonitorModeV3}}
	v1 := rt
	v1.Mode = ModelPlazaModeV1
	require.False(t, svc.Enabled(t.Context(), v1))
	tenant := WithSubsiteTenant(t.Context(), &Subsite{ID: 2})
	require.False(t, svc.Enabled(tenant, rt))
	hidden := func(uid int64, selected *PlazaPerformanceModel) {
		t.Helper()
		before := repo.calls
		result, err := svc.Get(t.Context(), rt, uid, g.ID, selected)
		require.NoError(t, err)
		require.Nil(t, result)
		require.Equal(t, before, repo.calls)
	}
	hidden(0, nil)
	hidden(user.ID, nil)
	g.IsExclusive = false
	user.RestrictPublicGroups = true
	hidden(user.ID, nil)
	user.AllowedGroups = []int64{g.ID}
	g.IsExclusive = true
	result, err := svc.Get(t.Context(), rt, user.ID, g.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 1, repo.calls)
	require.Equal(t, g.ID, repo.groupID)
	require.ElementsMatch(t, []PlazaPerformanceModel{{PlatformOpenAI, "a"}, {PlatformOpenAI, "b"}, {PlatformAnthropic, "a"}, {PlatformAnthropic, "c"}}, repo.pairs)
	for _, model := range []string{"blocked", "price-only", "account-only", "c", ChannelMonitorV2OtherModel, "A"} {
		hidden(user.ID, &PlazaPerformanceModel{PlatformOpenAI, model})
	}
	selected := PlazaPerformanceModel{PlatformOpenAI, "a"}
	result, err = svc.Get(t.Context(), rt, user.ID, g.ID, &selected)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, []PlazaPerformanceModel{selected}, repo.pairs)
	accounts.byGroup[10] = accounts.byGroup[10][1:]
	hidden(user.ID, &selected)
	restrictions.lookupErr = errors.New("policy unavailable")
	result, err = svc.Get(t.Context(), rt, user.ID, g.ID, nil)
	require.ErrorIs(t, err, restrictions.lookupErr)
	require.Nil(t, result)
	require.Equal(t, 2, repo.calls)
}

type plazaTotalsRepo struct {
	ModelPlazaPerformanceRepository
	calls  int
	err    error
	totals map[PlazaPerformanceKey]PlazaPerformanceHour
}

func (r *plazaTotalsRepo) Totals(ctx context.Context, start time.Time) (map[PlazaPerformanceKey]PlazaPerformanceHour, error) {
	r.calls++
	if _, limited := ctx.Deadline(); !limited || start.Minute() != 0 {
		return nil, errors.New("unbounded read")
	}
	return r.totals, r.err
}

func TestPlazaTotalsAreSharedAndNeverBlockPrices(t *testing.T) {
	key := PlazaPerformanceKey{GroupID: 1, PlazaPerformanceModel: PlazaPerformanceModel{Platform: "openai", Model: "a"}}
	repo := &plazaTotalsRepo{totals: map[PlazaPerformanceKey]PlazaPerformanceHour{key: {Success: 9, Errors: 1}}}
	s := &ModelPlazaPerformanceService{repo: repo}
	require.Len(t, s.Totals(t.Context()), 1)
	require.Len(t, s.Totals(t.Context()), 1)
	require.Equal(t, 1, repo.calls)
	// After the interval a failing read keeps the last totals and is not retried at once.
	s.totalsAt = time.Now().Add(-2 * plazaTotalsTTL)
	repo.err = errors.New("down")
	require.Len(t, s.Totals(t.Context()), 1)
	require.Len(t, s.Totals(t.Context()), 1)
	require.Equal(t, 2, repo.calls)

	require.Nil(t, PlazaPerformanceHour{Success: 8, Errors: 1}.Summary())
	require.Equal(t, 90.0, *PlazaPerformanceHour{Success: 9, Errors: 1}.Summary().SuccessRate)
}
