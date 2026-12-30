//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlazaSettlementKeepsNativeGlobalAndMixedOverridePrices(t *testing.T) {
	pricing := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"foreign-model":  {InputCostPerToken: 2e-6, OutputCostPerToken: 4e-6, sourceCurrency: "USD"},
		"domestic-model": {InputCostPerToken: 3e-6, OutputCostPerToken: 8e-6, sourceCurrency: "CNY"},
	})
	groups := []Group{
		{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.25},
		{ID: 20, Platform: PlatformOpenAI, RateMultiplier: 0.5, ModelPricing: []ChannelModelPricing{
			{Models: []string{"foreign-model"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)},
		}},
	}
	svc := newPlazaServiceWithBilling(nil, groups, nil, pricing)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "foreign-model", "domestic-model")},
		20: {plazaMappedAccount(2, PlatformOpenAI, "foreign-model")},
	}}}
	ctx := WithPlazaPricingSnapshot(t.Context(), BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7.2})
	for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
		t.Run(mode, func(t *testing.T) {
			visible, err := svc.ListGroupsForMode(ctx, mode)
			require.NoError(t, err)
			require.Len(t, visible, 2)
			svc.FillVisibleDefaultPricing(ctx, visible, nil)
			cases := []struct {
				group                                               int
				input, output, originalInput, originalOutput, debit float64
				model, currency                                     string
			}{
				{0, 14.4, 28.8, 2, 4, 10.8, "foreign-model", "USD"},
				{0, 3, 8, 3, 8, 2.75, "domestic-model", "CNY"},
				{1, 1, 28.8, 2, 4, 14.9, "foreign-model", "USD"},
			}
			for _, tc := range cases {
				group := groups[tc.group]
				m := plazaModelsByName(visible[tc.group].Models)[tc.model]
				require.NotNil(t, m.Pricing, tc.model)
				require.NotNil(t, m.DefaultPricing, tc.model)
				require.Equal(t, tc.currency, m.DefaultPriceCurrency)
				require.InDelta(t, tc.input, *m.Pricing.InputPrice*1e6, 1e-10)
				require.InDelta(t, tc.output, *m.Pricing.OutputPrice*1e6, 1e-10)
				require.InDelta(t, tc.originalInput, *m.DefaultPricing.InputPrice*1e6, 1e-10)
				require.InDelta(t, tc.originalOutput, *m.DefaultPricing.OutputPrice*1e6, 1e-10)
				if mode == ModelPlazaModeV1 {
					require.Equal(t, tc.currency, m.OfficialPricing.Currency)
					require.InDelta(t, tc.originalInput, *m.OfficialPricing.InputPrice*1e6, 1e-10)
				}
				charge, err := svc.billingService.CalculateTokenCostForRequest(TokenCostRequest{
					Ctx: ctx, Model: tc.model, Group: &group, Resolver: svc.resolver, RateMultiplier: group.RateMultiplier,
					Tokens: UsageTokens{InputTokens: 1e6, OutputTokens: 1e6},
				})
				require.NoError(t, err)
				require.InDelta(t, tc.debit, charge.ActualCost, 1e-10)
			}
		})
	}
}

