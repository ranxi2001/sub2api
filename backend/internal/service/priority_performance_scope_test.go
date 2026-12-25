package service

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/upstreamstats"
	"github.com/stretchr/testify/require"
)

func scopedPriorityConfig(scope string) PrioritySchedulingConfig {
	cfg := DefaultPrioritySchedulingConfig()
	cfg.Enabled, cfg.PerformanceScope = true, scope
	return cfg
}

// modelEvidence is an account's recent record with one model; samples 0 is a cold account.
func modelEvidence(samples int, ttft float64, failures, total int64) PrioritySchedulingSignal {
	tps, now := 40.0, time.Now()
	performance := &AccountPerformance{WindowStart: now.Add(-time.Hour), WindowEnd: now,
		UpstreamError: upstreamstats.Evidence{Source: "process_local_http_responses", Failures: failures, Total: total}}
	if samples > 0 {
		performance.AvgTPS, performance.AvgTTFTMs, performance.TPSSamples, performance.TTFTSamples = &tps, &ttft, samples, samples
	}
	if total > 0 {
		percent := 100 * float64(failures) / float64(total)
		performance.UpstreamError.Percent = &percent
	}
	return PrioritySchedulingSignal{Performance: performance}
}

func withQuality(signal PrioritySchedulingSignal) PrioritySchedulingSignal {
	perfect := 0.0
	signal.Performance.QualitySamples, signal.Performance.DegradationPercent = 10, &perfect
	return signal
}

type recordedPriorityReader struct {
	UsageLogRepository
	mu      sync.Mutex
	queries []PrioritySchedulingQuery
	signals map[int64]PrioritySchedulingSignal
}

func (r *recordedPriorityReader) ReadPrioritySchedulingSignals(_ context.Context, q PrioritySchedulingQuery) (map[int64]PrioritySchedulingSignal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, q)
	out := make(map[int64]PrioritySchedulingSignal)
	for _, id := range q.AccountIDs {
		out[id] = r.signals[id]
	}
	return out, nil
}

func scopedPriorityGateway(cfg PrioritySchedulingConfig, signals map[int64]PrioritySchedulingSignal) (*OpenAIGatewayService, *recordedPriorityReader) {
	gateway, reader := priorityGateway(cfg, nil), &recordedPriorityReader{signals: signals}
	gateway.usageLogRepo = reader
	return gateway, reader
}

func TestPriorityPerformanceScopeConfig(t *testing.T) {
	require.Equal(t, PriorityPerformanceModel, DefaultPrioritySchedulingConfig().PerformanceScope)
	invalid := scopedPriorityConfig("group")
	require.Error(t, ValidatePrioritySchedulingConfig(invalid))

	repo := &prioritySettingStub{}
	settings := &SettingService{settingRepo: repo}
	require.NoError(t, settings.SavePrioritySchedulingConfig(t.Context(), scopedPriorityConfig("")))
	saved, err := settings.GetPrioritySchedulingConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, PriorityPerformanceModel, saved.PerformanceScope)
	// A configuration stored before this option existed follows the default.
	repo.value = `{"enabled":true,"mode":"balanced"}`
	stored, err := (&SettingService{settingRepo: repo}).GetPrioritySchedulingConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, PriorityPerformanceModel, stored.PerformanceScope)
	require.NotEqual(t, priorityConfigRevision(scopedPriorityConfig(PriorityPerformanceModel)), priorityConfigRevision(scopedPriorityConfig(PriorityPerformanceAccount)),
		"cached evidence of one scope must not serve the other")
}

func TestPriorityHistoryAsksForTheConfiguredScope(t *testing.T) {
	for scope, perModel := range map[string]bool{PriorityPerformanceModel: true, PriorityPerformanceAccount: false} {
		cfg := scopedPriorityConfig(scope)
		gateway, reader := scopedPriorityGateway(cfg, map[int64]PrioritySchedulingSignal{1: modelEvidence(20, 1000, 0, 20)})
		pool := []openAIAccountCandidateScore{priorityCandidate(1, .1, 0)}
		req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, RequestedModel: "routed", HistoryModel: "astra", UseUpstreamTokenCost: true}
		require.Eventually(t, func() bool { return gateway.priorityHistory(req, cfg, pool).ready() }, time.Second, time.Millisecond)
		require.Equal(t, perModel, reader.queries[0].PerModel)
		require.Equal(t, "astra", reader.queries[0].Model, "the name clients ask for, as in usage records")
		require.Equal(t, 10, reader.queries[0].ErrorWindowMinutes)

		scheduler := &defaultOpenAIAccountScheduler{service: gateway}
		plan := openAIAccountLoadPlan{candidates: pool, topK: 1}
		require.True(t, scheduler.applyPriorityScheduling(req, &plan))
		require.Equal(t, scope, gateway.PrioritySchedulingSnapshot().PerformanceScope)
	}
}

