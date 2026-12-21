//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlazaGlobalPricingWithoutChannelPrices(t *testing.T) {
	groups := []Group{
		{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.25, LongContextPricingEnabled: true},
		{ID: 20, Platform: PlatformOpenAI, RateMultiplier: 0.5, ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"gpt-5.4"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6),
		}}},
	}
	// One unbound group, one unrestricted active channel without price cards.
	channels := []Channel{{ID: 1, Name: "empty", Status: StatusActive, GroupIDs: []int64{20}}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI, 20: PlatformOpenAI},
		newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	accounts := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "gpt-5.4")},
		20: {plazaMappedAccount(2, PlatformOpenAI, "gpt-5.4")},
	}}
	svc.gatewayService = &GatewayService{accountRepo: accounts}
	for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
		t.Run(mode, func(t *testing.T) {
			out, err := svc.ListGroupsForMode(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, out, 2)
			for i, g := range out {
				require.Equal(t, groups[i].ID, g.ID)
				require.Equal(t, groups[i].RateMultiplier, g.RateMultiplier)
				require.Len(t, g.Models, 1, "the global catalog does not add gpt-5.5-pro without a serving account")
				m := g.Models[0]
				require.Equal(t, "gpt-5.4", m.Name)
				require.NotNil(t, m.Pricing)
				require.Equal(t, BillingModeToken, m.Pricing.BillingMode)
				require.InDelta(t, 15e-6, *m.Pricing.OutputPrice, 1e-15, "group rates are applied by the UI")
				if mode == ModelPlazaModeV1 {
					require.NotNil(t, m.OfficialPricing)
					require.InDelta(t, 2.5e-6, *m.OfficialPricing.InputPrice, 1e-15)
				} else {
					require.Nil(t, m.OfficialPricing)
				}
			}
			ladder := out[0].Models[0]
			require.Equal(t, ContextPricingBasisWholeRequest, ladder.LongContextBasis)
			require.InDelta(t, 2.5e-6, *ladder.Pricing.InputPrice, 1e-15)
			require.Len(t, ladder.Pricing.Intervals, 2)
			require.InDelta(t, 5e-6, *ladder.Pricing.Intervals[1].InputPrice, 1e-15)
			require.InDelta(t, 22.5e-6, *ladder.Pricing.Intervals[1].OutputPrice, 1e-15)
			override := out[1].Models[0].Pricing
			require.InDelta(t, 1e-6, *override.InputPrice, 1e-15, "group-specific price still wins")
			require.Empty(t, override.Intervals)
		})
	}
	accounts.byGroup[10][0].Schedulable = false
	accounts.byGroup[20] = nil
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Empty(t, out, "neither a paused account nor a missing account may expose a global price")
}

func TestPlazaGlobalPricingRequiresIdentifiedPriceUnlessGroupHasItsOwnCard(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"global-text":      {Mode: "chat", InputCostPerToken: 2e-6, OutputCostPerToken: 8e-6},
		"free-placeholder": {Mode: "chat"},
		"global-image":     {Mode: "image_generation", TokenPricingAbsent: true, OutputCostPerImage: 0.034},
		"excluded":         {Mode: "chat", InputCostPerToken: 1e-6},
	})
	g := Group{ID: 10, Platform: PlatformAnthropic, RateMultiplier: 0.3,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"global-*", "free-placeholder", "group-only", "claude-unknown-model"}},
		ModelPricing:   []ChannelModelPricing{{Models: []string{"group-only"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)}},
	}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, map[int64]string{10: PlatformAnthropic}, catalog)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformAnthropic, "global-text", "global-image", "group-only", "free-placeholder", "claude-unknown-model", "excluded")},
	}}}
	// The permissive billing fallback can guess a Sonnet price; it must not create a public card.
	_, err := svc.billingService.GetModelPricing("claude-unknown-model")
	require.NoError(t, err)
	require.False(t, svc.billingService.HasIdentifiedPositiveTokenPricing("claude-unknown-model"))
	for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
		out, err := svc.ListGroupsForMode(t.Context(), mode)
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 3)
		models := plazaModelsByName(out[0].Models)
		require.Contains(t, models, "group-only")
		require.NotNil(t, models["group-only"].Pricing)
		require.NotNil(t, models["group-only"].Pricing.InputPrice)
		require.InDelta(t, 1e-6, *models["group-only"].Pricing.InputPrice, 1e-15)
		require.NotContains(t, models, "free-placeholder")
		require.NotContains(t, models, "claude-unknown-model")
		require.NotContains(t, models, "excluded")
		require.Contains(t, models, "global-text")
		require.Contains(t, models, "global-image")
		require.InDelta(t, 2e-6, *models["global-text"].Pricing.InputPrice, 1e-15)
		image := models["global-image"].Pricing
		require.NotNil(t, image)
		require.Equal(t, BillingModeImage, image.BillingMode)
		require.NotNil(t, image.PerRequestPrice)
		require.InDelta(t, 0.034, *image.PerRequestPrice, 1e-12)
	}
}

