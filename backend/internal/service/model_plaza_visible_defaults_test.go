//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlazaV2DefaultPricingBuiltInAstra(t *testing.T) {
	// No external catalog. The two public IDs use the same built-in schedule,
	// independently from the flat discounted offer in this group.
	offer := &ChannelModelPricing{InputPrice: testPtrFloat64(2e-6)}
	groups := []PlazaGroup{{ID: 10, RateMultiplier: 0.3, Models: []PlazaModel{
		{Name: "gpt-6-astra", Platform: PlatformOpenAI, Pricing: offer},
		{Name: "gpt-6", Platform: PlatformOpenAI, Pricing: offer},
	}}}
	svc := newPlazaServiceWithBilling(nil, nil, nil, nil)
	require.True(t, svc.billingService.HasIdentifiedPositiveTokenPricing("gpt-6-astra"))
	svc.FillVisibleDefaultPricing(t.Context(), groups, nil)
	for _, model := range groups[0].Models {
		require.Same(t, offer, model.Pricing)
		require.Nil(t, model.OfficialPricing)
		require.Empty(t, model.LongContextBasis)
		require.Equal(t, ContextPricingBasisWholeRequest, model.DefaultLongContextBasis)
		p := model.DefaultPricing
		require.NotNil(t, p)
		require.Equal(t, BillingModeToken, p.BillingMode)
		require.InDelta(t, 10e-6, *p.InputPrice, 1e-15)
		require.InDelta(t, 50e-6, *p.OutputPrice, 1e-15)
		require.InDelta(t, 1e-6, *p.CacheReadPrice, 1e-15)
		require.InDelta(t, 12.5e-6, *p.CacheWritePrice, 1e-15)
		require.Len(t, p.Intervals, 2)
		require.Equal(t, 272000, p.Intervals[1].MinTokens)
		require.InDelta(t, 20e-6, *p.Intervals[1].InputPrice, 1e-15)
		require.InDelta(t, 75e-6, *p.Intervals[1].OutputPrice, 1e-15)
	}
}

func TestPlazaV2DefaultPricingUsesVisiblePublicIDOnly(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"public":   {InputCostPerToken: 2e-6, OutputCostPerToken: 8e-6},
		"internal": {InputCostPerToken: 100e-6},
	})
	ch := plazaPricedChannel(1, "channel", []int64{10}, PlatformOpenAI, "internal")
	ch.ModelMapping = map[string]map[string]string{PlatformOpenAI: {"public": "internal", "private-alias": "internal"}}
	g := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.5, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"public", "private-alias"}},
		ModelPricing: []ChannelModelPricing{{Models: []string{"internal"}, InputPrice: testPtrFloat64(1e-6)}},
	}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: PlatformOpenAI}, catalog)
	groups, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 2)
	groups = append(groups, PlazaGroup{ID: 20, Models: []PlazaModel{
		{Name: "public", Platform: PlatformOpenAI},
		{Name: "claude-unknown-model", Platform: PlatformAnthropic},
		{Name: "claude-sonnet-4", Platform: PlatformAnthropic},
		{Name: "claude-sonnet-4", Platform: PlatformDeepseek},
	}}, PlazaGroup{ID: 30, Models: []PlazaModel{{Name: "public", Platform: PlatformOpenAI}}})
	svc.FillVisibleDefaultPricing(t.Context(), groups, map[int64][]string{30: {"public"}})
	models := plazaModelsByName(groups[0].Models)
	require.Nil(t, models["private-alias"].DefaultPricing)
	require.InDelta(t, 1e-6, *models["public"].Pricing.InputPrice, 1e-15)
	p := models["public"].DefaultPricing
	require.NotNil(t, p)
	require.InDelta(t, 2e-6, *p.InputPrice, 1e-15)
	require.Empty(t, p.Models)
	require.Same(t, p, groups[1].Models[0].DefaultPricing)
	require.Nil(t, groups[1].Models[1].DefaultPricing, "a family guess cannot create a quote")
	require.NotNil(t, groups[1].Models[2].DefaultPricing)
	require.Nil(t, groups[1].Models[3].DefaultPricing, "a hosted Claude alias cannot borrow another platform's price")
	require.Nil(t, groups[2].Models[0].DefaultPricing, "a denied model cannot reuse a cached default")
	catalog.mu.Lock()
	catalog.pricingData["public"] = &LiteLLMModelPricing{InputCostPerToken: 4e-6}
	catalog.mu.Unlock()
	svc.FillVisibleDefaultPricing(t.Context(), groups[:1], nil)
	require.InDelta(t, 4e-6, *plazaModelsByName(groups[0].Models)["public"].DefaultPricing.InputPrice, 1e-15, "new requests see catalog changes")
}