func TestPlazaSettlementExpressionTracksUTCAndMatchesDraftQuote(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: `choose(weekday >= 1 && weekday <= 5 && ((hour >= 1 && hour < 4) || (hour >= 6 && hour < 10)), label("Peak", p * 0.000003), label("Off-peak", p * 0.0000015))`})
	edit.Currency = "USD"
	pricing, _ := catalogBilling(t, edit)
	group := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.5}
	svc := newPlazaServiceWithBilling(nil, []Group{group}, nil, pricing)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		group.ID: {plazaMappedAccount(1, group.Platform, edit.Model)},
	}}}
	for _, tc := range []struct {
		at, active             string
		original, quote, debit float64
	}{
		{"2026-12-28T01:00:00Z", "Peak", 3, 21, 10.5},
		{"2026-12-28T04:00:00Z", "Off-peak", 1.5, 10.5, 5.25},
		{"2026-12-28T06:00:00Z", "Peak", 3, 21, 10.5},
		{"2026-12-28T10:00:00Z", "Off-peak", 1.5, 10.5, 5.25},
		{"2027-01-02T06:00:00Z", "Off-peak", 1.5, 10.5, 5.25},
	} {
		t.Run(tc.at, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			require.NoError(t, err)
			ctx := WithPlazaPricingSnapshot(t.Context(), BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7})
			ctx = context.WithValue(ctx, plazaPricingClockKey{}, at)
			groups, err := svc.ListGroupsForMode(ctx, ModelPlazaModeV2)
			require.NoError(t, err)
			require.Len(t, groups, 1)
			svc.FillVisibleDefaultPricing(ctx, groups, nil)
			require.Len(t, groups[0].Models, 1)
			m := groups[0].Models[0]
			require.Equal(t, "USD", m.DefaultPriceCurrency)
			for _, projection := range []struct {
				pricing *PlazaExpressionPricing
				price   float64
			}{{m.DefaultExpressionPricing, tc.original}, {m.ExpressionPricing, tc.quote}} {
				require.NotNil(t, projection.pricing)
				require.Equal(t, at, projection.pricing.ObservedAt)
				require.Len(t, projection.pricing.Tiers, 2)
				for _, tier := range projection.pricing.Tiers {
					require.NotNil(t, tier.Active)
					require.Equal(t, tier.Name == tc.active, *tier.Active)
					if *tier.Active {
						require.InDelta(t, projection.price, tier.Prices["input"]*1e6, 1e-10)
					}
				}
			}
			quote, err := svc.billingService.QuoteCatalogPrice(ctx, CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 1e6}, At: at})
			require.NoError(t, err)
			require.Equal(t, "CNY", quote.Currency)
			require.InDelta(t, tc.quote, quote.Amount, 1e-10)
			charge, err := svc.billingService.CalculateTokenCostForRequest(TokenCostRequest{
				Ctx: ctx, Model: edit.Model, Group: &group, PricingAt: at, RateMultiplier: group.RateMultiplier,
				Resolver: svc.resolver, Tokens: UsageTokens{InputTokens: 1e6},
			})
			require.NoError(t, err)
			require.InDelta(t, tc.debit, charge.ActualCost, 1e-10)
		})
	}
}

func TestPlazaSettlementScalesVisualRulesMonetaryFields(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "rules", Timezone: "UTC", Rules: &CatalogRules{
		MinCharge: catalogUSD(0.005),
		Tiers: []CatalogTier{{
			Name: "Large", When: []CatalogCondition{{Field: "context", Op: "gt", Value: catalogUSD(1000)}},
			Prices: map[string]float64{"input": 4},
		}},
		Adjustments: []CatalogAdjustment{{Name: "Request fee", Fee: catalogUSD(0.002)}},
	}})
	edit.Currency = "USD"
	pricing, _ := catalogBilling(t, edit)
	group := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.5, LongContextPricingEnabled: true}
	svc := newPlazaServiceWithBilling(nil, []Group{group}, nil, pricing)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		group.ID: {plazaMappedAccount(1, group.Platform, edit.Model)},
	}}}
	ctx := WithPlazaPricingSnapshot(t.Context(), BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7})
	groups, err := svc.ListGroupsForMode(ctx, ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	svc.FillVisibleDefaultPricing(ctx, groups, nil)
	m := groups[0].Models[0]
	require.Equal(t, "USD", m.DefaultPriceCurrency)
	require.NotNil(t, m.DefaultPriceRules)
	require.InDelta(t, 0.005, *m.DefaultPriceRules.MinCharge, 1e-12)
	require.InDelta(t, 0.002, *m.DefaultPriceRules.Adjustments[0].Fee, 1e-12)
	require.InDelta(t, 4e-6, m.DefaultPriceRules.Tiers[0].Prices["input"], 1e-12)
	require.NotNil(t, m.PriceRules)
	require.InDelta(t, 0.035, *m.PriceRules.MinCharge, 1e-12)
	require.InDelta(t, 0.014, *m.PriceRules.Adjustments[0].Fee, 1e-12)
	require.InDelta(t, 28e-6, m.PriceRules.Tiers[0].Prices["input"], 1e-12)
	quote, err := svc.billingService.QuoteCatalogPrice(ctx, CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 2000}})
	require.NoError(t, err)
	require.InDelta(t, 0.07, quote.Amount, 1e-12)
	charge, err := svc.billingService.CalculateTokenCostForRequest(TokenCostRequest{
		Ctx: ctx, Model: edit.Model, Group: &group, RateMultiplier: group.RateMultiplier,
		Resolver: svc.resolver, Tokens: UsageTokens{InputTokens: 2000},
	})
	require.NoError(t, err)
	require.InDelta(t, 0.035, charge.ActualCost, 1e-12)
}