func TestPriorityPerModelErrorsNeedMoreThanOneFailure(t *testing.T) {
	score := func(scope string, failures, total int64) PrioritySchedulingScore {
		return scorePriorityCandidate(scopedPriorityConfig(scope), priorityCandidate(1, .1, 0), modelEvidence(20, 1000, failures, total), time.Now())
	}
	once := score(PriorityPerformanceModel, 1, 1)
	require.NotContains(t, once.Reasons, "recent_errors")
	require.Equal(t, 1.0, *once.ErrorRate, "the page still shows what was measured")
	require.InDelta(t, 1.0/6, once.SmoothedRate, 1e-9)
	require.Equal(t, 10, once.PriorityErrorEvidence.WindowMinutes)
	require.Contains(t, score(PriorityPerformanceModel, 2, 2).Reasons, "recent_errors")
	require.Contains(t, score(PriorityPerformanceModel, 30, 100).Reasons, "recent_errors")
	require.NotContains(t, score(PriorityPerformanceModel, 0, 100).Reasons, "recent_errors")
	require.Contains(t, score(PriorityPerformanceAccount, 1, 1).Reasons, "recent_errors")
}

func TestPriorityColdAccountsGetASmallShare(t *testing.T) {
	warm := modelEvidence(20, 1000, 0, 20)
	cold := modelEvidence(0, 0, 0, 0)
	for _, tc := range []struct {
		name       string
		scope      string
		warm, cold PrioritySchedulingSignal
		change     func(cold *openAIAccountCandidateScore)
		share      float64
	}{
		{name: "neither is quality checked", scope: PriorityPerformanceModel, warm: warm, cold: cold, share: .1},
		{name: "both passed quality checks", scope: PriorityPerformanceModel, warm: withQuality(modelEvidence(20, 1000, 0, 20)), cold: withQuality(modelEvidence(0, 0, 0, 0)), share: .1},
		{name: "only the warm one passed", scope: PriorityPerformanceModel, warm: withQuality(modelEvidence(20, 1000, 0, 20)), cold: cold},
		{name: "recent failures", scope: PriorityPerformanceModel, warm: warm, cold: modelEvidence(0, 0, 3, 3)},
		{name: "busy", scope: PriorityPerformanceModel, warm: warm, cold: cold, change: func(c *openAIAccountCandidateScore) { c.loadInfo.CurrentConcurrency = 9 }},
		{name: "account scope", scope: PriorityPerformanceAccount, warm: warm, cold: cold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := scopedPriorityConfig(tc.scope)
			// The cold account costs more, so only a trial can put it first.
			pool := []openAIAccountCandidateScore{priorityCandidate(1, .1, 0), priorityCandidate(2, .5, 0)}
			if tc.change != nil {
				tc.change(&pool[1])
			}
			signals := map[int64]PrioritySchedulingSignal{1: tc.warm, 2: tc.cold}
			priors := priorityPoolPriors(cfg, pool, signals)
			for i := range pool {
				applyPriorityCandidate(cfg, &pool[i], signals[pool[i].account.ID], time.Now(), priors)
			}
			const sessions = 4000
			first := 0
			for i := range sessions {
				order := buildPrioritySelectionOrder(pool, OpenAIAccountScheduleRequest{SessionHash: fmt.Sprintf("trial-%d", i)})
				require.Len(t, order, 2)
				if order[0].account.ID == 2 {
					first++
				}
			}
			if tc.share == 0 {
				require.Zero(t, first)
				return
			}
			require.InDelta(t, tc.share, float64(first)/sessions, .02)
		})
	}
}

func TestPriorityStopModeKeepsAccountsNewToTheModel(t *testing.T) {
	pool := []openAIAccountCandidateScore{priorityCandidate(1, .1, 0), priorityCandidate(2, .1, 0), priorityCandidate(3, .1, 0), priorityCandidate(4, .1, 0)}
	history := priorityHistoryResult{signals: map[int64]PrioritySchedulingSignal{
		1: modelEvidence(20, 1000, 0, 20), 2: modelEvidence(20, 40000, 0, 20), 3: modelEvidence(0, 0, 0, 0),
	}}
	for scope, want := range map[string][]int64{PriorityPerformanceModel: {1, 3}, PriorityPerformanceAccount: {1}} {
		cfg := scopedPriorityConfig(scope)
		cfg.LatencyPenaltyMode = PriorityLatencyStop
		allowed, fallback := priorityLatencyAllowed(cfg, pool, history, time.Now())
		require.False(t, fallback)
		got := make([]int64, 0, len(allowed))
		for id := range allowed {
			got = append(got, id)
		}
		require.ElementsMatch(t, want, got, "%s: 2 is slow, 4 has no history loaded yet", scope)
	}
}

