//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func plazaMappedAccount(id int64, platform string, names ...string) Account {
	mapping := make(map[string]any, len(names))
	for _, name := range names {
		mapping[name] = name
	}
	return Account{
		ID: id, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": mapping},
	}
}

// 价格计算用例为每条价卡配套可服务的账号。可见性用例另外指定独立的账号快照。
func plazaPricingGateway(channels []Channel) *GatewayService {
	byGroup := make(map[int64][]Account)
	var id int64
	for _, ch := range channels {
		for _, card := range ch.ModelPricing {
			id++
			a := plazaMappedAccount(id, card.Platform, card.Models...)
			for _, gid := range ch.GroupIDs {
				byGroup[gid] = append(byGroup[gid], a)
			}
		}
	}
	return &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: byGroup}}
}

// newPlazaService 构造 ListGroups 测试用的 ModelPlazaService（不接计费服务：展示定价原样透传）。
func newPlazaService(channels []Channel, groups []Group, pricing *PricingService) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
	}
	return NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, pricing, nil, nil, plazaPricingGateway(channels))
}

func plazaPricedChannel(id int64, name string, groupIDs []int64, platform string, models ...string) Channel {
	return Channel{
		ID:       id,
		Name:     name,
		Status:   StatusActive,
		GroupIDs: groupIDs,
		ModelPricing: []ChannelModelPricing{{
			Platform:    platform,
			Models:      models,
			BillingMode: BillingModeToken,
			InputPrice:  testPtrFloat64(3e-6),
			OutputPrice: testPtrFloat64(1.5e-5),
		}},
	}
}

func TestListPlazaGroups_GroupCentricAggregation(t *testing.T) {
	// 两个渠道挂同一分组:模型并入同一 PlazaGroup;无模型的分组不返回。
	channels := []Channel{
		plazaPricedChannel(1, "chA", []int64{10}, "anthropic", "claude-sonnet"),
		plazaPricedChannel(2, "chB", []int64{10}, "anthropic", "claude-opus"),
	}
	groups := []Group{
		{ID: 10, Name: "g-main", Description: "desc", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "g-empty", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1, "无模型的分组不应返回")
	require.Equal(t, int64(10), out[0].ID)
	require.Equal(t, "desc", out[0].Description)
	require.Len(t, out[0].Models, 2)
	// 组内模型按名称排序
	require.Equal(t, "claude-opus", out[0].Models[0].Name)
	require.Equal(t, "claude-sonnet", out[0].Models[1].Name)
}

func TestListPlazaGroups_Fable51HasNoImplicitReasoningMultiplier(t *testing.T) {
	ch := plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-fable-5-1")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: "anthropic"}}, nil)
	groups, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	require.Empty(t, groups[0].Models[0].Pricing.ReasoningEffortMultipliers)
}

func TestListPlazaGroups_UnpricedMappingDoesNotShadowFirstPrice(t *testing.T) {
	// 同名模型以首个有价且可调度的渠道为准。
	unpriced := Channel{
		ID: 1, Name: "alpha", Status: StatusActive, GroupIDs: []int64{10},
		// 仅映射，不提供价卡。
		ModelMapping: map[string]map[string]string{
			"anthropic": {"claude-sonnet": "claude-sonnet"},
		},
	}
	priced := plazaPricedChannel(2, "beta", []int64{10}, "anthropic", "claude-sonnet")
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}

	later := plazaPricedChannel(3, "gamma", []int64{10}, "anthropic", "claude-sonnet")
	later.ModelPricing[0].InputPrice = testPtrFloat64(8e-6)
	svc := newPlazaService([]Channel{later, priced, unpriced}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.NotNil(t, out[0].Models[0].Pricing)
	require.NotNil(t, out[0].Models[0].Pricing.InputPrice)
	require.Equal(t, 3e-6, *out[0].Models[0].Pricing.InputPrice)
}

func TestListPlazaGroups_PlatformIsolation(t *testing.T) {
	// 渠道同时有 anthropic/openai 定价,anthropic 分组只应看到 anthropic 模型。
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: "anthropic", Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: "openai", Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "g-claude", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "g-gpt", Platform: "openai", RateMultiplier: 1},
	}
	svc := newPlazaService([]Channel{ch}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string][]PlazaModel{}
	for _, g := range out {
		byName[g.Name] = g.Models
	}
	require.Len(t, byName["g-claude"], 1)
	require.Equal(t, "claude-sonnet", byName["g-claude"][0].Name)
	require.Len(t, byName["g-gpt"], 1)
	require.Equal(t, "gpt-5", byName["g-gpt"][0].Name)
}

func TestListPlazaGroups_CompositeIncludesConfiguredConcretePlatforms(t *testing.T) {
	anthropicPrice := 3e-6
	openAIPrice := 2e-6
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"shared-model"}, InputPrice: &anthropicPrice},
			{Platform: PlatformOpenAI, Models: []string{"shared-model"}, InputPrice: &openAIPrice},
			{Platform: "", Models: []string{"empty-platform"}},
			{Platform: PlatformComposite, Models: []string{"nested-composite"}},
			{Platform: "unknown-platform", Models: []string{"unknown-platform"}},
		},
	}
	groups := []Group{{ID: 10, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1}}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 2, "only concrete platforms are included and same-named models remain distinct")
	require.Equal(t, PlatformAnthropic, out[0].Models[0].Platform)
	require.Equal(t, PlatformOpenAI, out[0].Models[1].Platform)
	require.InDelta(t, anthropicPrice, *out[0].Models[0].Pricing.InputPrice, 1e-12)
	require.InDelta(t, openAIPrice, *out[0].Models[1].Pricing.InputPrice, 1e-12)
}