func TestPlazaV2DefaultPricingMediaAndMissingDependencies(t *testing.T) {
	groups := []PlazaGroup{{ID: 10, Models: []PlazaModel{
		{Name: "example-image", Platform: PlatformGemini},
		{Name: "grok-imagine-video-1.5", Platform: PlatformGrok},
	}}}
	(&ModelPlazaService{}).FillVisibleDefaultPricing(t.Context(), groups, nil)
	require.Nil(t, groups[0].Models[0].DefaultPricing)
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"example-image": {Mode: "image_generation", TokenPricingAbsent: true, OutputCostPerImage: 0.034},
	})
	svc := newPlazaServiceWithBilling(nil, nil, nil, catalog)
	settlement := enableSettlementCNY(svc.billingService)
	svc.FillVisibleDefaultPricing(t.Context(), groups, nil)
	image := groups[0].Models[0].DefaultPricing
	require.NotNil(t, image)
	require.Equal(t, BillingModeImage, image.BillingMode)
	require.Len(t, image.Intervals, 3)
	require.InDelta(t, 0.034, *image.PerRequestPrice, 1e-12)
	require.InDelta(t, 0.068, *image.Intervals[2].PerRequestPrice, 1e-12)
	video := groups[0].Models[1].DefaultPricing
	require.NotNil(t, video)
	require.Equal(t, BillingModeVideo, video.BillingMode)
	require.Len(t, video.Intervals, 3)
	key := plazaModelKey{platform: PlatformGrok, name: "grok-imagine-video-1.5"}
	groupVideo := svc.plazaDefaultPrice(t.Context(), &Group{ID: 10}, key, plazaDefaultPrices{})
	require.NotNil(t, groupVideo)
	require.Len(t, groupVideo.Intervals, len(video.Intervals))
	for i, tier := range video.Intervals {
		price, currency := svc.billingService.defaultVideoUnitPrice("grok-imagine-video-1.5", tier.TierLabel)
		require.Equal(t, "USD", currency)
		require.Equal(t, price, *tier.PerRequestPrice, "public list prices remain in native USD")
		require.InDelta(t, price*settlement.USDToCNYRate, *groupVideo.Intervals[i].PerRequestPrice, 1e-12)
	}
}

func TestPlazaV2DefaultPricingPinsIdentifiedModel(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"claude-sonnet-4-6": {InputCostPerToken: 99e-6, OutputCostPerToken: 100e-6},
		"image-only":        {InputCostPerImageToken: 8e-6, OutputCostPerImageToken: 30e-6},
	})
	svc := newPlazaServiceWithBilling(nil, nil, nil, catalog)
	groups := []PlazaGroup{{ID: 1, Models: []PlazaModel{
		{Name: "claude-sonnet-4", Platform: PlatformAnthropic},
		{Name: "claude-sonnet-4-6", Platform: PlatformAnthropic},
		{Name: "GLM-5.4", Platform: "zhipu"},
		{Name: "image-only", Platform: PlatformOpenAI},
		{Name: "claude-sonnet-4:latest", Platform: PlatformAnthropic},
	}}}
	svc.FillVisibleDefaultPricing(t.Context(), groups, nil)
	models := plazaModelsByName(groups[0].Models)
	for id, want := range map[string][2]float64{
		"claude-sonnet-4":        {3, 15},
		"claude-sonnet-4:latest": {3, 15},
		"claude-sonnet-4-6":      {99, 100},
		"GLM-5.4":                {8, 28},
	} {
		p := models[id].DefaultPricing
		require.NotNil(t, p, id)
		require.InDelta(t, want[0]*1e-6, *p.InputPrice, 1e-15, id)
		require.InDelta(t, want[1]*1e-6, *p.OutputPrice, 1e-15, id)
	}
	p := models["image-only"].DefaultPricing
	require.NotNil(t, p)
	require.InDelta(t, 8e-6, *p.ImageInputPrice, 1e-15)
	require.InDelta(t, 30e-6, *p.ImageOutputPrice, 1e-15)
}
