//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestBuildPublicTransitGroups_FiltersExclusiveGroupsAndExportsPricing(t *testing.T) {
	configuredGroups := []Group{
		{
			ID:               10,
			Name:             "public-pro",
			Platform:         "anthropic",
			SubscriptionType: "standard",
			RateMultiplier:   1.25,
			Status:           StatusActive,
		},
		{
			ID:             11,
			Name:           "private-vip",
			Platform:       "anthropic",
			RateMultiplier: 0.8,
			Status:         StatusActive,
			IsExclusive:    true,
		},
	}
	channels := []AvailableChannel{{
		ID:     1,
		Name:   "primary",
		Status: StatusActive,
		Groups: []AvailableGroupRef{
			{
				ID:               10,
				Name:             "public-pro",
				Platform:         "anthropic",
				SubscriptionType: "standard",
				RateMultiplier:   1.25,
			},
			{
				ID:             11,
				Name:           "private-vip",
				Platform:       "anthropic",
				RateMultiplier: 0.8,
				IsExclusive:    true,
			},
		},
		SupportedModels: []SupportedModel{{
			Name:          "claude-sonnet-4",
			Platform:      "anthropic",
			PricingSource: ModelPriceSourceCustom,
			CatalogSource: ModelCatalogSourceChannel,
			Pricing: &ChannelModelPricing{
				Platform:        "anthropic",
				Models:          []string{"claude-sonnet-4"},
				BillingMode:     BillingModeToken,
				InputPrice:      testPtrFloat64(3e-6),
				OutputPrice:     testPtrFloat64(1.5e-5),
				CacheWritePrice: testPtrFloat64(3.75e-6),
				CacheReadPrice:  testPtrFloat64(3e-7),
			},
		}},
	}}

	cacheUsage := map[int64]PublicTransitCacheUsage{
		10: publicCacheUsageFromSummary(usagestats.GroupCacheUsageSummary{
			GroupID: 10,
			Last24h: usagestats.GroupCacheUsageWindow{
				InputTokens:         100,
				CacheCreationTokens: 20,
				CacheReadTokens:     30,
				CacheHitRate:        20,
			},
			Last7d: usagestats.GroupCacheUsageWindow{
				InputTokens:         400,
				CacheCreationTokens: 80,
				CacheReadTokens:     120,
				CacheHitRate:        20,
			},
			Total: usagestats.GroupCacheUsageWindow{
				InputTokens:         900,
				CacheCreationTokens: 100,
				CacheReadTokens:     1000,
				CacheHitRate:        50,
			},
		}),
	}
	groups := buildPublicTransitGroups(configuredGroups, channels, cacheUsage, nil)

	require.Len(t, groups, 1)
	require.Equal(t, "public-pro", groups[0].Name)
	require.False(t, groups[0].IsExclusive)
	require.InDelta(t, 1.25, groups[0].RateMultiplier, 1e-12)
	require.Equal(t, int64(30), groups[0].CacheUsage.Last24h.CacheReadTokens)
	require.InDelta(t, 20, groups[0].CacheUsage.Last24h.CacheHitRate, 1e-12)
	require.Equal(t, int64(120), groups[0].CacheUsage.Last7d.CacheReadTokens)
	require.InDelta(t, 50, groups[0].CacheUsage.Total.CacheHitRate, 1e-12)
	require.Len(t, groups[0].Models, 1)

	model := groups[0].Models[0]
	require.Equal(t, "claude-sonnet-4", model.StandardModel)
	require.Equal(t, "anthropic", model.Platform)
	require.Equal(t, string(BillingModeToken), model.BillingMode)
	require.Equal(t, ModelPriceSourceCustom, model.PriceSource)
	require.Equal(t, ModelCatalogSourceChannel, model.CatalogSource)
	require.NotNil(t, model.Price)
	require.InDelta(t, 3e-6, *model.Price.InputUSDPerToken, 1e-12)
	require.InDelta(t, 1.5e-5, *model.Price.OutputUSDPerToken, 1e-12)
	require.True(t, hasCachePricing(groups))
}

func TestBuildPublicTransitGroups_ExportsConfiguredGroupsWithoutAvailableChannels(t *testing.T) {
	configuredGroups := []Group{
		{
			ID:               1,
			Name:             "gpt pro号池",
			Platform:         "openai",
			SubscriptionType: "standard",
			RateMultiplier:   0.2,
			Status:           StatusActive,
		},
		{
			ID:             2,
			Name:           "disabled",
			Platform:       "openai",
			RateMultiplier: 9,
			Status:         StatusDisabled,
		},
		{
			ID:             3,
			Name:           "exclusive",
			Platform:       "openai",
			RateMultiplier: 0.1,
			Status:         StatusActive,
			IsExclusive:    true,
		},
	}

	groups := buildPublicTransitGroups(configuredGroups, nil, nil, nil)

	require.Len(t, groups, 1)
	require.Equal(t, "gpt pro号池", groups[0].Name)
	require.Equal(t, "openai", groups[0].Platform)
	require.InDelta(t, 0.2, groups[0].RateMultiplier, 1e-12)
	require.Equal(t, "last_24h", groups[0].CacheUsage.Last24h.Period)
	require.Zero(t, groups[0].CacheUsage.Last24h.CacheHitRate)
	require.Empty(t, groups[0].Models)
}