func TestListPlazaGroups_CompositeAndOrdinaryGroupsDoNotLeakPlatforms(t *testing.T) {
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "anthropic-only", Platform: PlatformAnthropic, RateMultiplier: 1},
		{ID: 20, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1},
	}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, group := range out {
		byName[group.Name] = group
	}
	require.Len(t, byName["anthropic-only"].Models, 1)
	require.Equal(t, []PlazaModel{{
		Name: "claude-sonnet", Platform: PlatformAnthropic, Pricing: byName["anthropic-only"].Models[0].Pricing,
	}}, byName["anthropic-only"].Models)
	require.Len(t, byName["composite"].Models, 2)
	require.Equal(t, []string{"claude-sonnet", "gpt-5"}, []string{
		byName["composite"].Models[0].Name,
		byName["composite"].Models[1].Name,
	})
	require.Equal(t, []string{PlatformAnthropic, PlatformOpenAI}, []string{
		byName["composite"].Models[0].Platform,
		byName["composite"].Models[1].Platform,
	})
}

func TestListPlazaGroups_InactiveChannelSkipped(t *testing.T) {
	inactive := plazaPricedChannel(1, "off", []int64{10}, "anthropic", "claude-sonnet")
	inactive.Status = "inactive"
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService([]Channel{inactive}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Empty(t, out)
}

func TestListPlazaGroups_SortedByRateMultiplierAsc(t *testing.T) {
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10, 20, 30}, "anthropic", "claude-sonnet"),
	}
	groups := []Group{
		{ID: 10, Name: "b-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "a-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 30, Name: "cheap", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Equal(t, "cheap", out[0].Name, "倍率低者在前")
	require.Equal(t, "a-standard", out[1].Name, "同倍率按名称")
	require.Equal(t, "b-standard", out[2].Name)
}

func TestListPlazaGroups_OfficialPricingFill(t *testing.T) {
	pricingSvc := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"claude-sonnet": {
			Mode:                                "chat",
			InputCostPerToken:                   3e-6,
			OutputCostPerToken:                  1.5e-5,
			CacheCreationInputTokenCost:         3.75e-6,
			CacheCreationInputTokenCostAbove1hr: 6e-6,
			CacheReadInputTokenCost:             3e-7,
		},
		"token-absent": {Mode: "image_generation", TokenPricingAbsent: true, OutputCostPerImage: 0.04},
	})
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-sonnet", "unknown-model", "token-absent"),
	}
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService(channels, groups, pricingSvc)
	// 官方价与计费同源：需要计费服务与解析器（官方参考不查渠道，解析器无需渠道服务）。
	svc.billingService = NewBillingService(&config.Config{}, pricingSvc)
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 3)

	byName := map[string]PlazaModel{}
	for _, m := range out[0].Models {
		byName[m.Name] = m
	}
	// 命中:填充完整官方价(含 1h 缓存写入)
	official := byName["claude-sonnet"].OfficialPricing
	require.NotNil(t, official)
	require.InDelta(t, 3e-6, *official.InputPrice, 1e-12)
	require.InDelta(t, 6e-6, *official.CacheWrite1hPrice, 1e-12)
	require.InDelta(t, 3e-7, *official.CacheReadPrice, 1e-12)
	// 未命中:nil(GetModelPricing 的 claude 系列模糊匹配对非 claude 名不生效)
	require.Nil(t, byName["unknown-model"].OfficialPricing)
	// TokenPricingAbsent 条目不作为官方 token 价展示
	require.Nil(t, byName["token-absent"].OfficialPricing)
}

func TestListPlazaGroups_DeepSeekProAliasOfficialPricing(t *testing.T) {
	pricingSvc := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{})
	channels := []Channel{
		plazaPricedChannel(1, "custom", []int64{10}, PlatformDeepseek,
			"deepseek-pro", "deepseek-v4-pro", "deepseek-flash", "deepseek-pro-preview"),
	}
	groups := []Group{{ID: 10, Name: "discount", Platform: PlatformDeepseek, RateMultiplier: 0.5}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformDeepseek}, pricingSvc)

	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, 0.5, out[0].RateMultiplier)
	require.Len(t, out[0].Models, 4)
	byName := make(map[string]PlazaModel)
	for _, model := range out[0].Models {
		byName[model.Name] = model
		// 官方参考价修正不能替换客户渠道价或预乘分组折扣。
		require.NotNil(t, model.Pricing)
		require.Equal(t, 3e-6, *model.Pricing.InputPrice)
		require.Equal(t, 1.5e-5, *model.Pricing.OutputPrice)
	}
	for _, model := range []string{"deepseek-pro", "deepseek-v4-pro"} {
		official := byName[model].OfficialPricing
		require.NotNil(t, official, model)
		require.InDelta(t, 4.5e-6, *official.InputPrice, 1e-15, model)
		require.InDelta(t, 13.5e-6, *official.OutputPrice, 1e-15, model)
		require.InDelta(t, 0.15e-6, *official.CacheReadPrice, 1e-15, model)
	}
	for _, model := range []string{"deepseek-flash", "deepseek-pro-preview"} {
		official := byName[model].OfficialPricing
		require.NotNil(t, official, model)
		input, output, cacheRead := 0.15e-6, 0.6e-6, 0.003e-6
		if model == "deepseek-flash" {
			input, output, cacheRead = 1e-6, 4e-6, 0.02e-6
		}
		require.InDelta(t, input, *official.InputPrice, 1e-15, model)
		require.InDelta(t, output, *official.OutputPrice, 1e-15, model)
		require.InDelta(t, cacheRead, *official.CacheReadPrice, 1e-15, model)
	}
}