func TestPriorityPerModelRefreshInterval(t *testing.T) {
	warm, cold := modelEvidence(20, 1000, 0, 20), modelEvidence(0, 0, 0, 0)
	for _, tc := range []struct {
		scope string
		first PrioritySchedulingSignal
		want  time.Duration
	}{
		{PriorityPerformanceModel, warm, priorityHistoryTTL},
		{PriorityPerformanceModel, cold, priorityHistoryColdTTL},
		{PriorityPerformanceAccount, warm, priorityHistoryColdTTL},
	} {
		cfg := scopedPriorityConfig(tc.scope)
		gateway, _ := scopedPriorityGateway(cfg, map[int64]PrioritySchedulingSignal{1: tc.first, 2: cold})
		pool := []openAIAccountCandidateScore{priorityCandidate(1, .1, 0), priorityCandidate(2, .1, 0)}
		req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, RequestedModel: "astra", UseUpstreamTokenCost: true}
		require.Eventually(t, func() bool { return gateway.priorityHistory(req, cfg, pool).ready() }, time.Second, time.Millisecond)
		gateway.priorityScheduling.mu.Lock()
		for _, entry := range gateway.priorityScheduling.entries {
			require.Equal(t, tc.want, entry.expires.Sub(entry.observed))
		}
		gateway.priorityScheduling.mu.Unlock()
	}
}

func TestOpenAIRuntimeStatsKeepModelsApart(t *testing.T) {
	stats := newOpenAIAccountRuntimeStats()
	account := &Account{ID: 7, Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"fast": "Grok-Fast", "slow": "grok-slow"}}}
	fast, slow := 300, 30000
	stats.reportModel(7, "grok-fast", true, &fast)
	for range 5 {
		stats.reportModel(7, "grok-slow", false, nil)
	}
	stats.reportModel(7, "grok-slow", true, &slow)

	read := func(model string) (float64, float64, bool) {
		return stats.snapshotRequest(account, OpenAIAccountScheduleRequest{RequestedModel: model}, time.Now())
	}
	rate, ttft, known := read("fast")
	require.True(t, known)
	require.Zero(t, rate)
	require.Equal(t, 300.0, ttft)
	rate, ttft, _ = read("slow")
	require.Greater(t, rate, .5)
	require.Equal(t, 30000.0, ttft)
	rate, _, known = read("never-used")
	require.False(t, known)
	require.Zero(t, rate, "unknown is not judged by the other models")

	// Accounts without per-attempt evidence are ranked on these results even when
	// the request carries a reasoning effort.
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{}, stats: stats}
	req := OpenAIAccountScheduleRequest{RequestedModel: "slow", Platform: PlatformGrok, ObservationEffort: "high", ObservationEffortScoped: true}
	plan := scheduler.buildOpenAIAccountLoadPlan(t.Context(), req, []*Account{account}, map[int64]*AccountLoadInfo{})
	require.Equal(t, 30000.0, plan.candidates[0].ttft)
	escape := openAIStickyEscapeConfig{enabled: true, ttftMs: 15000, errorRate: .5}
	reason, _, _, escaped := scheduler.shouldEscapeStickyForRequest(req, 7, escape, account)
	require.True(t, escaped)
	require.Equal(t, "ttft", reason)
	req.RequestedModel = "fast"
	_, _, _, escaped = scheduler.shouldEscapeStickyForRequest(req, 7, escape, account)
	require.False(t, escaped)
}

func TestOpenAIRuntimeModelStatsAreBounded(t *testing.T) {
	stats := newOpenAIAccountRuntimeStats()
	for i := range openAIModelRuntimeStatsMax + 10 {
		stats.reportModel(1, fmt.Sprintf("model-%d", i), true, nil)
	}
	require.Len(t, stats.models.entries, openAIModelRuntimeStatsMax)
	oldest, _ := openAIAccountModelTransientKey(1, "model-0")
	newest, _ := openAIAccountModelTransientKey(1, fmt.Sprintf("model-%d", openAIModelRuntimeStatsMax+9))
	require.Nil(t, stats.models.load(oldest, false))
	require.NotNil(t, stats.models.load(newest, false))
	stats.reportModel(1, "", true, nil)
	require.Len(t, stats.models.entries, openAIModelRuntimeStatsMax)
}
