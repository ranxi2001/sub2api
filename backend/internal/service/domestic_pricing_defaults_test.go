package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

func domesticPricingService(t *testing.T, override string) *PricingService {
	t.Helper()
	s := &PricingService{cfg: &config.Config{}}
	if override != "" {
		s.cfg.Pricing.OverrideFile = filepath.Join(t.TempDir(), "override.json")
		require.NoError(t, os.WriteFile(s.cfg.Pricing.OverrideFile, []byte(override), 0600))
	}
	// A remote snapshot may lag behind the domestic official catalog. Its
	// unrelated models and explicit provider routes must remain independent.
	data, _, err := s.buildPricingData([]byte(`{
		"minimax-m3": {"input_cost_per_token":0.3e-6,"output_cost_per_token":1.2e-6},
		"vendor/minimax-m3": {"input_cost_per_token":9e-6,"output_cost_per_token":19e-6},
		"other-model": {"input_cost_per_token":7e-6,"output_cost_per_token":17e-6}
	}`))
	require.NoError(t, err)
	s.pricingData = data
	return s
}

func TestDomesticPricingOfficialBaselineAndOfflineFallback(t *testing.T) {
	s := domesticPricingService(t, "")
	checks := []struct {
		model                string
		input, output, cache float64
	}{
		{"MiniMax-M3", 2.1e-6, 8.4e-6, 0.42e-6},
		{"minimax-m3.1-flash", 1e-6, 4e-6, 0.1e-6},
		{"minimax-m4", 5e-6, 20e-6, 0.3e-6},
		{"glm-5.3-flashx", 2e-6, 7e-6, 0.57e-6},
		{"kimi-k3.1-pro", 13e-6, 68e-6, 1.3e-6},
		{"mimo-v2.6-pro", 3e-6, 6e-6, 0.025e-6},
		{"Hy4", 6e-6, 18e-6, 0.3e-6},
		{"qwen3.8-flash", 0.8e-6, 2.7e-6, 0.1e-6},
		{"deepseek-flash", 1e-6, 4e-6, 0.02e-6},
	}
	for _, tc := range checks {
		t.Run(tc.model, func(t *testing.T) {
			p := s.GetIdentifiedModelPricing(tc.model)
			require.NotNil(t, p)
			require.InDelta(t, tc.input, p.InputCostPerToken, 1e-15)
			require.InDelta(t, tc.output, p.OutputCostPerToken, 1e-15)
			require.InDelta(t, tc.cache, p.CacheReadInputTokenCost, 1e-15)
			for _, dynamic := range []*PricingService{s, nil} {
				b := NewBillingService(&config.Config{}, dynamic)
				price, err := b.GetModelPricing(tc.model)
				require.NoError(t, err)
				require.InDelta(t, tc.input, price.InputPricePerToken, 1e-15)
				require.InDelta(t, tc.output, price.OutputPricePerToken, 1e-15)
				require.InDelta(t, tc.cache, price.CacheReadPricePerToken, 1e-15)
			}
		})
	}
	// Existing date normalization may resolve a vendor snapshot to a reviewed
	// canonical entry. DeepSeek policy must retain that entry's currency.
	b := NewBillingService(&config.Config{}, s)
	dated, err := b.GetModelPricing("deepseek-flash-20261208")
	require.NoError(t, err)
	require.InDelta(t, 1e-6, dated.InputPricePerToken, 1e-15)
	require.Equal(t, 9e-6, s.GetIdentifiedModelPricing("vendor/minimax-m3").InputCostPerToken)
	require.Equal(t, 7e-6, s.GetIdentifiedModelPricing("other-model").InputCostPerToken)
	require.Nil(t, domesticDefaultPricing("minimax-m30"))
	require.Nil(t, domesticDefaultPricing("vendor/minimax-m3"))
	require.Nil(t, domesticDefaultPricing("kimi-k2.8"), "unverified supplier spelling is not a new official alias")
	glm, ok := domain.LookupPlatform(PlatformZhipu)
	require.True(t, ok)
	require.Contains(t, s.ListModelNamesForPlatform(glm), "glm-5.3-flashx")
}

func TestDomesticPricingOperatorOverridesAndReload(t *testing.T) {
	s := domesticPricingService(t, `{"minimax-m3":{
		"input_cost_per_token":9e-6,
		"long_context_input_token_threshold":0,
		"cache_read_input_token_cost":0
	}}`)
	p := s.GetIdentifiedModelPricing("minimax-m3")
	require.Equal(t, 9e-6, p.InputCostPerToken)
	require.Equal(t, 8.4e-6, p.OutputCostPerToken)
	require.Zero(t, p.CacheReadInputTokenCost)
	require.Zero(t, p.LongContextInputTokenThreshold)
	// Remote refresh must not lose the reviewed rates or the operator patch.
	data, _, err := s.buildPricingData([]byte(`{"minimax-m3":{"input_cost_per_token":1e-9}}`))
	require.NoError(t, err)
	require.Equal(t, 9e-6, data["minimax-m3"].InputCostPerToken)
	require.Equal(t, 5e-6, data["minimax-m4"].InputCostPerToken)
}