func TestPlazaGlobalPricingDoesNotReopenDisabledOrRestrictedEmptyChannels(t *testing.T) {
	catalog := newStubPricingServiceFromJSON(t, openAILadderCatalogJSON)
	for _, ch := range []Channel{
		{ID: 1, Name: "inactive", Status: "inactive", GroupIDs: []int64{10}},
		{ID: 2, Name: "restricted empty", Status: StatusActive, GroupIDs: []int64{10}, RestrictModels: true},
	} {
		t.Run(ch.Name, func(t *testing.T) {
			g := Group{ID: 10, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{{Models: []string{"gpt-5.4"}, InputPrice: testPtrFloat64(1e-6)}}}
			svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: PlatformOpenAI}, catalog)
			svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
				10: {plazaMappedAccount(1, PlatformOpenAI, "gpt-5.4", "gpt-5.5-pro")},
			}}}
			for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
				out, err := svc.ListGroupsForMode(t.Context(), mode)
				require.NoError(t, err)
				require.Empty(t, out)
			}
		})
	}
}

func TestPlazaGlobalPricingRestrictionSwitchPerGroup(t *testing.T) {
	// The same channel overlaps group 10 partially and group 20 not at all.
	channels := []Channel{plazaPricedChannel(1, "shared", []int64{10, 20}, PlatformOpenAI, "gpt-5.4", "unsupported")}
	groups := []Group{{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.25}, {ID: 20, Platform: PlatformOpenAI, RateMultiplier: 1}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI, 20: PlatformOpenAI}, newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "gpt-5.4", "gpt-5.5-pro", "unpriced")},
		20: {plazaMappedAccount(2, PlatformOpenAI, "gpt-5.5-pro", "unpriced")},
	}}}
	for _, restricted := range []bool{true, false, true} {
		channels[0].RestrictModels = restricted
		want := map[int64]map[string]float64{10: {"gpt-5.4": 3e-6}}
		if !restricted {
			want[10]["gpt-5.5-pro"] = 30e-6
			want[20] = map[string]float64{"gpt-5.5-pro": 30e-6}
		}
		for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
			out, err := svc.ListGroupsForMode(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, out, len(want))
			for _, g := range out {
				require.Contains(t, want, g.ID)
				requirePlazaTokenPrices(t, g.Models, want[g.ID])
			}
		}
	}
}

func requirePlazaTokenPrices(t *testing.T, models []PlazaModel, want map[string]float64) {
	t.Helper()
	byName := plazaModelsByName(models)
	require.Len(t, models, len(want))
	for name, price := range want {
		require.Contains(t, byName, name)
		card := byName[name].Pricing
		require.NotNil(t, card, "model %s", name)
		require.NotNil(t, card.InputPrice, "model %s", name)
		require.InDelta(t, price, *card.InputPrice, 1e-15, "model %s", name)
	}
}

