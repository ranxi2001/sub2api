package service

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestUpstreamPoolPricesAndThresholds(t *testing.T) {
	now := time.Now()
	settings := poolSchedulingDefaults()
	settings.MinSamples = 2
	settings.MaxTTFTMs = 0
	settings.MinSuccessPercent = 50
	settings.ExpectedOutputTokens = 100
	settings.WindowMinutes = 3
	p := &UpstreamPool{ID: 9, Concurrency: 100, CostFirst: true, Scheduling: &settings}
	price := func(n float64) *float64 { return &n }
	makeLine := func(id int64, r PoolModelRoute) *Account {
		r.Model = "m"
		l := UpstreamLine{ModelRoutes: []PoolModelRoute{r}}
		require.NoError(t, validatePoolRoutes(l.ModelRoutes))
		a := &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
		raw, err := json.Marshal(l.fields(p, a))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &a.Extra))
		return a
	}
	fixed := makeLine(1, PoolModelRoute{Protocol: "responses", Pricing: "per_request", Currency: "CNY", PerRequest: price(2)})
	metered := makeLine(2, PoolModelRoute{Protocol: "chat_completions", Pricing: "per_token", Currency: "CNY", InputPerMillion: price(5), OutputPerMillion: price(20)})
	dollar := makeLine(3, PoolModelRoute{Pricing: "per_request", Currency: "USD", PerRequest: price(.00001)})
	multiplier := makeLine(4, PoolModelRoute{})
	multiplier.Extra["upstream_model_costs"] = map[string]any{"m": 0.00001}
	accounts := []*Account{fixed, dollar, multiplier, metered}
	stats := newOpenAIAccountRuntimeStats()
	for _, a := range accounts {
		key := priorityAttemptKey{accountID: a.ID, model: "m", endpoint: "/v1/responses", poolProtocol: upstreamRouteSampleProtocol(a, "m")}
		stats.upstreamAttempts.report(key, true, now)
		stats.upstreamAttempts.report(key, false, now)
		stats.upstreamAttempts.report(key, false, now.Add(-4*time.Minute))
	}
	orderFor := func(input int) []*Account {
		ctx := WithPoolPreviewEstimate(context.Background(), input, 0)
		ev := upstreamCostOrder(stats, ctx, accounts, nil, "m", "/v1/responses", now)
		require.True(t, ev[1].QualityReady)
		require.Equal(t, int64(2), ev[1].Samples)
		require.Equal(t, "CNY", ev[2].CostUnit)
		require.Equal(t, "chat_completions", ev[2].UpstreamProtocol)
		require.InDelta(t, (float64(input)*5+100*20)/1e6, *ev[2].Cost, 1e-10)
		result := append([]*Account{}, accounts...)
		reorderUpstreamCost(result, ev, func(a *Account) int64 { return a.ID })
		return result
	}
	require.Equal(t, []*Account{metered, dollar, multiplier, fixed}, orderFor(1000))
	require.Equal(t, accounts, orderFor(1_000_000))
	for _, raw := range []string{`{"input":"hello","max_output_tokens":40}`, `{"messages":[{"role":"user","content":"hello"}],"max_tokens":40}`} {
		e := upstreamCostEvidence(stats, WithUpstreamEffectiveEffort(context.Background(), []byte(raw)), metered, nil, "m", "/v1/responses", now)
		require.Positive(t, e.EstimatedInputTokens)
		require.Equal(t, 40, e.EstimatedOutputTokens)
		require.NotNil(t, e.Cost)
	}
	for _, raw := range []string{`{"previous_response_id":"opaque","input":"hello"}`, `{"input":[{"type":"input_image","image_url":"opaque"}]}`} {
		e := upstreamCostEvidence(stats, WithUpstreamEffectiveEffort(context.Background(), []byte(raw)), metered, nil, "m", "/v1/responses", now)
		require.Nil(t, e.Cost)
	}
	require.False(t, upstreamCostEvidence(stats, context.Background(), metered, nil, "m", "/v1/responses", now.Add(4*time.Minute)).QualityReady)
}
func TestUpstreamPoolRouteInput(t *testing.T) {
	x, zero := 2.0, 0.0
	for _, invalid := range [][]PoolModelRoute{
		{{Model: "m", Protocol: "/unsafe"}},
		{{Model: "m"}, {Model: " m "}},
		{{Model: "m", Pricing: "per_request", PerRequest: &x}},
		{{Model: "m", Pricing: "per_request", Currency: "CNY", PerRequest: &zero}},
		{{Model: "m", Pricing: "per_token", Currency: "USD", OutputPerMillion: &x}},
		{{Model: "m", Pricing: "per_token", Currency: "USD", InputPerMillion: &zero, OutputPerMillion: &zero}},
	} {
		require.Error(t, validatePoolRoutes(invalid))
	}
	require.NoError(t, validatePoolRoutes([]PoolModelRoute{{Model: "m", Pricing: "per_token", Currency: "USD", InputPerMillion: &zero, OutputPerMillion: &x}}))
	s := poolSchedulingDefaults()
	s.WindowMinutes = 61
	require.False(t, s.valid())
	s = poolSchedulingDefaults()
	s.QuoteTTLMinutes = 5
	now := time.Now()
	a := &Account{Extra: map[string]any{"upstream_pool_scheduling": s, "upstream_pool_quote": map[string]any{"rate": .1, "at": now.Add(-10 * time.Minute).Unix(), "source": "test"}}}
	_, _, ok := upstreamModelCost(a, "m", now)
	require.False(t, ok)
}