func TestListPlazaGroups_GroupImagePriceOverridesChannelPricing(t *testing.T) {
	// 图片计费模型:档位价按实收口径合成(分组图片价 > 渠道档位价 > 渠道默认按次价),
	// 分组独立倍率字段透传;未配图片价的分组保持渠道定价原样。
	perReq := 0.2
	tier4K := 0.3
	imgPrice := 0.02
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"gpt-image-2"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: &perReq,
			Intervals:       []PricingInterval{{TierLabel: "4K", PerRequestPrice: &tier4K}},
		}},
	}}
	groups := []Group{
		{ID: 10, Name: "g-media", Platform: "openai", RateMultiplier: 1,
			ImagePrice1K: &imgPrice, ImageRateIndependent: true, ImageRateMultiplier: 1,
			VideoRateIndependent: true, VideoRateMultiplier: 0.7},
		{ID: 20, Name: "g-plain", Platform: "openai", RateMultiplier: 0.1},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, g := range out {
		byName[g.Name] = g
	}

	media := byName["g-media"]
	require.True(t, media.ImageRateIndependent)
	require.True(t, media.VideoRateIndependent)
	require.InDelta(t, 0.7, media.VideoRateMultiplier, 1e-9)
	require.InDelta(t, 1.0, media.ImageRateMultiplier, 1e-9)
	require.Len(t, media.Models, 1)
	p := media.Models[0].Pricing
	require.NotNil(t, p)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.02, tierPrices["1K"], 1e-9, "1K 用分组图片价")
	require.InDelta(t, 0.2, tierPrices["2K"], 1e-9, "2K 分组未配,回落渠道默认按次价")
	require.InDelta(t, 0.3, tierPrices["4K"], 1e-9, "4K 分组未配,回落渠道档位价")

	plain := byName["g-plain"]
	require.False(t, plain.ImageRateIndependent)
	require.False(t, plain.VideoRateIndependent)
	require.Len(t, plain.Models, 1)
	pp := plain.Models[0].Pricing
	require.NotNil(t, pp)
	require.Len(t, pp.Intervals, 1, "未配分组图片价:渠道定价原样")
	require.InDelta(t, 0.2, *pp.PerRequestPrice, 1e-9)

	// 合成为克隆,渠道原始定价不被修改
	require.Len(t, channels[0].ModelPricing[0].Intervals, 1)
}

func TestListPlazaGroups_GroupModelImagePricingWinsOverGroupImageTiers(t *testing.T) {
	groupImage1K, groupImage2K, groupImage4K := 0.05, 0.055, 0.06
	model1K, model2K, model4K := 0.05, 0.075, 0.1
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.2),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1,
		ImagePrice1K: &groupImage1K, ImagePrice2K: &groupImage2K, ImagePrice4K: &groupImage4K,
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.1),
			Intervals: []PricingInterval{
				{TierLabel: "1K", PerRequestPrice: &model1K},
				{TierLabel: "2K", PerRequestPrice: &model2K},
				{TierLabel: "4K", PerRequestPrice: &model4K},
			},
		}},
	}}

	out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.05, tierPrices["1K"], 1e-9)
	require.InDelta(t, 0.075, tierPrices["2K"], 1e-9)
	require.InDelta(t, 0.1, tierPrices["4K"], 1e-9)
}

func TestListPlazaGroups_GroupModelFlatImagePriceWinsOverGroupImageTiers(t *testing.T) {
	groupPrice := 0.2
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: "openai", Models: []string{"gemini-3.1-flash-lite-image"},
			BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.2),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1,
		ImagePrice1K: &groupPrice,
		ModelPricing: []ChannelModelPricing{{
			Platform: "openai", Models: []string{"gemini-3.1-flash-lite-image"},
			BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.1),
		}},
	}}

	out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.NotNil(t, p.PerRequestPrice)
	require.InDelta(t, 0.1, *p.PerRequestPrice, 1e-9)
	require.Empty(t, p.Intervals, "模型级固定价不应被分组图片档位覆盖")
}

func TestListPlazaGroups_GroupImagePriceIgnoredForNonImageModes(t *testing.T) {
	// token 模式定价不受分组图片价影响。
	imgPrice := 0.02
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, "openai", "gpt-5")}
	groups := []Group{{ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1, ImagePrice1K: &imgPrice}}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.Empty(t, p.Intervals)
	require.NotNil(t, p.InputPrice)
	require.Nil(t, p.PerRequestPrice)
}

func TestListPlazaGroups_Image8KTierShownOnlyWhenExplicitlyPriced(t *testing.T) {
	p1K, p2K, p4K, p8K := 0.03, 0.05, 0.11, 0.34
	ch8K := 0.35

	t.Run("hides 8K when neither group nor channel configures 8K", func(t *testing.T) {
		channels := []Channel{{
			ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
			ModelPricing: []ChannelModelPricing{{
				Platform:        PlatformGemini,
				Models:          []string{"gemini-3-pro-image"},
				BillingMode:     BillingModeImage,
				PerRequestPrice: testPtrFloat64(0.134),
			}},
		}}
		groups := []Group{{
			ID: 10, Name: "g", Platform: PlatformGemini, RateMultiplier: 1,
			ImagePrice1K: &p1K, ImagePrice2K: &p2K, ImagePrice4K: &p4K,
		}}

		out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, out, 1)
		p := out[0].Models[0].Pricing
		require.Len(t, p.Intervals, 3)
		labels := []string{p.Intervals[0].TierLabel, p.Intervals[1].TierLabel, p.Intervals[2].TierLabel}
		require.Equal(t, []string{"1K", "2K", "4K"}, labels)
	})

	t.Run("shows 8K when group configures ImagePrice8K", func(t *testing.T) {
		channels := []Channel{{
			ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
			ModelPricing: []ChannelModelPricing{{
				Platform:        PlatformGemini,
				Models:          []string{"gemini-nano-banana-3"},
				BillingMode:     BillingModeImage,
				PerRequestPrice: testPtrFloat64(0.05),
			}},
		}}
		groups := []Group{{
			ID: 10, Name: "g", Platform: PlatformGemini, RateMultiplier: 1,
			ImagePrice1K: &p1K, ImagePrice2K: &p2K, ImagePrice4K: &p4K, ImagePrice8K: &p8K,
		}}

		out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
		require.NoError(t, err)
		p := out[0].Models[0].Pricing
		require.Len(t, p.Intervals, 4)
		require.Equal(t, "8K", p.Intervals[3].TierLabel)
		require.InDelta(t, 0.34, *p.Intervals[3].PerRequestPrice, 1e-9)
	})

	t.Run("shows channel 8K when channel interval configures 8K and group overrides it when set", func(t *testing.T) {
		channels := []Channel{{
			ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10, 11},
			ModelPricing: []ChannelModelPricing{{
				Platform:        PlatformGemini,
				Models:          []string{"gemini-nano-banana-3"},
				BillingMode:     BillingModeImage,
				PerRequestPrice: testPtrFloat64(0.05),
				Intervals: []PricingInterval{
					{TierLabel: "8K", PerRequestPrice: &ch8K},
				},
			}},
		}}
		groups := []Group{
			{ID: 10, Name: "g-channel-8k", Platform: PlatformGemini, RateMultiplier: 1, ImagePrice1K: &p1K},
			{ID: 11, Name: "g-group-8k", Platform: PlatformGemini, RateMultiplier: 1, ImagePrice1K: &p1K, ImagePrice8K: &p8K},
		}

		out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, out, 2)
		byName := map[string]*ChannelModelPricing{}
		for _, g := range out {
			byName[g.Name] = g.Models[0].Pricing
		}
		require.Len(t, byName["g-channel-8k"].Intervals, 4)
		require.Equal(t, "8K", byName["g-channel-8k"].Intervals[3].TierLabel)
		require.InDelta(t, 0.35, *byName["g-channel-8k"].Intervals[3].PerRequestPrice, 1e-9)

		require.Len(t, byName["g-group-8k"].Intervals, 4)
		require.Equal(t, "8K", byName["g-group-8k"].Intervals[3].TierLabel)
		require.InDelta(t, 0.34, *byName["g-group-8k"].Intervals[3].PerRequestPrice, 1e-9)
	})
}

