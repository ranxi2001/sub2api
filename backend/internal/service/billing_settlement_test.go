//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type billingSettlementTestProvider struct{ BillingSettlementConfig }

func (p *billingSettlementTestProvider) GetBillingSettlement(context.Context) BillingSettlementConfig {
	return p.BillingSettlementConfig
}

func enableSettlementCNY(b *BillingService) *billingSettlementTestProvider {
	p := &billingSettlementTestProvider{BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7.2}}
	b.SetBillingSettlementProvider(p)
	return p
}

func TestBillingSettlementCatalogQuoteAndCharge(t *testing.T) {
	for _, tc := range []struct {
		name, currency, settlement, wantCurrency string
		want, source, storage                    float64
		free                                     bool
	}{
		{"overseas CNY", "USD", "CNY", "CNY", 21.6, 3, 7.2, false},
		{"domestic CNY", "CNY", "CNY", "CNY", 3, 3, 1, false},
		{"overseas legacy", "USD", "USD", "USD", 3, 3, 1, false},
		{"domestic legacy", "CNY", "USD", "CNY", 3, 3, 1, false},
		{"free expression", "USD", "CNY", "CNY", 7.2, 1, 7.2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "choose(p == 1000000, base + 1, base)", Storage: catalogUSD(2)})
			if tc.free {
				edit.Tariff.Expression = "0"
			}
			edit.Currency = tc.currency
			pricing, billing := catalogBilling(t, edit)
			p := enableSettlementCNY(billing)
			p.Currency = tc.settlement
			quote, err := billing.QuoteCatalogPrice(t.Context(), CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 1e6}, StorageTokenHours: .5e6, Compare: true})
			require.NoError(t, err)
			require.Equal(t, tc.wantCurrency, quote.Currency)
			require.Equal(t, tc.currency, quote.SourceCurrency)
			require.InDelta(t, tc.source, quote.SourceAmount, 1e-12)
			require.InDelta(t, tc.want, quote.Amount, 1e-12)
			require.InDelta(t, tc.storage, quote.Storage, 1e-12)
			require.InDelta(t, tc.storage/.5e6, billing.CacheStoragePricePerTokenHour(edit.Model), 1e-12)
			require.Equal(t, tc.currency, pricing.GetIdentifiedModelPricing(edit.Model).OriginalCurrency())
			input := CostInput{Ctx: t.Context(), Model: edit.Model, Tokens: UsageTokens{InputTokens: 1e6}, RateMultiplier: 2}
			for _, resolver := range []*ModelPricingResolver{nil, NewModelPricingResolver(nil, billing)} {
				input.Resolver = resolver
				charge, err := billing.CalculateCostUnified(input)
				require.NoError(t, err)
				require.InDelta(t, tc.want-tc.storage, charge.TotalCost, 1e-12)
				require.InDelta(t, 2*(tc.want-tc.storage), charge.ActualCost, 1e-12)
			}
		})
	}
}

func TestBillingSettlementParityRateWithDiscount(t *testing.T) {
	for _, currency := range []string{"USD", "CNY"} {
		t.Run(currency, func(t *testing.T) {
			edit := testCatalogEdit(nil)
			edit.Currency = currency
			_, billing := catalogBilling(t, edit)
			enableSettlementCNY(billing).USDToCNYRate = 1
			quote, err := billing.QuoteCatalogPrice(t.Context(), CatalogQuoteInput{
				CatalogEdit: edit, Usage: map[string]int64{"p": 1_000_000},
			})
			require.NoError(t, err)
			require.Equal(t, currency, quote.SourceCurrency)
			require.Equal(t, "CNY", quote.Currency)
			require.InDelta(t, 1, quote.Amount, 1e-12)
			charge, err := billing.CalculateCostUnified(CostInput{
				Ctx: t.Context(), Model: edit.Model, Tokens: UsageTokens{InputTokens: 1_000_000},
				RateMultiplier: 0.1, Resolver: NewModelPricingResolver(nil, billing),
			})
			require.NoError(t, err)
			require.InDelta(t, 0.1, charge.ActualCost, 1e-12)
		})
	}
}

