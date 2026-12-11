//go:build unit

package service

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGPT63DefaultPricing(t *testing.T) {
	body, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	catalog := &PricingService{}
	catalog.pricingData, err = catalog.parsePricingData(body)
	require.NoError(t, err)
	stale := &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"gpt-5.4":       {InputCostPerToken: 2.5e-6, OutputCostPerToken: 15e-6},
		"gpt-6.2-astra": {InputCostPerToken: 3e-6, OutputCostPerToken: 4e-6},
	}}
	for source, svc := range map[string]*BillingService{
		"builtin":      NewBillingService(&config.Config{}, nil),
		"empty_remote": NewBillingService(&config.Config{}, &PricingService{}),
		"stale_remote": NewBillingService(&config.Config{}, stale),
		"bundled":      NewBillingService(&config.Config{}, catalog),
	} {
		for _, model := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra-max", "GPT_6.3_ASTRA", "gpt-6.3-astra-2026-12-11", "gpt-6.3-astra-openai-compact"} {
			t.Run(source+"/"+model, func(t *testing.T) {
				price, err := svc.GetModelPricing(model)
				require.NoError(t, err)
				require.InDelta(t, 8e-6, price.InputPricePerToken, 1e-12)
				require.InDelta(t, 40e-6, price.OutputPricePerToken, 1e-12)
				require.InDelta(t, .4e-6, price.CacheReadPricePerToken, 1e-12)
				require.InDelta(t, 10e-6, price.CacheCreationPricePerToken, 1e-12)
				require.NotNil(t, price.CacheCreation12hPricePerToken)
				require.InDelta(t, 20e-6, *price.CacheCreation12hPricePerToken, 1e-12)
				for _, totalInput := range []int{272000, 272001} {
					for tier, factor := range map[string]float64{"": 1, "priority": 2, "fast": 2} {
						for _, withResolver := range []bool{false, true} {
							t.Run(fmt.Sprintf("%d/%s/resolver=%t", totalInput, tier, withResolver), func(t *testing.T) {
								// Cached input and both write TTLs count towards the context boundary.
								tokens := UsageTokens{InputTokens: totalInput - 8000, OutputTokens: 2000,
									CacheReadTokens: 3000, CacheCreationTokens: 5000,
									CacheCreation30mTokens: 2000, CacheCreation12hTokens: 3000}
								enabled := true
								input := CostInput{Ctx: context.Background(), Model: model, Tokens: tokens,
									RateMultiplier: .85, ServiceTier: tier, LongContextBillingEnabled: &enabled}
								if withResolver {
									input.Resolver = NewModelPricingResolver(nil, svc)
								}
								cost, err := svc.CalculateCostUnified(input)
								require.NoError(t, err)
								inFactor, outFactor := factor, factor
								if totalInput > 272000 {
									inFactor *= 2
									outFactor *= 1.5
								}
								require.InDelta(t, float64(tokens.InputTokens)*8e-6*inFactor, cost.InputCost, 1e-10)
								require.InDelta(t, .002*40*outFactor, cost.OutputCost, 1e-10)
								require.InDelta(t, .003*.4*inFactor, cost.CacheReadCost, 1e-10)
								require.InDelta(t, (.002*10+.003*20)*inFactor, cost.CacheCreationCost, 1e-10)
								require.InDelta(t, cost.TotalCost*.85, cost.ActualCost, 1e-10)
								require.Equal(t, totalInput > 272000, cost.LongContextBillingApplied)
							})
						}
					}
				}
			})
		}
	}
}

func TestGPT63PricingPreservesOverrides(t *testing.T) {
	catalog := &PricingService{}
	var err error
	catalog.pricingData, err = catalog.parsePricingData([]byte(`{
		"gpt-6.3-astra":{"input_cost_per_token":0.000003,"output_cost_per_token":0.000004,"cache_creation_input_token_cost":0,"cache_creation_input_token_cost_12h":0},
		"gpt-6.3-astra-max":{"input_cost_per_token":0.000007,"output_cost_per_token":0.000008}
	}`))
	require.NoError(t, err)
	svc := NewBillingService(&config.Config{}, catalog)
	price, err := svc.GetModelPricing("openai/gpt-6.3-astra-high")
	require.NoError(t, err)
	require.InDelta(t, 3e-6, price.InputPricePerToken, 1e-12)
	require.InDelta(t, 4e-6, price.OutputPricePerToken, 1e-12)
	require.True(t, price.CacheCreationPriceExplicit)
	require.Zero(t, price.CacheCreationPricePerToken)
	require.NotNil(t, price.CacheCreation12hPricePerToken)
	require.Zero(t, *price.CacheCreation12hPricePerToken)
	exact, err := svc.GetModelPricing("openai/gpt-6.3-astra-max")
	require.NoError(t, err)
	require.InDelta(t, 7e-6, exact.InputPricePerToken, 1e-12)

	zero, inputPrice, fast := 0.0, 1e-6, 3.0
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"gpt-6.3-astra"}, BillingMode: BillingModeToken,
		InputPrice: &inputPrice, OutputPrice: &zero, CacheReadPrice: &zero,
		CacheWritePrice: &zero, CacheWrite12hPrice: &zero, FastMultiplier: &fast}
	channel := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{1}, ModelPricing: []ChannelModelPricing{card}}
	channels := &ChannelService{}
	channels.cache.Store(populateChannelCache([]Channel{channel}, map[int64]string{1: PlatformOpenAI}))
	resolver := NewModelPricingResolver(channels, svc)
	groupID := int64(1)
	for _, model := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra-max"} {
		resolved := resolver.Resolve(context.Background(), PricingInput{Model: model, GroupID: &groupID})
		require.Equal(t, PricingSourceChannel, resolved.Source, model)
		cost, err := svc.CalculateCostUnified(CostInput{Ctx: context.Background(), Model: model, GroupID: &groupID,
			Tokens: UsageTokens{InputTokens: 1000, OutputTokens: 2000, CacheReadTokens: 3000,
				CacheCreationTokens: 5000, CacheCreation30mTokens: 2000, CacheCreation12hTokens: 3000},
			RateMultiplier: 1, ServiceTier: "priority", Resolver: resolver})
		require.NoError(t, err)
		require.InDelta(t, .003, cost.TotalCost, 1e-12)
		require.Zero(t, cost.CacheCreationCost)
	}
	// Overrides must not mutate the shared catalog card.
	price, err = svc.GetModelPricing("gpt-6.3-astra")
	require.NoError(t, err)
	require.InDelta(t, 3e-6, price.InputPricePerToken, 1e-12)
}

func TestGPT63PricingScope(t *testing.T) {
	for _, model := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra-max"} {
		require.False(t, openAIModelSupportsUltrafast(model), model)
	}
	for _, model := range []string{"gpt-6.3", "gpt-6.3-sol", "gpt-6.3-astra-pro", "gpt-6.3-astral", "gpt-6.3-astra-preview", "gpt-6.30-astra"} {
		require.Empty(t, normalizeGPT63PricingModel(model), model)
		require.Nil(t, gpt6DefaultPricing(model), model)
	}
}