func TestListPlazaGroups_RepoErrorsPropagate(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, sentinel },
	}
	svc := NewModelPlazaService(repo, &stubGroupRepoForAvailable{}, nil, nil, nil, nil)
	out, err := svc.ListGroups(context.Background())
	require.Nil(t, out)
	require.ErrorIs(t, err, sentinel)

	svc2 := NewModelPlazaService(
		&mockChannelRepository{listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, nil }},
		&stubGroupRepoForAvailable{listActiveErr: sentinel},
		nil, nil, nil, nil,
	)
	out2, err2 := svc2.ListGroups(context.Background())
	require.Nil(t, out2)
	require.ErrorIs(t, err2, sentinel)
}

// newPlazaServiceWithBilling 构造接入计费服务与解析器的广场服务：解析器的渠道服务与广场共用同一份渠道数据。
func newPlazaServiceWithBilling(channels []Channel, groups []Group, groupPlatforms map[int64]string, catalog *PricingService) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
		getGroupPlatformsFn: func(ctx context.Context, _ []int64) (map[int64]string, error) {
			return groupPlatforms, nil
		},
	}
	cs := NewChannelService(repo, nil, nil, nil, nil)
	bs := NewBillingService(&config.Config{}, catalog)
	return NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, catalog, bs, NewModelPricingResolver(cs, bs), plazaPricingGateway(channels))
}

func plazaModelsByName(models []PlazaModel) map[string]PlazaModel {
	out := make(map[string]PlazaModel, len(models))
	for _, m := range models {
		out[m.Name] = m
	}
	return out
}

func TestListGroups_TokenLadderFollowsGroupToggle(t *testing.T) {
	// 同一渠道挂开启/关闭阶梯的两个分组：实付档位随分组开关，官方阶梯不受影响。
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-5.4"}, BillingMode: BillingModeToken}},
	}}
	groups := []Group{
		{ID: 10, Name: "on", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true},
		{ID: 20, Name: "off", Platform: PlatformOpenAI, RateMultiplier: 2, LongContextPricingEnabled: false},
	}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI, 20: PlatformOpenAI},
		newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)

	on, off := out[0], out[1]
	require.True(t, on.LongContextPricingEnabled)
	require.False(t, off.LongContextPricingEnabled)

	onModel := on.Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, onModel.LongContextBasis)
	require.Len(t, onModel.Pricing.Intervals, 2)
	require.Equal(t, "≤272K", onModel.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">272K", onModel.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *onModel.Pricing.InputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 22.5e-6, *onModel.Pricing.Intervals[1].OutputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].CacheWritePrice, 1e-15)
	require.InDelta(t, 0.5e-6, *onModel.Pricing.Intervals[1].CacheReadPrice, 1e-15)

	offModel := off.Models[0]
	require.Empty(t, offModel.LongContextBasis)
	require.Empty(t, offModel.Pricing.Intervals)
	require.InDelta(t, 2.5e-6, *offModel.Pricing.InputPrice, 1e-15)

	v2, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, v2, len(out))
	for i := range out {
		require.Nil(t, v2[i].Models[0].OfficialPricing)
		require.Equal(t, out[i].Models[0].Pricing, v2[i].Models[0].Pricing)
		require.Equal(t, out[i].Models[0].LongContextBasis, v2[i].Models[0].LongContextBasis)
	}

	for _, m := range []PlazaModel{onModel, offModel} {
		require.NotNil(t, m.OfficialPricing)
		require.Len(t, m.OfficialPricing.Intervals, 2, "官方阶梯不受分组开关影响")
		require.InDelta(t, 5e-6, *m.OfficialPricing.Intervals[1].InputPrice, 1e-15)
		require.InDelta(t, 2.5e-6, *m.OfficialPricing.InputPrice, 1e-15)
	}
}

func TestListGroups_GeminiCatalogLadderShownWholeRequest(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformGemini, Models: []string{"gemini-2.5-pro"}, BillingMode: BillingModeToken}},
	}}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformGemini, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformGemini},
		newStubPricingServiceFromJSON(t, geminiLadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	m := out[0].Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 2)
	require.Equal(t, "≤200K", m.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">200K", m.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *m.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 15e-6, *m.Pricing.Intervals[1].OutputPrice, 1e-15)
	// 官方参考价与实付同源：都来自目录数据的阶梯字段
	require.NotNil(t, m.OfficialPricing)
	require.Len(t, m.OfficialPricing.Intervals, 2)
}

func TestListGroups_GroupTokenCardOverridesChannelPricing(t *testing.T) {
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "claude-sonnet-4")}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true,
		ModelPricing: []ChannelModelPricing{{Models: []string{"claude-sonnet-*"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)}},
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.InDelta(t, 1e-6, *m.Pricing.InputPrice, 1e-15, "分组价卡优先于渠道平价")
	require.InDelta(t, 15e-6, *m.Pricing.OutputPrice, 1e-15, "卡未配置的项回落目录价")
	require.Empty(t, m.Pricing.Intervals)
}

