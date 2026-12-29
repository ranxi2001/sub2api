package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type analysisAccounts struct {
	AccountRepository
	accounts []Account
}

func (r *analysisAccounts) ListModelAvailabilityCandidates(_ context.Context, group *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	return r.accounts, nil
}

type analysisHistory struct {
	UsageLogRepository
	signals PrioritySchedulingQuery
	buckets PriorityLatencySeriesQuery
	err     error
	omit    bool
}

func (r *analysisHistory) ReadPrioritySchedulingSignals(_ context.Context, q PrioritySchedulingQuery) (map[int64]PrioritySchedulingSignal, error) {
	r.signals = q
	rows := make(map[int64]PrioritySchedulingSignal)
	for _, id := range q.AccountIDs {
		if r.omit {
			continue
		}
		rows[id] = PrioritySchedulingSignal{}
	}
	return rows, r.err
}

func TestPriorityAnalysisMissingSignalIsIncomplete(t *testing.T) {
	got, err := ReadPriorityAnalysis(context.Background(), &analysisAccounts{accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}}, &analysisHistory{omit: true}, DefaultPrioritySchedulingConfig(), PriorityAnalysisQuery{Model: "fixture", Minutes: 60})
	require.ErrorContains(t, err, "incomplete history")
	require.Nil(t, got)
}
func (r *analysisHistory) ReadPriorityLatencySeries(_ context.Context, q PriorityLatencySeriesQuery) ([]PriorityLatencyBucket, error) {
	r.buckets = q
	return nil, r.err
}

func TestPriorityAnalysisCompleteExplicitScope(t *testing.T) {
	accounts := &analysisAccounts{}
	for i := 1; i <= 125; i++ {
		accounts.accounts = append(accounts.accounts, Account{ID: int64(i), Name: fmt.Sprintf("Fixture %d", i), Platform: PlatformOpenAI, Type: AccountTypeAPIKey})
	}
	history := &analysisHistory{}
	cfg := DefaultPrioritySchedulingConfig()
	group := int64(17)
	got, err := ReadPriorityAnalysis(context.Background(), accounts, history, cfg, PriorityAnalysisQuery{Model: "not-in-latest-pool", GroupID: &group, Minutes: 15})
	require.NoError(t, err)
	require.Len(t, got.Snapshot.Candidates, 125, "analysis must not truncate to the last snapshot's 100 rows")
	require.Empty(t, got.Latency.Accounts, "retired latency dashboard is no longer queried")
	require.Equal(t, "not-in-latest-pool", history.signals.Model)
	require.True(t, history.signals.AnalysisOnly)
	require.Equal(t, group, *history.signals.GroupID)
	require.Equal(t, 15, got.Snapshot.WindowMinutes)
	require.Equal(t, priorityConfigRevision(cfg), got.Snapshot.ConfigRevision)
	require.Equal(t, cfg.TargetTTFTMs, got.Latency.TargetTTFTMs, "display target must come from the captured revision")
	require.True(t, history.buckets.Until.IsZero())
	require.True(t, history.buckets.Since.IsZero())
	require.Nil(t, got.Snapshot.Candidates[0].LoadPercent, "unobserved live capacity is unknown, never invented zero")
	require.Equal(t, 10, got.Snapshot.Candidates[0].CapacityBand)
	require.Positive(t, got.Snapshot.Candidates[0].SelectionWeight)
	require.Equal(t, "ready", got.Snapshot.HistoryStatus)
}

func TestPriorityAnalysisReadErrorIsNotEmptyHistory(t *testing.T) {
	history := &analysisHistory{err: errors.New("fixture database failure")}
	got, err := ReadPriorityAnalysis(context.Background(), &analysisAccounts{accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}}, history, DefaultPrioritySchedulingConfig(), PriorityAnalysisQuery{Model: "fixture", Minutes: 60})
	require.Error(t, err)
	require.Nil(t, got, "a failed history read must not appear as zero samples")
}

func TestPriorityAnalysisPublicHistoryAndRoutedQuality(t *testing.T) {
	accounts := &analysisAccounts{accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"route-model": "upstream-model"}}}}}
	history := &analysisHistory{}
	got, err := ReadPriorityAnalysis(context.Background(), accounts, history, DefaultPrioritySchedulingConfig(), PriorityAnalysisQuery{Model: "public-alias", RouteModel: "route-model", Minutes: 60})
	require.NoError(t, err)
	require.Len(t, got.Snapshot.Candidates, 1)
	require.Equal(t, "public-alias", history.signals.Model)
	require.Equal(t, "route-model", history.signals.QualityModel)
}

func TestPriorityAnalysisModelCatalogUsesPersistentMappingsAndConcreteNames(t *testing.T) {
	group := int64(17)
	rows := []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"custom-model": "upstream", "wildcard-*": "upstream"}}}}
	models := priorityAnalysisModelNames(rows, &group, []string{"public-alias", "wildcard-*", "configured-model"})
	require.Contains(t, models, "custom-model")
	require.Contains(t, models, "public-alias")
	require.Contains(t, models, "configured-model")
	require.NotContains(t, models, "wildcard-*")
}

func TestPriorityAnalysisAttachesOnlyMatchingCachedDisplayMetrics(t *testing.T) {
	cfg := DefaultPrioritySchedulingConfig()
	q := PriorityAnalysisQuery{Model: "public", RouteModel: "upstream"}
	key := priorityHistoryKey(OpenAIAccountScheduleRequest{HistoryModel: q.Model, RequestedModel: q.RouteModel}, cfg)
	now := time.Now()
	cached := &AccountPerformance{WindowStart: now.Add(-time.Hour), WindowEnd: now, QualitySamples: 99}
	n := 42.0
	cached.CacheP95Percent = &n
	svc := &OpenAIGatewayService{}
	svc.priorityScheduling.entries = map[string]*prioritySignalEntry{key: {observed: now, signals: map[int64]PrioritySchedulingSignal{1: {Performance: cached}}}}
	for _, tc := range []struct {
		model   string
		minutes int
		match   bool
	}{{"other", 60, false}, {"public", 15, false}, {"public", 60, true}} {
		q.Model = tc.model
		current := &AccountPerformance{WindowStart: now.Add(-time.Duration(tc.minutes) * time.Minute), WindowEnd: now, QualitySamples: 1}
		svc.attachPerformanceDisplay(&PrioritySchedulingSnapshot{Candidates: []PrioritySchedulingScore{{AccountID: 1, Performance: current}}}, cfg, q)
		require.Equal(t, 1, current.QualitySamples)
		if !tc.match {
			require.Nil(t, current.CacheP95Percent)
			continue
		}
		require.Equal(t, n, *current.CacheP95Percent)
		require.NotSame(t, cached.CacheP95Percent, current.CacheP95Percent)
	}
}