func TestBillingSettlementSameImageModelAcrossGroups(t *testing.T) {
	const model = "gpt-image-2"
	resolver := newOpenAITokenImageChannelPricingResolverForTest(t, 907, model)
	enableSettlementCNY(resolver.billingService)
	gateway := &OpenAIGatewayService{billingService: resolver.billingService, resolver: resolver}
	for _, tc := range []struct {
		id   int64
		mode BillingMode
		want float64
	}{
		{907, BillingModeToken, 0.1},  // 1M input at 1 CNY/MTok, 0.1x
		{908, BillingModeImage, 0.06}, // 3 images at 0.2 CNY/image, 0.1x
		{907, BillingModeToken, 0.1},  // Switching back must not reuse the last group's card.
	} {
		card := ChannelModelPricing{Models: []string{model}, Platform: PlatformOpenAI, BillingMode: tc.mode}
		if tc.mode == BillingModeImage {
			card.PerRequestPrice = f64p(0.2)
		} else {
			card.InputPrice = f64p(1e-6)
		}
		group := &Group{ID: tc.id, Platform: PlatformOpenAI, AllowImageGeneration: true, ImageCountBilling: true,
			ModelPricing: []ChannelModelPricing{card}}
		key := &APIKey{GroupID: &group.ID, Group: group}
		cost, err := gateway.calculateOpenAIRecordUsageCost(t.Context(), &OpenAIForwardResult{
			Model: model, ImageEndpoint: true, ImageCount: 3, ImageSize: "1K",
		}, key, []string{model}, 0.1, 0.1, 1, 1, UsageTokens{InputTokens: 1_000_000}, "", nil, false, time.Time{})
		require.NoError(t, err)
		require.Equal(t, string(tc.mode), cost.BillingMode)
		require.InDelta(t, tc.want, cost.ActualCost, 1e-12)
	}
}

func TestBillingSettlementCatalogAndOverrides(t *testing.T) {
	edit := testCatalogEdit(nil)
	edit.Currency = "USD"
	_, billing := catalogBilling(t, edit)
	enableSettlementCNY(billing)
	resolver := NewModelPricingResolver(nil, billing)
	inputs := UsageTokens{InputTokens: 1e6, OutputTokens: 1e6, CacheReadTokens: 1e6}
	for _, tc := range []struct {
		name                    string
		group, channel          *ChannelModelPricing
		input, output, readCost float64
	}{
		{name: "catalog", input: 7.2, output: 14.4, readCost: .72},
		{name: "partial group", group: &ChannelModelPricing{InputPrice: catalogUSD(3e-6), CacheReadPrice: catalogUSD(0)}, input: 3, output: 14.4},
		{name: "partial channel", channel: &ChannelModelPricing{OutputPrice: catalogUSD(2e-6)}, input: 7.2, output: 2, readCost: .72},
		{name: "interval override", channel: &ChannelModelPricing{Intervals: []PricingInterval{{MinTokens: 100, InputPrice: catalogUSD(0), OutputMultiplier: catalogUSD(2)}}}, output: 28.8, readCost: .72},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := CostInput{Ctx: t.Context(), Model: edit.Model, Resolver: resolver, Tokens: inputs, RateMultiplier: 1}
			if tc.group != nil {
				tc.group.Models = []string{edit.Model}
				in.Group = &Group{ModelPricing: []ChannelModelPricing{*tc.group}}
			}
			if tc.channel != nil {
				in.Resolved = resolver.resolveConfiguredPricing(tc.channel, edit.Model, PricingSourceChannel)
				in.LongContextBillingEnabled = new(bool)
				*in.LongContextBillingEnabled = true
			}
			charge, err := billing.CalculateCostUnified(in)
			require.NoError(t, err)
			require.InDelta(t, tc.input, charge.InputCost, 1e-12)
			require.InDelta(t, tc.output, charge.OutputCost, 1e-12)
			require.InDelta(t, tc.readCost, charge.CacheReadCost, 1e-12)
		})
	}
	raw, err := billing.GetModelPricing(edit.Model)
	require.NoError(t, err)
	require.InDelta(t, 1e-6, raw.InputPricePerToken, 1e-15)
}

func TestBillingSettlementForeignFallbackAndMedia(t *testing.T) {
	billing := NewBillingService(&config.Config{}, nil)
	enableSettlementCNY(billing)
	for _, tc := range []struct {
		model string
		unit  string
		want  float64
	}{
		{"claude-sonnet-4", "USD", 21.6},
		{"glm-5.3", "CNY", 8},
	} {
		cost, err := billing.GetEstimatedCost(tc.model, 1e6, 0)
		require.NoError(t, err)
		require.Equal(t, tc.unit, billing.CatalogPriceCurrency(tc.model))
		require.InDelta(t, tc.want, cost, 1e-12)
	}
	require.InDelta(t, .288, billing.CalculateImageCost("grok-imagine-image", "1K", 2, nil, 1).ActualCost, 1e-12)
	require.Zero(t, billing.CalculateImageCost("grok-imagine-image", "1K", 2, &ImagePriceConfig{Price1K: catalogUSD(0)}, 1).ActualCost)
	require.InDelta(t, .72, billing.CalculateVideoCost("grok-imagine-video", "480p", 1, 2, nil, 1).ActualCost, 1e-12)
	require.InDelta(t, .144, billing.CalculateWebSearchCost(2, nil, 1).ActualCost, 1e-12)
	require.InDelta(t, .02, billing.CalculateWebSearchCost(2, catalogUSD(.01), 1).ActualCost, 1e-12)
	estimated, ok := EstimateInflightReservationCost(billing, config.InflightReservationConfig{}, "claude-sonnet-4", 4000, 1000, 2)
	require.True(t, ok)
	require.InDelta(t, .2592, estimated, 1e-12)
}