func TestListGroups_ImageModelKeepsTierSynthesisWithBilling(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"gpt-image-2"}, BillingMode: BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.04),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true,
		ImagePrice1K: testPtrFloat64(0.02),
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.Empty(t, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 3)
	require.InDelta(t, 0.02, *m.Pricing.Intervals[0].PerRequestPrice, 1e-12)
	require.InDelta(t, 0.04, *m.Pricing.Intervals[1].PerRequestPrice, 1e-12)
}

func TestListGroups_CatalogMissingStillShowsChannelFlatPricing(t *testing.T) {
	// 目录查不到的模型：计费按渠道平价（未配置项 $0），广场单档展示渠道平价，官方价为空。
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "unknown-model-xyz")}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.Pricing)
	require.InDelta(t, 3e-6, *m.Pricing.InputPrice, 1e-15)
	require.Empty(t, m.Pricing.Intervals)
	require.Nil(t, m.Pricing.CacheWritePrice, "目录无价且渠道未配置 → 无价")
	require.Nil(t, m.OfficialPricing)
}

func TestListGroups_TimePricingPassthrough(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformDeepseek, Models: []string{"deepseek-chat"}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.28e-6), OutputPrice: testPtrFloat64(0.42e-6),
			TimePricing: &ChannelTimePricing{Timezone: "Asia/Shanghai", Periods: []ChannelTimePricingPeriod{
				{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5},
			}},
		}},
	}}
	groups := []Group{{ID: 10, Name: "cn", Platform: PlatformDeepseek, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformDeepseek}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.TimePricing)
	require.Equal(t, "Asia/Shanghai", m.TimePricing.Timezone)
	require.Len(t, m.TimePricing.Periods, 1)
	require.InDelta(t, 0.5, m.TimePricing.Periods[0].Multiplier, 1e-12)
	// 展示单价为标准时段价
	require.InDelta(t, 0.28e-6, *m.Pricing.InputPrice, 1e-15)
}

func TestListPlazaGroups_AccountRepoErrorPropagates(t *testing.T) {
	sentinel := errors.New("account repository unavailable")
	ch := plazaPricedChannel(1, "ch", []int64{10}, PlatformOpenAI, "test")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformOpenAI}}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{err: sentinel}}
	out, err := svc.ListGroups(context.Background())
	require.Nil(t, out)
	require.ErrorIs(t, err, sentinel)
}

func TestPlazaRequiresAccountCatalogForActiveGroups(t *testing.T) {
	ch := plazaPricedChannel(1, "ch", []int64{10}, PlatformOpenAI, "priced")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformOpenAI}}, nil)
	for _, gateway := range []*GatewayService{nil, {}, {accountRepo: struct{ AccountRepository }{}}} {
		svc.gatewayService = gateway
		out, err := svc.ListGroups(t.Context())
		require.Error(t, err)
		require.Empty(t, out)
	}
}

func TestPlazaPriceIntersectionUsesGroupLocalAccountUnion(t *testing.T) {
	ch := plazaPricedChannel(1, "shared", []int64{10, 20}, PlatformOpenAI, "first", "second", "third", "price-only")
	groups := []Group{{ID: 10, Platform: PlatformOpenAI}, {ID: 20, Platform: PlatformOpenAI}}
	repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "first", "unpriced"), plazaMappedAccount(2, PlatformOpenAI, "second")},
		20: {plazaMappedAccount(3, PlatformOpenAI, "third")},
	}}
	svc := newPlazaService([]Channel{ch}, groups, nil)
	svc.gatewayService = &GatewayService{accountRepo: repo}
	check := func(want map[int64][]string) {
		t.Helper()
		for _, mode := range []string{ModelPlazaModeV1, ModelPlazaModeV2} {
			out, err := svc.ListGroupsForMode(t.Context(), mode)
			require.NoError(t, err)
			got := make(map[int64][]string)
			for _, g := range out {
				for _, m := range g.Models {
					got[g.ID] = append(got[g.ID], m.Name)
				}
			}
			require.Len(t, out, len(want))
			require.Equal(t, want, got, "mode %s", mode)
		}
	}
	check(map[int64][]string{10: {"first", "second"}, 20: {"third"}})
	repo.byGroup[10] = []Account{plazaMappedAccount(1, PlatformOpenAI, "third")}
	repo.byGroup[20] = nil
	check(map[int64][]string{10: {"third"}})
}

func TestPlazaRequiresPublicPriceCardAndKeepsExplicitZero(t *testing.T) {
	ch := Channel{
		ID: 1, Name: "prices", Status: StatusActive, GroupIDs: []int64{10},
		RestrictModels: true, BillingModelSource: BillingModelSourceRequested,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {"mapping-only": "free", "global-only": "global-only"}},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"free"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(0)},
			{Platform: PlatformOpenAI, Models: []string{"no-price"}, BillingMode: BillingModeToken},
			{Platform: PlatformOpenAI, Models: []string{"video"}, BillingMode: BillingModeVideo, Intervals: []PricingInterval{{TierLabel: "720p", PerRequestPrice: testPtrFloat64(0.5)}}},
		},
	}
	groups := []Group{{ID: 10, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{
		{Models: []string{"group-only"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)},
	}}}
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{"global-only": {Mode: "chat", InputCostPerToken: 1e-6}})
	svc := newPlazaService([]Channel{ch}, groups, catalog)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "free", "no-price", "video", "global-only", "group-only")},
	}}}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 2)
	models := plazaModelsByName(out[0].Models)
	require.Contains(t, models, "free")
	require.NotNil(t, models["free"].Pricing)
	require.NotNil(t, models["free"].Pricing.InputPrice)
	require.Zero(t, *models["free"].Pricing.InputPrice)
	require.Contains(t, models, "video")
	require.NotNil(t, models["video"].Pricing)
	require.Len(t, models["video"].Pricing.Intervals, 1)
	require.Equal(t, 0.5, *models["video"].Pricing.Intervals[0].PerRequestPrice)
}