func TestBuildPublicTransitGroups_ExportsEnabledGroupModelsList(t *testing.T) {
	groups := buildPublicTransitGroups([]Group{{
		ID:             1,
		Name:           "gpt free号池",
		Platform:       "openai",
		RateMultiplier: 0.1,
		Status:         StatusActive,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models:  []string{"gpt-5.5", "gpt-image-2"},
		},
	}}, nil, nil, nil)

	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 2)
	require.Equal(t, "gpt-5.5", groups[0].Models[0].StandardModel)
	require.Equal(t, ModelCatalogSourceGroupModelsList, groups[0].Models[0].CatalogSource)
	require.Equal(t, ModelPriceSourceUnknown, groups[0].Models[0].PriceSource)
}

func TestToPublicTransitModel_NormalizesImageModeToPerRequest(t *testing.T) {
	price := 0.134
	group := Group{
		Platform:     "openai",
		ImagePrice1K: &price,
		ImagePrice2K: testPtrFloat64(0.201),
		ImagePrice4K: testPtrFloat64(0.268),
	}
	model := toPublicTransitModel(SupportedModel{
		Name:          "gpt-image-2",
		Platform:      "openai",
		PricingSource: ModelPriceSourceCustom,
		CatalogSource: ModelCatalogSourceChannel,
		Pricing: &ChannelModelPricing{
			BillingMode:     BillingModeImage,
			PerRequestPrice: &price,
		},
	}, group)

	require.Equal(t, string(BillingModePerRequest), model.BillingMode)
	require.NotNil(t, model.Price)
	require.Equal(t, &price, model.Price.PerRequestUSD)
	require.InDelta(t, 0.134, *model.Price.ImageSizePrices["1k"], 1e-12)
	require.InDelta(t, 0.201, *model.Price.ImageSizePrices["2k"], 1e-12)
	require.InDelta(t, 0.268, *model.Price.ImageSizePrices["4k"], 1e-12)
}

func TestBuildPublicTransitPassiveDisclosureAggregatesModelsAndGroups(t *testing.T) {
	now := time.Now().UTC()
	bucketA := now.Add(-time.Hour).Truncate(time.Hour)
	bucketB := now.Truncate(time.Hour)
	rows := []PublicTransitPassiveAggregate{
		{BucketStart: &bucketA, Platform: "openai", GroupName: "gpt", Model: "gpt-5", RequestCount: 3, SuccessCount: 2, ErrorCount: 1, TotalLatencyMs: 300, LatencySamples: 2, TotalTTFTMs: 80, TTFTSamples: 2, InputTokens: 100, CacheRead: 50, LastRequestAt: &now},
		{BucketStart: &bucketB, Platform: "openai", GroupName: "gpt", Model: "gpt-5", RequestCount: 2, SuccessCount: 2, TotalLatencyMs: 100, LatencySamples: 2, TotalTTFTMs: 20, TTFTSamples: 1, InputTokens: 50, CacheCreate: 25, CacheRead: 25, LastRequestAt: &now},
	}
	out := buildPublicTransitPassiveDisclosure(rows, PublicTransitPassiveWindow{Period: "last_24h", BucketSeconds: 3600})
	require.Len(t, out.Models, 1)
	require.Equal(t, "gpt", out.Models[0].GroupName)
	require.Equal(t, int64(5), out.Models[0].RequestCount)
	require.InDelta(t, 0.8, out.Models[0].SuccessRate, 1e-12)
	require.Equal(t, 100, *out.Models[0].AvgLatencyMs)
	require.Equal(t, int64(5), out.Window.RequestCount)
	require.Equal(t, 100, *out.Window.AvgLatencyMs)
	require.Len(t, out.Groups, 1)
	require.Equal(t, "gpt", out.Groups[0].Name)
	require.Len(t, out.Groups[0].Buckets, 2)
	require.Equal(t, bucketA.Format(time.RFC3339), out.Groups[0].Buckets[0].Start)
	require.InDelta(t, 50.0/150.0, out.Groups[0].Buckets[0].CacheHitRate, 1e-12)
}

type transitSettingsRepo struct {
	SettingRepository
	v   map[string]string
	err error
}

func (r *transitSettingsRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return r.v, r.err
}