func TestBillingSettlementFrozenCustomPrice(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(.25)})
	_, billing := catalogBilling(t, edit)
	p := enableSettlementCNY(billing)
	ctx := withBillingSettlement(t.Context(), billing.BillingSettlement(t.Context()))
	gateway := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
	card, _ := gateway.freezeCustomTaskPriceCard(ctx, &APIKey{}, edit.Model, time.Now())
	require.NotNil(t, card)
	snapshot := customAPITaskPrice{Version: customAPITaskPricingVersion, Kind: CustomAPIPerRequest, Rate: catalogUSD(1), Settlement: &p.BillingSettlementConfig, Candidates: []customAPITaskPriceCard{*card}}
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	snapshot = customAPITaskPrice{}
	require.NoError(t, json.Unmarshal(raw, &snapshot))
	p.USDToCNYRate = 9.0
	cost, err := snapshot.cost(t.Context(), billing, CustomAPIMeter{Kind: CustomAPIPerRequest, Units: 1}, UsageTokens{}, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 1.8, cost.ActualCost, 1e-12)
	snapshot.Settlement = nil
	legacy, err := snapshot.cost(t.Context(), billing, CustomAPIMeter{Kind: CustomAPIPerRequest, Units: 1}, UsageTokens{}, time.Now())
	require.NoError(t, err)
	require.Equal(t, .25, legacy.ActualCost)
}

func TestBillingSettlementCatalogSnapshotReachesBalanceDebit(t *testing.T) {
	billing := NewBillingService(&config.Config{}, nil)
	p := enableSettlementCNY(billing)
	admission := billing.WithPricingRequest(t.Context(), nil, nil)
	p.USDToCNYRate = 9
	settle := CopyPricingRequest(admission, t.Context())
	tokens := UsageTokens{InputTokens: 1e6}
	walletCharge, err := billing.CalculateTokenCostForRequest(TokenCostRequest{Ctx: settle, Model: "claude-sonnet-4", Tokens: tokens, RateMultiplier: 1})
	require.NoError(t, err)
	search := billing.calculateWebSearchCost(settle, 1, nil, 1)
	require.InDelta(t, .072, search.ActualCost, 1e-12)
	params := &postUsageBillingParams{Cost: walletCharge, User: &User{ID: 1}, APIKey: &APIKey{ID: 2}, Account: &Account{ID: 3}}
	cmd := buildUsageBillingCommand("settled-request", nil, params)
	require.NotNil(t, cmd)
	require.InDelta(t, 21.6, cmd.BalanceCost, 1e-12)
	future, err := billing.CalculateTokenCostForRequest(TokenCostRequest{Ctx: t.Context(), Model: "claude-sonnet-4", Tokens: tokens, RateMultiplier: 1})
	require.NoError(t, err)
	require.InDelta(t, 27.0, future.ActualCost, 1e-12)
}

func TestBillingSettlementProcurementKeepsRawNewAPIRatio(t *testing.T) {
	for _, kind := range []string{AccountTypeGateway, AccountTypeAPIKey} {
		t.Run(kind, func(t *testing.T) {
			a := &Account{Type: kind, Platform: PlatformOpenAI,
				Credentials: map[string]any{GatewayUpstreamKindCredentialKey: "new_api"},
				Extra:       map[string]any{UpstreamBillingProviderExtraKey: "new_api", NewAPIApplyUSDRateExtraKey: true, AccountCostMultiplierExtraKey: .7}}
			a.Extra[UpstreamBillingProbeExtraKey] = newAPISnapshot(a, NewAPIToken{Group: "fixed"}, &newAPIData{wallet: 12, ratios: map[string]float64{"fixed": .1}}, 30, time.Now())
			usage := &UsageLog{Platform: PlatformOpenAI, TotalCost: 14.4, ActualCost: 14.4}
			captureGatewayProcurementCost(usage, a, "CNY")
			require.NotNil(t, usage.ProcurementCostSnapshot.CostMultiplier)
			require.InDelta(t, 1.44, *usage.ProcurementCostSnapshot.CostMultiplier*usage.TotalCost, 1e-12)
			captureGatewayProcurementCost(usage, a, "USD")
			require.NotNil(t, usage.ProcurementCostSnapshot.CostMultiplier)
			require.Equal(t, .7, *usage.ProcurementCostSnapshot.CostMultiplier)
			require.Equal(t, .7, a.Extra[AccountCostMultiplierExtraKey])
		})
	}
}