func TestListPlazaGroups_AccountModelsWithoutPricingSource(t *testing.T) {
	groups := []Group{
		{ID: 10, Platform: PlatformOpenAI},
		{ID: 20, Platform: PlatformAnthropic},
		{ID: 30, Platform: PlatformOpenAI}, // no accounts
	}
	svc := newPlazaService(nil, groups, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {{ID: 1, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6-astra": "gpt-6-astra"}}}},
		20: {{ID: 2, Platform: PlatformAnthropic, Credentials: map[string]any{"model_mapping": map[string]any{"claude-opus-4-8": "claude-opus-4-8"}}}},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Empty(t, out, "an account alone cannot produce a price without a channel or global pricing source")
}

func TestListPlazaGroups_AccountCatalogHonorsGroupAllowlistAndPlatform(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformOpenAI, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"gpt-6-astra", "claude-opus-4-8"}}}
	ch := plazaPricedChannel(1, "ch", []int64{10}, PlatformOpenAI, "gpt-6-astra", "blocked-channel-model", "blocked-account-model", "claude-opus-4-8")
	svc := newPlazaService([]Channel{ch}, []Group{g}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {
			{ID: 1, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6-astra": "gpt-6-astra", "blocked-account-model": "upstream"}}},
			{ID: 2, Platform: PlatformAnthropic, Credentials: map[string]any{"model_mapping": map[string]any{"claude-opus-4-8": "upstream"}}},
		},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.Equal(t, "gpt-6-astra", out[0].Models[0].Name)
}

func TestListPlazaGroups_AccountCatalogKeepsChannelPricing(t *testing.T) {
	ch := Channel{ID: 1, Name: "video", Status: StatusActive, GroupIDs: []int64{10}, ModelPricing: []ChannelModelPricing{
		{Platform: PlatformGrok, Models: []string{"grok-imagine-video"}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(1.5)},
	}}
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformGrok}}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {{ID: 1, Platform: PlatformGrok, Credentials: map[string]any{"model_mapping": map[string]any{"grok-imagine-video": "upstream", "grok-4.5": "upstream"}}}},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	models := plazaModelsByName(out[0].Models)
	require.NotContains(t, models, "grok-4.5")
	require.Equal(t, BillingModePerRequest, models["grok-imagine-video"].Pricing.BillingMode)
	require.Equal(t, 1.5, *models["grok-imagine-video"].Pricing.PerRequestPrice)
}

func TestListPlazaGroups_UnmappedAccountsUseGatewayCatalogs(t *testing.T) {
	channels := []Channel{
		plazaPricedChannel(1, "openai", []int64{10}, PlatformOpenAI, "gpt-6-astra", "invented-model"),
		plazaPricedChannel(2, "anthropic", []int64{20}, PlatformAnthropic, "claude-opus-4-8", "invented-model"),
		plazaPricedChannel(3, "cn", []int64{30}, PlatformDeepseek, "claude-opus-4-8", "invented-model"),
	}
	svc := newPlazaService(channels, []Group{
		{ID: 10, Platform: PlatformOpenAI},
		{ID: 20, Platform: PlatformAnthropic},
		{ID: 30, Platform: PlatformDeepseek},
	}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {{ID: 1, Platform: PlatformOpenAI}},
		20: {{ID: 2, Platform: PlatformAnthropic}},
		30: {{ID: 3, Platform: PlatformDeepseek}},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2, "CN provider without mapped models must not advertise Claude defaults")
	// The gateway lists both public IDs and matches the Astra card for both.
	// An arbitrary price-only name must still be excluded from each group.
	requirePlazaTokenPrices(t, out[0].Models, map[string]float64{"gpt-6": 3e-6, "gpt-6-astra": 3e-6})
	require.Len(t, out[1].Models, 1)
	require.Equal(t, "claude-opus-4-8", out[1].Models[0].Name)
}

func TestListPlazaGroups_WildcardsAreNotModelCards(t *testing.T) {
	ch := plazaPricedChannel(1, "wild", []int64{10}, PlatformAnthropic, "claude-*")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformAnthropic}}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {{ID: 1, Platform: PlatformAnthropic, Credentials: map[string]any{"model_mapping": map[string]any{"claude-*": "*", "claude-opus-4-8": "upstream", "unpriced": "upstream"}}}},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.Equal(t, "claude-opus-4-8", out[0].Models[0].Name)
	require.Equal(t, 3e-6, *out[0].Models[0].Pricing.InputPrice)
}

func TestListPlazaGroups_MixedGeminiAccounts(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprint(mixed), func(t *testing.T) {
			ch := plazaPricedChannel(1, "mix", []int64{10}, PlatformGemini, "gemini-3-pro-preview", "claude-opus-4-8")
			svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformGemini}}, nil)
			svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
				10: {{ID: 1, Platform: PlatformAntigravity,
					Extra: map[string]any{"mixed_scheduling": mixed},
					Credentials: map[string]any{"model_mapping": map[string]any{
						"gemini-3-pro-preview": "upstream", "claude-opus-4-8": "upstream",
					}},
				}},
			}}}
			out, err := svc.ListGroups(context.Background())
			require.NoError(t, err)
			if !mixed {
				require.Empty(t, out)
				return
			}
			require.Len(t, out, 1)
			require.Contains(t, plazaModelsByName(out[0].Models), "gemini-3-pro-preview")
			require.NotContains(t, plazaModelsByName(out[0].Models), "claude-opus-4-8")
			for _, model := range out[0].Models {
				require.Equal(t, PlatformGemini, model.Platform)
			}
		})
	}
}