func TestPlazaGlobalPricingPriorityWildcardsAndExplicitZero(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"shared-group": {InputCostPerToken: 9e-6}, "shared-channel": {InputCostPerToken: 9e-6},
		"shared-zero": {InputCostPerToken: 9e-6}, "shared-free": {InputCostPerToken: 9e-6},
	})
	ch := plazaPricedChannel(1, "prices", []int64{10}, PlatformOpenAI, "shared-*")
	ch.ModelPricing = append(ch.ModelPricing, ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"shared-zero"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(0)})
	g := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.3, ModelPricing: []ChannelModelPricing{
		{Models: []string{"shared-group", "private-*"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)},
		{Models: []string{"shared-free"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(0)},
	}}
	for _, restricted := range []bool{true, false} {
		ch.RestrictModels = restricted
		svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: PlatformOpenAI}, catalog)
		svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
			10: {plazaMappedAccount(1, PlatformOpenAI, "shared-group", "shared-channel", "shared-zero", "shared-free", "private-model", "unpriced")},
		}}}
		want := map[string]float64{"shared-group": 1e-6, "shared-channel": 3e-6, "shared-zero": 0, "shared-free": 0}
		if !restricted {
			want["private-model"] = 1e-6
		}
		for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
			out, err := svc.ListGroupsForMode(t.Context(), mode)
			require.NoError(t, err)
			require.Len(t, out, 1)
			requirePlazaTokenPrices(t, out[0].Models, want)
		}
	}
}

func TestPlazaGlobalPricingPerformanceMatchesVisibleCards(t *testing.T) {
	g := &Group{ID: 8, Status: StatusActive, Platform: PlatformOpenAI}
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"visible":         {InputCostPerToken: 1e-6},
		"missing-account": {InputCostPerToken: 2e-6},
	})
	plaza := newPlazaServiceWithBilling(nil, []Group{*g}, nil, catalog)
	plaza.groupRepo = multiGroupRepoStub{groups: map[int64]*Group{g.ID: g}}
	plaza.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		g.ID: {plazaMappedAccount(1, PlatformOpenAI, "visible", "unpriced-model")},
	}}}
	repo := &plazaPerformanceSpy{}
	performance := NewModelPlazaPerformanceService(plaza, repo, nil)
	rt := ModelPlazaRuntime{Enabled: true, Mode: ModelPlazaModeV2, PerformanceEnabled: true, Monitor: ChannelMonitorRuntime{Enabled: true, Mode: ChannelMonitorModeV3}}
	shown := PlazaPerformanceModel{Platform: PlatformOpenAI, Model: "visible"}
	for _, selected := range []*PlazaPerformanceModel{nil, &shown} {
		got, err := performance.Get(t.Context(), rt, 0, g.ID, selected)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, []PlazaPerformanceModel{shown}, repo.pairs)
	}
	for _, name := range []string{"missing-account", "unpriced-model"} {
		got, err := performance.Get(t.Context(), rt, 0, g.ID, &PlazaPerformanceModel{Platform: PlatformOpenAI, Model: name})
		require.NoError(t, err)
		require.Nil(t, got)
	}
	require.Equal(t, 2, repo.calls)
}

func TestPlazaGlobalPricingPerformanceFollowsRestrictionSwitch(t *testing.T) {
	g := &Group{ID: 8, Status: StatusActive, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{
		{Models: []string{"group-only"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)},
	}}
	channels := []Channel{plazaPricedChannel(1, "shared", []int64{g.ID}, g.Platform, "channel-only")}
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{"global-only": {InputCostPerToken: 2e-6}})
	plaza := newPlazaServiceWithBilling(channels, []Group{*g}, map[int64]string{g.ID: g.Platform}, catalog)
	plaza.groupRepo = multiGroupRepoStub{groups: map[int64]*Group{g.ID: g}}
	channelRepo, ok := plaza.channelRepo.(*mockChannelRepository)
	require.True(t, ok)
	channelRepo.getChannelIDByGroupIDFn = func(context.Context, int64) (int64, error) { return channels[0].ID, nil }
	channelRepo.getByIDFn = func(context.Context, int64) (*Channel, error) { return &channels[0], nil }
	plaza.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		g.ID: {plazaMappedAccount(1, g.Platform, "channel-only", "group-only", "global-only", "unpriced")},
	}}}
	repo := &plazaPerformanceSpy{}
	performance := NewModelPlazaPerformanceService(plaza, repo, nil)
	rt := ModelPlazaRuntime{Enabled: true, Mode: ModelPlazaModeV2, PerformanceEnabled: true, Monitor: ChannelMonitorRuntime{Enabled: true, Mode: ChannelMonitorModeV3}}
	for _, restricted := range []bool{true, false, true} {
		channels[0].RestrictModels = restricted
		want := []PlazaPerformanceModel{{Platform: g.Platform, Model: "channel-only"}}
		if !restricted {
			want = append(want, PlazaPerformanceModel{Platform: g.Platform, Model: "group-only"}, PlazaPerformanceModel{Platform: g.Platform, Model: "global-only"})
		}
		got, err := performance.Get(t.Context(), rt, 0, g.ID, nil)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.ElementsMatch(t, want, repo.pairs)
		for _, name := range []string{"group-only", "global-only", "unpriced"} {
			before := repo.calls
			selected := PlazaPerformanceModel{Platform: g.Platform, Model: name}
			got, err = performance.Get(t.Context(), rt, 0, g.ID, &selected)
			require.NoError(t, err)
			if restricted || name == "unpriced" {
				require.Nil(t, got)
				require.Equal(t, before, repo.calls)
			} else {
				require.NotNil(t, got)
				require.Equal(t, before+1, repo.calls)
				require.Equal(t, []PlazaPerformanceModel{selected}, repo.pairs)
			}
		}
	}
}

