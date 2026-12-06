package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func qwen4NeonPricingSources(t *testing.T) map[string]*PricingService {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "resources", "model-pricing", "model_prices_and_context_window.json"))
	require.NoError(t, err)
	catalog := &PricingService{}
	catalog.pricingData, err = catalog.parsePricingData(data)
	require.NoError(t, err)
	return map[string]*PricingService{
		"no pricing service":            nil,
		"remote catalog missing models": {pricingData: map[string]*LiteLLMModelPricing{}},
		"bundled catalog":               catalog,
	}
}

func TestQwen4DefaultPricingCacheBuckets(t *testing.T) {
	for source, catalog := range qwen4NeonPricingSources(t) {
		t.Run(source, func(t *testing.T) {
			svc := NewBillingService(&config.Config{}, catalog)
			for _, model := range []string{"qwen4-max", "qwen4-max-preview", "qwen4_max", "models/qwen4-max", "dashscope/qwen4-max-preview"} {
				t.Run(model, func(t *testing.T) {
					for _, tc := range []struct {
						name      string
						tokens    UsageTokens
						writeCost float64
					}{
						{"aggregate defaults to 5m", UsageTokens{CacheCreationTokens: 1000}, 0.001875},
						{"5m", UsageTokens{CacheCreationTokens: 1000, CacheCreation5mTokens: 1000}, 0.001875},
						{"1h", UsageTokens{CacheCreationTokens: 1000, CacheCreation1hTokens: 1000}, 0.003},
						{"mixed TTL", UsageTokens{CacheCreationTokens: 2000, CacheCreation5mTokens: 1000, CacheCreation1hTokens: 1000}, 0.004875},
					} {
						t.Run(tc.name, func(t *testing.T) {
							tokens := tc.tokens
							tokens.InputTokens, tokens.OutputTokens, tokens.CacheReadTokens = 1000, 1000, 1000
							cost, err := svc.CalculateCost(model, tokens, 0.85)
							require.NoError(t, err)
							require.InDelta(t, 0.0015, cost.InputCost, 1e-12)
							require.InDelta(t, 0.0045, cost.OutputCost, 1e-12)
							require.InDelta(t, 0.000075, cost.CacheReadCost, 1e-12)
							require.InDelta(t, tc.writeCost, cost.CacheCreationCost, 1e-12)
							require.InDelta(t, 0.006075+tc.writeCost, cost.TotalCost, 1e-12)
							require.InDelta(t, cost.TotalCost*0.85, cost.ActualCost, 1e-12)
						})
					}
				})
			}
		})
	}
}

func TestGeminiNeonDefaultPricing(t *testing.T) {
	for source, catalog := range qwen4NeonPricingSources(t) {
		t.Run(source, func(t *testing.T) {
			svc := NewBillingService(&config.Config{}, catalog)
			for _, model := range []string{
				"gemini-4-neon", "gemini-4-neon-low", "gemini-4-neon-medium", "gemini-4-neon-high", "gemini-4-neon-xhigh", "gemini-4-neon-tiered",
				"gemini-4-neon-cyber-permissive", "gemini-4-neon-cyber-permissive-xhigh",
				"models/gemini-4-neon", "projects/p/locations/global/publishers/google/models/gemini-4-neon-high",
			} {
				t.Run(model, func(t *testing.T) {
					// Neon has one rate across the context window, including >200k.
					tokens := UsageTokens{InputTokens: 250_000, OutputTokens: 1000, CacheReadTokens: 1000}
					cost, err := svc.CalculateCost(model, tokens, 1)
					require.NoError(t, err)
					require.InDelta(t, 0.75, cost.InputCost, 1e-12)
					require.InDelta(t, 0.015, cost.OutputCost, 1e-12)
					require.InDelta(t, 0.00015, cost.CacheReadCost, 1e-12)
					require.InDelta(t, 0.76515, cost.TotalCost, 1e-12)
					priority, err := svc.CalculateCostWithServiceTier(model, tokens, 1, "priority")
					require.NoError(t, err)
					require.InDelta(t, cost.TotalCost*1.8, priority.TotalCost, 1e-12)
					require.Zero(t, svc.CacheStoragePricePerTokenHour(model))
				})
			}
		})
	}
}

func TestQwen4NeonCatalogAliasPrecedence(t *testing.T) {
	svc := qwen4NeonPricingSources(t)["bundled catalog"]
	for _, model := range []string{"qwen4-max", "qwen4-max-preview", "qwen4_max", "gemini-4-neon", "gemini-4-neon-xhigh", "gemini-4-neon-cyber-permissive"} {
		require.NotNil(t, svc.GetIdentifiedModelPricing(model), model)
	}
	require.Contains(t, svc.ListModelNamesByProvider("gemini"), "gemini-4-neon")
	require.Contains(t, svc.ListModelNamesByProvider("qwen"), "qwen4-max")
	preview := &LiteLLMModelPricing{InputCostPerToken: 7e-6}
	svc.pricingData["qwen4-max-preview"] = preview
	require.Same(t, preview, svc.GetIdentifiedModelPricing("qwen4-max-preview"))
	delete(svc.pricingData, "qwen4-max-preview")
	base := &LiteLLMModelPricing{InputCostPerToken: 9e-6}
	svc.pricingData["qwen4-max"] = base
	require.Same(t, base, svc.GetIdentifiedModelPricing("qwen4-max-preview"))
	require.Same(t, base, svc.GetIdentifiedModelPricing("qwen4_max"))
	tier := &LiteLLMModelPricing{InputCostPerToken: 8e-6}
	svc.pricingData["gemini-4-neon-xhigh"] = tier
	require.Same(t, tier, svc.GetIdentifiedModelPricing("gemini-4-neon-xhigh"))
}

func TestQwen4NeonDefaultPricingPreservesOverridesAndUnknownModels(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	input, output, read, write, hour := 10e-6, 30e-6, 0.5e-6, 12.5e-6, 20e-6
	price, err := svc.GetModelPricingWithChannel("qwen4-max", &ChannelModelPricing{
		InputPrice: &input, OutputPrice: &output, CacheReadPrice: &read,
		CacheWritePrice: &write, CacheWrite1hPrice: &hour,
	})
	require.NoError(t, err)
	require.Equal(t, input, price.InputPricePerToken)
	require.Equal(t, output, price.OutputPricePerToken)
	require.Equal(t, read, price.CacheReadPricePerToken)
	require.Equal(t, write, price.CacheCreation5mPrice)
	require.Equal(t, hour, price.CacheCreation1hPrice)
	// An override must not mutate the shared fallback/preview card.
	base, err := svc.GetModelPricing("qwen4-max-preview")
	require.NoError(t, err)
	require.InDelta(t, 1.5e-6, base.InputPricePerToken, 1e-15)
	require.InDelta(t, 3e-6, base.CacheCreation1hPrice, 1e-15)
	for _, model := range []string{"qwen4-max-ultra", "qwen4-plus", "gemini-4-neon-unknown", "gemini-4-neon-cyber-other"} {
		_, err := svc.GetModelPricing(model)
		require.ErrorIs(t, err, ErrModelPricingUnavailable, model)
	}
}