func TestListPlazaGroups_DefaultCatalogHonorsAccountGroupLimits(t *testing.T) {
	for _, tc := range []struct {
		name           string
		platform       string
		allowed        []string
		groupAllowlist GroupModelAllowlist
		wantEmpty      bool
	}{
		{name: "wildcard restriction", platform: PlatformAnthropic, allowed: []string{"claude-haiku-*"}},
		{name: "composite restriction", platform: PlatformComposite, allowed: []string{"claude-haiku-*"}},
		{
			name: "group allowlist cannot restore blocked models", platform: PlatformAnthropic,
			allowed:        []string{"claude-haiku-*"},
			groupAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"claude-haiku-4-5-20251001", "claude-opus-4-8"}},
		},
		{name: "no matching defaults", platform: PlatformAnthropic, allowed: []string{"unknown-*"}, wantEmpty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Group{ID: 10, Platform: tc.platform, ModelAllowlist: tc.groupAllowlist}
			ch := plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "claude-haiku-4-5-20251001", "claude-opus-4-8", "claude-sonnet-4-6")
			svc := newPlazaService([]Channel{ch}, []Group{g}, nil)
			svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
				10: {{ID: 1, Platform: PlatformAnthropic, AccountGroups: []AccountGroup{{GroupID: 10, AllowedModels: tc.allowed}}}},
			}}}
			out, err := svc.ListGroups(context.Background())
			require.NoError(t, err)
			if tc.wantEmpty {
				require.Empty(t, out)
				return
			}
			require.Len(t, out, 1)
			models := plazaModelsByName(out[0].Models)
			require.Contains(t, models, "claude-haiku-4-5-20251001")
			require.NotContains(t, models, "claude-opus-4-8")
			require.NotContains(t, models, "claude-sonnet-4-6")
			for _, model := range out[0].Models {
				require.Contains(t, model.Name, "claude-haiku-")
				require.Equal(t, PlatformAnthropic, model.Platform)
			}
		})
	}
}

func TestListPlazaGroups_AccountGroupLimitsPreserveOtherAccountsAndFilterUnroutableChannels(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformAnthropic, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"claude-*", "channel-only"}}}
	ch := plazaPricedChannel(1, "channel", []int64{10}, PlatformAnthropic, "channel-only", "claude-haiku-4-5-20251001", "claude-sonnet-4-6", "claude-opus-4-8")
	svc := newPlazaService([]Channel{ch}, []Group{g}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {
			{
				ID: 1, Platform: PlatformAnthropic,
				Credentials:   map[string]any{"model_mapping": map[string]any{"claude-haiku-4-5-20251001": "upstream", "claude-opus-4-8": "upstream"}},
				AccountGroups: []AccountGroup{{GroupID: 10, AllowedModels: []string{"claude-haiku-*"}}},
			},
			{
				ID: 2, Platform: PlatformAnthropic,
				Credentials:   map[string]any{"model_mapping": map[string]any{"claude-sonnet-4-6": "upstream"}},
				AccountGroups: []AccountGroup{{GroupID: 10, AllowedModels: []string{"claude-sonnet-*"}}},
			},
			{ID: 3, Platform: PlatformOpenAI}, // another platform cannot authorize Claude defaults
		},
	}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	models := plazaModelsByName(out[0].Models)
	require.Len(t, models, 2)
	require.Contains(t, models, "claude-haiku-4-5-20251001")
	require.Contains(t, models, "claude-sonnet-4-6")
	require.NotContains(t, models, "channel-only", "a price card does not bypass every account whitelist")
	require.NotContains(t, models, "claude-opus-4-8")
}

func TestPlazaChannelModelsRespectAccountWhitelistAndAliases(t *testing.T) {
	group := Group{ID: 10, Platform: PlatformOpenAI}
	channel := plazaPricedChannel(1, "channel", []int64{10}, PlatformOpenAI, "kept", "removed", "public-special", "public-alias", "priced-alias", "wildcard-allowed")
	channel.RestrictModels = true
	channel.BillingModelSource = BillingModelSourceRequested
	channel.ModelMapping = map[string]map[string]string{PlatformOpenAI: {
		"public-*": "kept", "public-special": "removed", "priced-alias": "upstream-only", "no-public-price": "kept",
	}}
	svc := newPlazaService([]Channel{channel}, []Group{group}, nil)
	repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformOpenAI, "kept", "upstream-only", "wildcard-*")},
	}}
	svc.gatewayService = &GatewayService{accountRepo: repo}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	var names []string
	for _, model := range out[0].Models {
		names = append(names, model.Name)
	}
	require.ElementsMatch(t, []string{"kept", "public-alias", "priced-alias", "wildcard-allowed"}, names)
	require.Equal(t, 3e-6, *plazaModelsByName(out[0].Models)["priced-alias"].Pricing.InputPrice)
	// A newer account policy must be visible even if a previous listing was cached.
	repo.byGroup[10] = nil
	out, err = svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Empty(t, out)
}

func TestPlazaDeepSeekStandalonePricesRequireAccountSupport(t *testing.T) {
	ch := plazaPricedChannel(1, "cn", []int64{10}, PlatformDeepseek, "deepseek-tools-search", "deepseek-files-storage", "deepseek-chat")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: PlatformDeepseek}}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {plazaMappedAccount(1, PlatformDeepseek, "deepseek-chat")},
	}}}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.Equal(t, "deepseek-chat", out[0].Models[0].Name)
}

func TestPlazaLoadsOneBatchAndExcludesHeldAccounts(t *testing.T) {
	groups := []Group{{ID: 10, Platform: PlatformOpenAI}, {ID: 20, Platform: PlatformOpenAI}}
	channels := []Channel{plazaPricedChannel(1, "channels", []int64{10, 20}, PlatformOpenAI, "kept")}
	repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {{ID: 1, Status: StatusActive, Schedulable: true, PerformancePaused: true, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"kept": "kept"}}}},
		20: {{ID: 2, Status: StatusActive, Schedulable: true, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"kept": "kept"}}}},
	}}
	svc := newPlazaService(channels, groups, nil)
	svc.gatewayService = &GatewayService{accountRepo: repo}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, int64(20), out[0].ID)
	require.Equal(t, int64(1), repo.listAllCalls.Load())
	require.Zero(t, repo.listByGroupCalls.Load(), "channel and account discovery must reuse the batch")
}