func TestPlazaDefaultsHonorChannelBillingModelAndKeepPublicName(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"public": {InputCostPerToken: 2e-6}, "mapped": {InputCostPerToken: 0.15e-6}, "upstream": {InputCostPerToken: 1e-6},
	})
	g := Group{ID: 10, Platform: PlatformOpenAI, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"public"}}}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{10},
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {"public": "mapped"}}}
	a := plazaMappedAccount(1, PlatformOpenAI, "mapped")
	a.Credentials["model_mapping"] = map[string]any{"mapped": "upstream"}
	for source, want := range map[string]float64{"": 0.15e-6, BillingModelSourceRequested: 2e-6, BillingModelSourceUpstream: 1e-6} {
		ch.BillingModelSource = source
		svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: PlatformOpenAI}, catalog)
		svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {a}}}}
		out, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 1)
		m := out[0].Models[0]
		require.Equal(t, "public", m.Name)
		require.InDelta(t, want, *m.Pricing.InputPrice, 1e-15, source)
	}
}

func TestPlazaDefaultImagePriceKeepsSizeTiersAndPermissions(t *testing.T) {
	const model = "gemini-3-pro-image-preview"
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		model: {Mode: "image_generation", InputCostPerToken: 2e-6, OutputCostPerToken: 12e-6, OutputCostPerImage: 0.134},
	})
	groups := []Group{{ID: 10, Platform: PlatformGemini, AllowImageGeneration: true, ImagePrice2K: testPtrFloat64(0.18)},
		{ID: 20, Platform: PlatformGemini, AllowImageGeneration: false}}
	svc := newPlazaServiceWithBilling(nil, groups, nil, catalog)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformGemini, model)}, 20: {plazaMappedAccount(2, PlatformGemini, model)},
	}}}
	out, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, int64(10), out[0].ID)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.Len(t, p.Intervals, 3)
	for i, want := range []float64{0.134, 0.18, 0.268} {
		require.InDelta(t, want, *p.Intervals[i].PerRequestPrice, 1e-12)
	}
}

func TestPlazaGlobalPriceUsesAccountBillingModelAndRejectsAmbiguousRoutes(t *testing.T) {
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"gpt-4.1":     {InputCostPerToken: 2e-6, OutputCostPerToken: 8e-6},
		"gpt-4o-mini": {InputCostPerToken: 0.15e-6, OutputCostPerToken: 0.60e-6},
	})
	g := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 0.5}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, catalog)
	exact := plazaMappedAccount(1, PlatformOpenAI, "gpt-4.1")
	exact.Credentials["model_mapping"] = map[string]any{"gpt-4.1": "gpt-4o-mini"}
	accounts := &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {exact}}}
	svc.gatewayService = &GatewayService{accountRepo: accounts}
	out, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, "gpt-4.1", m.Name)
	require.InDelta(t, 0.15e-6, *m.Pricing.InputPrice, 1e-15)
	require.InDelta(t, 0.60e-6, *m.Pricing.OutputPrice, 1e-15)
	wild := plazaMappedAccount(2, PlatformOpenAI, "gpt-*")
	wild.Credentials["model_mapping"] = map[string]any{"gpt-*": "gpt-4.1"}
	accounts.byGroup[10] = append(accounts.byGroup[10], wild)
	out, err = svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Empty(t, out)
}
