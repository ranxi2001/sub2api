package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPrioritySchedulingPresets(t *testing.T) {
	cfg := DefaultPrioritySchedulingConfig()
	cfg.QualityWeight = 99
	for mode, expected := range map[string][4]float64{
		"balanced": {30, 25, 25, 20}, "quality": {40, 35, 20, 5}, "cost": {20, 15, 20, 45}, "custom": {99, 25, 25, 20},
	} {
		cfg.Mode = mode
		require.NoError(t, ValidatePrioritySchedulingConfig(cfg))
		require.Equal(t, expected, cfg.weights())
	}
}

func TestPriorityPoolPriorsAndTieBreakers(t *testing.T) {
	cfg := DefaultPrioritySchedulingConfig()
	cfg.Enabled, cfg.TargetTTFTMs = true, 3000
	signals := map[int64]PrioritySchedulingSignal{
		1: withAccountPerformanceFixture(PrioritySchedulingSignal{Samples: 10, P90TTFTMs: 1000, QualitySamples: 10, QualityPassed: 10}),
		2: withAccountPerformanceFixture(PrioritySchedulingSignal{Samples: 10, P90TTFTMs: 3000, QualitySamples: 10, QualityPassed: 6}),
	}
	signals[1].Performance.TPSSamples = 1
	signals[2].Performance.AvgTPS = nil
	pool := []openAIAccountCandidateScore{priorityCandidate(1, 1, 0), priorityCandidate(2, 1, 0), priorityCandidate(3, 1, 0), priorityCandidate(4, 1, 0)}
	pool[2].account.Priority = 5
	gateway := priorityGateway(cfg, &priorityReaderStub{signal: signals})
	scheduler := &defaultOpenAIAccountScheduler{service: gateway}
	req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, RequestedModel: "any"}
	require.Eventually(t, func() bool { return gateway.priorityHistory(req, cfg, pool).ready() }, time.Second, time.Millisecond)
	plan := openAIAccountLoadPlan{candidates: pool}
	require.True(t, scheduler.applyPriorityScheduling(req, &plan))
	snapshot := gateway.PrioritySchedulingSnapshot()
	require.Len(t, snapshot.Candidates, 4)
	for _, row := range snapshot.Candidates {
		require.Equal(t, row.AccountID >= 3, row.PriorityTieBreaker)
		if row.AccountID < 3 {
			continue
		}
		require.Equal(t, .8, row.QualityScore)
		require.Equal(t, .625, row.LatencyScore)
		require.Equal(t, .5, row.ThroughputScore)
		require.Equal(t, .5, row.CostScore)
		require.Contains(t, row.Reasons, "prior_pool_median")
		require.Contains(t, row.Reasons, "prior_neutral")
		require.NotContains(t, row.Reasons, "quality_below_target")
		require.Equal(t, 200+row.Score, plan.candidates[row.AccountID-1].score)
	}
	require.Equal(t, int64(4), plan.selectionOrder[1].account.ID)
}

func TestAccountPerformanceParameterRejections(t *testing.T) {
	const invalid = `{"error":{"type":"invalid_request_error","param":"reasoning_effort","code":"unsupported_value"}}`
	for _, tc := range []struct {
		status  int
		body    string
		exclude bool
	}{
		{400, invalid, true}, {401, invalid, false}, {500, invalid, false},
		{400, `{"error":{"code":"unsupported_parameter"}}`, true},
		{400, `{"response":{"error":{"type":"invalid_request_error","message":"Unsupported parameter: 'temperature'"}}}`, true},
		{400, `{"error":{"type":"invalid_request_error","param":null,"message":"Request blocked"}}`, false},
		{400, `{"error":{"type":"invalid_request_error","param":"model","code":"model_not_found"}}`, false},
		{400, `{"error":{"type":"server_error","code":"unsupported_parameter"}}`, false},
		{400, `{"input":{"error":{"code":"unsupported_parameter"}}}`, false}, {400, invalid[:20], false},
	} {
		require.Equal(t, tc.exclude, IsUpstreamParameterRejection(tc.status, []byte(tc.body)), tc.body)
	}
}