// The rate guard owns an additive hold, independently from manual scheduling.
// Both priced channel entries and the account catalog must respect that hold.
func TestPlazaCostGuardHoldAndManualPause(t *testing.T) {
	group := Group{ID: 10, Platform: PlatformOpenAI}
	channel := plazaPricedChannel(1, "fixture", []int64{10}, PlatformOpenAI, "kept")
	a := Account{ID: 1, Status: StatusActive, Schedulable: true, Platform: PlatformOpenAI,
		Credentials: map[string]any{"model_mapping": map[string]any{"kept": "kept"}},
		Extra:       map[string]any{UpstreamCostGuardStateExtraKey: map[string]any{"held": true}},
	}
	repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {a}}}
	svc := newPlazaService([]Channel{channel}, []Group{group}, nil)
	svc.gatewayService = &GatewayService{accountRepo: repo}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Empty(t, out, "a configured price cannot make a held account routable")
	a.Extra[UpstreamCostGuardStateExtraKey] = map[string]any{"held": false}
	repo.byGroup[10] = []Account{a}
	out, err = svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1, "releasing only the policy hold restores the eligible model")
	a.Schedulable = false
	repo.byGroup[10] = []Account{a}
	out, err = svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Empty(t, out, "clearing a policy hold must not override a manual pause")
}

func TestPlazaIntersectionResolvesConcreteNamesWithinAccountScope(t *testing.T) {
	group := Group{ID: 10, Platform: PlatformAnthropic}
	channel := plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic,
		"custom-*", "claude-opus-4.8", "outside", "claude-absent")
	limited := plazaMappedAccount(1, PlatformAnthropic, "custom-*")
	limited.AccountGroups = []AccountGroup{{GroupID: 10, AllowedModels: []string{"custom-ok"}}}
	svc := newPlazaService([]Channel{channel}, []Group{group}, nil)
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {limited, plazaMappedAccount(2, PlatformAnthropic, "claude-opus-4-8", "not-priced")},
	}}}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 2)
	require.Equal(t, "claude-opus-4-8", out[0].Models[0].Name)
	require.Equal(t, "custom-ok", out[0].Models[1].Name)
}

func TestPlazaRestrictionUsesChannelBillingSource(t *testing.T) {
	group := Group{ID: 10, Platform: PlatformOpenAI, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"public-name"}}}
	ch := plazaPricedChannel(1, "mapped", []int64{10}, PlatformOpenAI, "mapped-name")
	ch.RestrictModels = true
	ch.ModelMapping = map[string]map[string]string{PlatformOpenAI: {"public-name": "mapped-name"}}
	for _, source := range []string{BillingModelSourceRequested, BillingModelSourceChannelMapped, BillingModelSourceResponse, BillingModelSourceUpstream} {
		t.Run(source, func(t *testing.T) {
			ch.BillingModelSource = source
			svc := newPlazaService([]Channel{ch}, []Group{group}, nil)
			svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{
				10: {plazaMappedAccount(1, PlatformOpenAI, "mapped-name")},
			}}}
			out, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
			require.NoError(t, err)
			if source == BillingModelSourceRequested {
				require.Empty(t, out)
				return
			}
			require.Len(t, out, 1)
			requirePlazaTokenPrices(t, out[0].Models, map[string]float64{"public-name": 3e-6})
		})
	}
}

func TestPlazaUpstreamRestrictionFiltersAccountBeforeComparingRates(t *testing.T) {
	ch := plazaPricedChannel(1, "upstream", []int64{10}, PlatformAnthropic, "upstream-ok")
	ch.RestrictModels = true
	ch.BillingModelSource = BillingModelSourceUpstream
	group := Group{ID: 10, Platform: PlatformAnthropic}
	account := func(id int64, target string) Account {
		a := plazaMappedAccount(id, PlatformAnthropic, "public-name")
		a.Credentials["model_mapping"] = map[string]any{"public-name": target}
		return a
	}
	accounts := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		10: {account(1, "upstream-blocked"), account(2, "upstream-ok")},
	}}
	svc := newPlazaService([]Channel{ch}, []Group{group}, nil)
	svc.gatewayService = &GatewayService{accountRepo: accounts}
	out, err := svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Len(t, out, 1)
	requirePlazaTokenPrices(t, out[0].Models, map[string]float64{"public-name": 3e-6})
	accounts.byGroup[10] = accounts.byGroup[10][:1]
	out, err = svc.ListGroups(t.Context())
	require.NoError(t, err)
	require.Empty(t, out)
}

func TestPlazaUnrestrictedGroupCardCanNameWildcardAccountModel(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformAnthropic, ModelPricing: []ChannelModelPricing{{
		Models: []string{"private-model", "other-model"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6),
	}}}
	ch := plazaPricedChannel(1, "channel", []int64{10}, PlatformAnthropic, "unavailable")
	account := plazaMappedAccount(1, PlatformAnthropic, "private-*")
	account.Credentials["model_mapping"] = map[string]any{"private-*": "internal"}
	for _, restricted := range []bool{true, false} {
		ch.RestrictModels = restricted
		svc := newPlazaService([]Channel{ch}, []Group{g}, nil)
		svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {account}}}}
		out, err := svc.ListGroups(t.Context())
		require.NoError(t, err)
		if restricted {
			require.Empty(t, out)
		} else {
			require.Len(t, out, 1)
			requirePlazaTokenPrices(t, out[0].Models, map[string]float64{"private-model": 1e-6})
		}
	}
}

func TestPlazaOpenAIUnknownUpstreamCanUsePublicChannelPrice(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformOpenAI}
	ch := plazaPricedChannel(1, "channel", []int64{10}, PlatformOpenAI, "public-demo")
	a := plazaMappedAccount(1, PlatformOpenAI, "public-demo")
	a.Credentials["model_mapping"] = map[string]any{"public-demo": "internal-unpriced"}
	for _, restricted := range []bool{true, false} {
		ch.RestrictModels = restricted
		svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: PlatformOpenAI}, nil)
		svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {a}}}}
		out, err := svc.ListGroups(t.Context())
		require.NoError(t, err)
		require.Len(t, out, 1)
		requirePlazaTokenPrices(t, out[0].Models, map[string]float64{"public-demo": 3e-6})
	}
}