func TestPublicTransitSettingsAndDiscovery(t *testing.T) {
	ctx := context.Background()
	r := &transitSettingsRepo{v: map[string]string{}}
	settings := &SettingService{settingRepo: r}
	s := &PublicTransitService{settingService: settings}
	for _, value := range []string{"", "garbage", "false"} {
		r.v[SettingKeyPublicTransitEnabled] = value
		r.v[SettingKeyPublicTransitPageEnabled] = "true"
		require.False(t, s.Enabled(ctx))
		require.False(t, s.PageEnabled(ctx))
		_, err := s.SnapshotAuto(ctx, "", "")
		require.Error(t, err)
	}
	r.v[SettingKeyPublicTransitEnabled] = "true"
	delete(r.v, SettingKeyPublicTransitPageEnabled)
	require.True(t, s.Enabled(ctx))
	require.False(t, s.PageEnabled(ctx))
	r.v[SettingKeyPublicTransitPageEnabled] = "true"
	for _, mode := range []string{ChannelMonitorModeV1, ChannelMonitorModeV2, ChannelMonitorModeV3} {
		r.v[SettingKeyChannelMonitorMode] = mode
		d, err := s.Discovery(ctx, "https://site.example")
		require.NoError(t, err)
		require.Equal(t, mode, d.MonitoringMode)
		require.Equal(t, "https://site.example/public/transit", d.HomepageURL)
		require.Equal(t, "https://site.example/api/public/transit/snapshot", d.SnapshotURL)
		if mode == ChannelMonitorModeV1 {
			require.Equal(t, []string{"active_monitoring"}, d.Capabilities)
		} else {
			require.Equal(t, []string{"passive_monitoring"}, d.Capabilities)
		}
	}
	r.v[SettingKeyChannelMonitorEnabled] = "false"
	d, err := s.Discovery(ctx, "")
	require.NoError(t, err)
	require.Empty(t, d.Capabilities)
	require.False(t, s.Enabled(WithSubsiteTenant(ctx, &Subsite{ID: 1})))
	r.err = errors.New("settings unavailable")
	require.False(t, s.Enabled(ctx))
	require.False(t, s.PageEnabled(ctx))
}

func TestPublicTransitAllowlistAndNoRequestStrings(t *testing.T) {
	g := Group{ID: 42, Name: "public", Platform: "openai", Status: StatusActive, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"model-a", "other-*"}}}
	stale := AvailableGroupRef{ID: 43, Name: "private", Platform: g.Platform}
	ch := AvailableChannel{Status: StatusActive, Groups: []AvailableGroupRef{stale, {ID: g.ID, Name: g.Name, Platform: g.Platform}}, SupportedModels: []SupportedModel{{Name: "blocked", Platform: g.Platform}, {Name: "model-a", Platform: g.Platform}}}
	groups := buildPublicTransitGroups([]Group{g, {ID: 44, Name: "private@example.invalid", Status: StatusActive, Platform: g.Platform}}, []AvailableChannel{ch}, nil, nil)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	when := time.Now()
	rows := publicTransitCatalogRows([]PublicTransitPassiveAggregate{
		{GroupID: &g.ID, Platform: g.Platform, Model: "model-a", GroupName: "private", LastRequestAt: &when, RequestCount: 4},
		{GroupID: &g.ID, Platform: g.Platform, Model: "client-value", RequestCount: 1},
		{GroupID: &stale.ID, Platform: g.Platform, Model: "model-a", RequestCount: 1},
		{Platform: g.Platform, Model: "model-a", RequestCount: 1},
	}, groups)
	require.Len(t, rows, 1)
	require.Nil(t, rows[0].LastRequestAt)
	passive := buildPublicTransitPassiveDisclosure(rows, PublicTransitPassiveWindow{})
	require.Equal(t, int64(4), passive.Window.RequestCount)
	row := ChannelMonitorV2MatrixRow{GroupID: &g.ID, GroupName: g.Name, Platform: g.Platform, Model: "client-value", Candy: &ChannelMonitorV2CandyHistory{}}
	matrix := &ChannelMonitorV2Matrix{Items: []ChannelMonitorV2MatrixRow{row}}
	augmentPublicTransitPassiveDisclosure(&passive, &ChannelMonitorV2Snapshot{}, matrix, nil)
	require.Len(t, passive.Matrix.Items, 1)
	require.NotNil(t, matrix.Items[0].GroupID)
	j, err := json.Marshal(PublicTransitSnapshotV2{Groups: groups, Passive: passive})
	require.NoError(t, err)
	for _, v := range []string{"client-value", "private", "group_id", "channel_id", "account_id", "candy", "sample_buckets", "last_request_at", "user_id", "blocked"} {
		require.NotContains(t, string(j), v)
	}
}