func TestDomesticPricingContextBoundariesAndPriority(t *testing.T) {
	b := NewBillingService(&config.Config{}, domesticPricingService(t, ""))
	r := NewModelPricingResolver(nil, b)
	for _, tc := range []struct {
		model     string
		threshold int
		input     float64
		output    float64
		cache     float64
		above     float64
	}{
		{"minimax-m3", 512000, 2.1e-6, 8.4e-6, 0.42e-6, 2},
		{"qwen3.7-plus", 256000, 2e-6, 8e-6, 0.4e-6, 3},
	} {
		for _, delta := range []int{-1, 0, 1} {
			tokens := UsageTokens{InputTokens: tc.threshold - 1000 + delta, CacheReadTokens: 1000, OutputTokens: 2000}
			mult := 1.0
			if delta > 0 {
				mult = tc.above
			}
			cost, err := b.CalculateCostUnified(CostInput{Ctx: context.Background(), Model: tc.model, Tokens: tokens, RateMultiplier: 0.4, Resolver: r})
			require.NoError(t, err)
			require.InDelta(t, float64(tokens.InputTokens)*tc.input*mult, cost.InputCost, 1e-10)
			require.InDelta(t, 2000*tc.output*mult, cost.OutputCost, 1e-10)
			require.InDelta(t, 1000*tc.cache*mult, cost.CacheReadCost, 1e-10)
			require.InDelta(t, cost.TotalCost*0.4, cost.ActualCost, 1e-10)
		}
	}
	standard, err := b.CalculateCostUnified(CostInput{Model: "minimax-m3", Tokens: UsageTokens{InputTokens: 512001, OutputTokens: 100}, RateMultiplier: 1, Resolver: r})
	require.NoError(t, err)
	priority, err := b.CalculateCostUnified(CostInput{Model: "minimax-m3", Tokens: UsageTokens{InputTokens: 512001, OutputTokens: 100}, RateMultiplier: 1, Resolver: r, ServiceTier: "priority"})
	require.NoError(t, err)
	require.InDelta(t, standard.TotalCost*1.5, priority.TotalCost, 1e-10)
	schedule, err := b.ResolveContextPricingSchedule(context.Background(), r, ContextPricingScheduleInput{Model: "minimax-m3"})
	require.NoError(t, err)
	require.Len(t, schedule.Tiers, 2)
	require.Equal(t, 512000, *schedule.Tiers[0].MaxTokens)
	require.InDelta(t, 4.2e-6, *schedule.Tiers[1].Input, 1e-12)
}

func TestDomesticPricingCacheTTLsAndCustomGroup(t *testing.T) {
	b := NewBillingService(&config.Config{}, domesticPricingService(t, ""))
	r := NewModelPricingResolver(nil, b)
	cost, err := b.CalculateCostUnified(CostInput{Model: "kimi-k3.1-pro", Tokens: UsageTokens{InputTokens: 100, CacheCreationTokens: 3000, CacheCreation5mTokens: 1000, CacheCreation1hTokens: 2000, CacheReadTokens: 500}, RateMultiplier: 1, Resolver: r})
	require.NoError(t, err)
	require.InDelta(t, 1000*13e-6+2000*26e-6, cost.CacheCreationCost, 1e-12)
	require.InDelta(t, 500*1.3e-6, cost.CacheReadCost, 1e-12)
	zero, input, output := 0.0, 11e-6, 22e-6
	g := &Group{ID: 1, Platform: PlatformMiniMax, LongContextPricingEnabled: false, ModelPricing: []ChannelModelPricing{{Platform: PlatformMiniMax, Models: []string{"minimax-m3"}, BillingMode: BillingModeToken, InputPrice: &input, OutputPrice: &output, CacheReadPrice: &zero}}}
	custom, err := b.CalculateCostUnified(CostInput{Model: "minimax-m3", Group: g, Tokens: UsageTokens{InputTokens: 600000, OutputTokens: 1000, CacheReadTokens: 1000}, RateMultiplier: 0.5, Resolver: r})
	require.NoError(t, err)
	require.InDelta(t, 600000*input, custom.InputCost, 1e-10)
	require.InDelta(t, 1000*output, custom.OutputCost, 1e-10)
	require.Zero(t, custom.CacheReadCost)
	require.InDelta(t, custom.TotalCost*0.5, custom.ActualCost, 1e-10)
}

func TestDomesticPricingDeepSeekPeakRetainsLedgerUnits(t *testing.T) {
	b := NewBillingService(&config.Config{}, domesticPricingService(t, ""))
	r := NewModelPricingResolver(nil, b)
	for _, hour := range []int{0, 1, 4, 6, 10} {
		at := time.Date(2026, 12, 8, hour, 0, 0, 0, time.UTC)
		cost, err := b.CalculateCostUnified(CostInput{Model: "deepseek-flash", Tokens: UsageTokens{InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 1000}, RateMultiplier: 1, Resolver: r, PricingAt: at})
		require.NoError(t, err)
		mult := 1.0
		if hour == 1 || hour == 6 {
			mult = 2
		}
		require.InDelta(t, (1000*1e-6+100*4e-6+1000*0.02e-6)*mult, cost.TotalCost, 1e-12)
	}
}

func TestDomesticPricingSnapshotSources(t *testing.T) {
	var entries map[string]struct {
		Source   string `json:"source"`
		Currency string `json:"source_currency"`
		Date     string `json:"verified_at"`
	}
	require.NoError(t, json.Unmarshal(domesticPricingJSON, &entries))
	for model, entry := range entries {
		require.Contains(t, entry.Source, "https://", model)
		require.Equal(t, "CNY", entry.Currency, model)
		require.Equal(t, "2026-12-08", entry.Date, model)
	}
}
