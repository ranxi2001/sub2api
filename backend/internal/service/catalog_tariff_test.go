package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func catalogUSD(n float64) *float64 { return &n }
func testCatalogEdit(tariff *CatalogTariff) CatalogEdit {
	return CatalogEdit{Model: "sample-chat", Provider: "example", Input: catalogUSD(1), Output: catalogUSD(2), Read: catalogUSD(0.1), Write: catalogUSD(3), Tariff: tariff}
}
func catalogBilling(t *testing.T, edit CatalogEdit) (*PricingService, *BillingService) {
	t.Helper()
	card, err := manualCatalogCard(catalogCard{}, edit)
	require.NoError(t, err)
	raw, err := json.Marshal(catalogCards{edit.Model: card})
	require.NoError(t, err)
	var persisted catalogCards
	require.NoError(t, json.Unmarshal(raw, &persisted))
	svc := NewPricingService(nil, nil)
	svc.installPriceCatalog(&catalogState{Revision: 1, Active: catalogLayers{Base: catalogCards{}}, Manual: persisted})
	return svc, NewBillingService(nil, svc)
}

func TestCatalogTariffBreakdownQuoteMatchesRuntime(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "token",
		ImageInput: catalogUSD(7), ImageCached: catalogUSD(0), ImageOutput: catalogUSD(8),
		AudioInput: catalogUSD(9), AudioCached: catalogUSD(2), AudioOutput: catalogUSD(10),
		Write5m: catalogUSD(0), Write1h: catalogUSD(4), Write30m: catalogUSD(5), Write12h: catalogUSD(6), Storage: catalogUSD(0.25)})
	_, s := catalogBilling(t, edit)
	quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{
		"p": 70, "c": 15, "img": 20, "ic": 10, "io": 5, "ai": 10, "ac": 20, "ao": 10, "cr": 10,
		"cc": 10, "cc5m": 1, "cc1h": 2, "cc30m": 3, "cc12h": 4}})
	require.NoError(t, err)
	usages := UsageTokens{InputTokens: 100, OutputTokens: 30, CacheReadTokens: 40, ImageInputTokens: 20, ImageCacheReadTokens: 10, ImageOutputTokens: 5, AudioInputTokens: 10, AudioCacheReadTokens: 20, AudioOutputTokens: 10, CacheCreationTokens: 20, CacheCreation5mTokens: 1, CacheCreation1hTokens: 2, CacheCreation30mTokens: 3, CacheCreation12hTokens: 4}
	want := (70 + 30 + 140 + 40 + 90 + 40 + 100 + 1 + 30 + 8 + 15 + 24) / 1e6
	require.InDelta(t, want, quote.Amount, 1e-12)
	require.InDelta(t, want, quote.Base, 1e-12)
	for _, r := range []*ModelPricingResolver{nil, NewModelPricingResolver(nil, s)} {
		bd, err := s.CalculateCostUnified(CostInput{Ctx: context.Background(), Model: edit.Model, Tokens: usages, RateMultiplier: 2, Resolver: r})
		require.NoError(t, err)
		require.InDelta(t, want*2, bd.ActualCost, 1e-12)
		require.InDelta(t, 77e-6, bd.CacheCreationCost, 1e-12)
		require.InDelta(t, 41e-6, bd.CacheReadCost, 1e-12)
	}
	bd, err := s.CalculateCost(edit.Model, usages, 1)
	require.NoError(t, err)
	require.InDelta(t, want, bd.TotalCost, 1e-12)
	require.InDelta(t, 0.25e-6, s.CacheStoragePricePerTokenHour(edit.Model), 1e-12)
}

func TestCatalogTariffQuoteAndPeakTime(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "Asia/Shanghai", Expression: "choose(weekday >= 1 && weekday <= 5 && (hour < 8 || hour >= 23), base * 0.5, max(0.1, base))"})
	edit.Model = "deepseek-v4-pro"
	_, s := catalogBilling(t, edit)
	r := NewModelPricingResolver(nil, s)
	for _, tt := range []struct {
		at     string
		amount float64
	}{
		{"2026-01-04T23:59:00Z", 0.5}, // Monday 07:59 in Shanghai
		{"2026-01-05T00:00:00Z", 1},
		{"2026-01-10T15:15:00Z", 1},
	} {
		at, err := time.Parse(time.RFC3339, tt.at)
		require.NoError(t, err)
		quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 1e6}, At: at})
		require.NoError(t, err)
		require.Equal(t, tt.amount, quote.Amount)
		result, err := s.CalculateCostUnified(CostInput{Model: edit.Model, Resolver: r, PricingAt: at, RateMultiplier: 2, Tokens: UsageTokens{InputTokens: 1e6}})
		require.NoError(t, err)
		require.Equal(t, 2*tt.amount, result.ActualCost)
	}
}

func TestCatalogTariffTimePricingIsGenericAcrossModes(t *testing.T) {
	timePricing := &ChannelTimePricing{
		Timezone:     "UTC",
		WeekdaysOnly: true,
		Periods:      []ChannelTimePricingPeriod{{StartTime: "01:00", EndTime: "04:00", Multiplier: 2}},
	}
	peak := time.Date(2026, time.January, 5, 2, 0, 0, 0, time.UTC)
	offPeak := time.Date(2026, time.January, 5, 5, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name   string
		tariff *CatalogTariff
		usage  map[string]int64
		want   float64
	}{
		{name: "token", tariff: &CatalogTariff{Mode: "token", TimePricing: timePricing}, usage: map[string]int64{"p": 1_000_000}, want: 1},
		{name: "per request", tariff: &CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(1), TimePricing: timePricing}, usage: map[string]int64{"requests": 1}, want: 1},
		{name: "expression", tariff: &CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "base", TimePricing: timePricing}, usage: map[string]int64{"p": 1_000_000}, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edit := testCatalogEdit(tc.tariff)
			peakQuote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: tc.usage, At: peak})
			require.NoError(t, err)
			offPeakQuote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: tc.usage, At: offPeak})
			require.NoError(t, err)
			require.InDelta(t, tc.want*2, peakQuote.Amount, 1e-12)
			require.InDelta(t, tc.want, offPeakQuote.Amount, 1e-12)

			_, billing := catalogBilling(t, edit)
			resolver := NewModelPricingResolver(nil, billing)
			baseInput := CostInput{Model: edit.Model, Resolver: resolver, RequestCount: 1, Tokens: UsageTokens{InputTokens: 1_000_000}}
			peakInput := baseInput
			peakInput.PricingAt = peak
			peakCost, err := billing.CalculateCostUnified(peakInput)
			require.NoError(t, err)
			offPeakInput := baseInput
			offPeakInput.PricingAt = offPeak
			offPeakCost, err := billing.CalculateCostUnified(offPeakInput)
			require.NoError(t, err)
			require.InDelta(t, peakCost.TotalCost, offPeakCost.TotalCost*2, 1e-12)
		})
	}

	// A weekend stays at the base price when the same schedule is restricted to
	// weekdays, matching the channel pricing semantics.
	weekend := time.Date(2026, time.January, 10, 2, 0, 0, 0, time.UTC)
	quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: testCatalogEdit(&CatalogTariff{
		Mode: "per_request", PerRequest: catalogUSD(1), TimePricing: timePricing,
	}), Usage: map[string]int64{"requests": 1}, At: weekend})
	require.NoError(t, err)
	require.Equal(t, 1.0, quote.Amount)
}

func TestCatalogTariffTimePricingAppearsInPlaza(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{
		Mode:        "per_request",
		PerRequest:  catalogUSD(2),
		TimePricing: &ChannelTimePricing{Timezone: "UTC", Periods: []ChannelTimePricingPeriod{{StartTime: "01:00", EndTime: "03:00", Multiplier: 0.5}}},
	})
	prices, billing := catalogBilling(t, edit)
	plaza := NewModelPlazaService(nil, nil, prices, billing, NewModelPricingResolver(nil, billing), nil)
	group := &Group{ID: 27, Platform: PlatformOpenAI}
	key := plazaModelKey{platform: group.Platform, name: edit.Model}
	model, ok := plaza.plazaQuote(context.Background(), group, nil, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.NotNil(t, model.TimePricing)
	require.Equal(t, "UTC", model.TimePricing.Timezone)
	require.Equal(t, 0.5, model.TimePricing.Periods[0].Multiplier)
}

func TestCatalogTariffFixedAndOverrides(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(2.5)})
	edit.Input, edit.Output = catalogUSD(0), catalogUSD(0)
	_, s := catalogBilling(t, edit)
	require.True(t, s.HasIdentifiedPositiveTokenPricing(edit.Model))
	r := NewModelPricingResolver(nil, s)
	input := CostInput{Ctx: context.Background(), Model: edit.Model, Resolver: r, RateMultiplier: 0.25, RequestCount: 3, Tokens: UsageTokens{InputTokens: 1e6}}
	bd, err := s.CalculateCostUnified(input)
	require.NoError(t, err)
	require.Equal(t, "per_request", bd.BillingMode)
	require.Equal(t, 7.5, bd.TotalCost)
	require.Equal(t, 1.875, bd.ActualCost)
	input.Group = &Group{ModelPricing: []ChannelModelPricing{{Models: []string{edit.Model}, InputPrice: catalogUSD(4e-6)}}}
	bd, err = s.CalculateCostUnified(input)
	require.NoError(t, err)
	require.Equal(t, "token", bd.BillingMode)
	require.Equal(t, 1.0, bd.ActualCost)
	input.Group = nil
	input.Resolved = r.resolveConfiguredPricing(&ChannelModelPricing{InputPrice: catalogUSD(5e-6)}, edit.Model, PricingSourceChannel)
	bd, err = s.CalculateCostUnified(input)
	require.NoError(t, err)
	require.Equal(t, 5.0, bd.TotalCost)
	quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit})
	require.NoError(t, err)
	require.Equal(t, 2.5, quote.Amount)
}

func TestCatalogExpressionRestricted(t *testing.T) {
	for _, expression := range []string{"", "unknown", "true", "p[1]", "os.Exit(0)", "float64(0)", "1/0", "base/p", "1/1e-30", "//x\n1", "p<<1", "choose(hour>8, base, leak)", "base;0", "len(\"test\")", "\"text\"", "base*\"2\"", "param(p)", "header(\"Authorization\")", "label(\"\", base)", "time_between(\"25:00\", \"08:00\")", "1e999", strings.Repeat("(1+", 70) + "1" + strings.Repeat(")", 70), strings.Repeat("1+", 1100) + "1", strings.Repeat(" ", 9000) + "1"} {
		_, err := compileCatalogExpression(expression)
		require.Error(t, err, expression)
	}
	for _, v := range []float64{-1, math.NaN(), math.Inf(1), 1e18} {
		_, err := manualCatalogCard(catalogCard{}, testCatalogEdit(&CatalogTariff{Mode: "token", ImageInput: &v}))
		require.Error(t, err)
	}
	for _, tariff := range []*CatalogTariff{{Mode: "script"}, {Mode: "token", Expression: "base"}, {Mode: "per_request"}, {Mode: "expression", Expression: "base", Timezone: "bad/zone"}, {Mode: "expression", Expression: "base", Timezone: "Local"}} {
		_, err := manualCatalogCard(catalogCard{}, testCatalogEdit(tariff))
		require.Error(t, err)
	}
	for _, q := range []map[string]int64{{"unknown": 0}, {"p": -1}, {"p": 1e13}} {
		_, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: testCatalogEdit(nil), Usage: q})
		require.Error(t, err)
	}
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "choose(p>2,-1,base)"})
	_, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 3}})
	require.Error(t, err)
	_, billing := catalogBilling(t, edit)
	// The upstream was used, so an invalid amount falls back to the base prices.
	bd, err := billing.CalculateCost(edit.Model, UsageTokens{InputTokens: 3}, 2)
	require.NoError(t, err)
	require.InDelta(t, 3e-6, bd.TotalCost, 1e-15)
	require.InDelta(t, 6e-6, bd.ActualCost, 1e-15)
}

func TestCatalogExpressionRequiresUsableFallbackOnEvaluationError(t *testing.T) {
	overflow := "p" + strings.Repeat("*1e12", 26)
	for _, tc := range []struct{ name, invalid string }{
		{"negative", "-1"},
		{"excessive", "1e10"},
		{"infinite", overflow},
		{"not a number", overflow + "+1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC",
				Expression: "choose(p>2," + tc.invalid + ",p-1)"})
			edit.Input, edit.Output, edit.Read, edit.Write = catalogUSD(0), catalogUSD(0), catalogUSD(0), catalogUSD(0)
			_, billing := catalogBilling(t, edit)
			_, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 3}})
			require.Error(t, err)
			for _, resolver := range []*ModelPricingResolver{nil, NewModelPricingResolver(nil, billing)} {
				in := CostInput{Ctx: t.Context(), Model: edit.Model, Resolver: resolver, RateMultiplier: 2}
				for _, tokens := range []int{1, 2} {
					in.Tokens.InputTokens = tokens
					cost, err := billing.CalculateCostUnified(in)
					require.NoError(t, err)
					require.Equal(t, float64((tokens-1)*2), cost.ActualCost, "an explicit zero is a valid price")
				}
				in.Tokens.InputTokens = 3
				cost, err := billing.CalculateCostUnified(in)
				require.ErrorIs(t, err, errUnbillableCatalogTariff)
				require.Nil(t, cost)
			}
		})
	}
}

func TestCatalogTariffMediaClampAndFallback(t *testing.T) {
	v := catalogUsage(UsageTokens{InputTokens: 8, ImageInputTokens: 5, AudioInputTokens: 8, CacheReadTokens: 10, AudioCacheReadTokens: 20, CacheCreationTokens: 7, CacheCreation1hTokens: 4, CacheCreation12hTokens: 8}, 0)
	require.Equal(t, 0.0, v["p"])
	require.Equal(t, 3.0, v["ai"])
	require.Equal(t, 10.0, v["ac"])
	require.Equal(t, 3.0, v["cc12h"])
	require.Equal(t, 0.0, v["cc"])
	v = catalogUsage(UsageTokens{CacheCreation5mTokens: 6, CacheCreation1hTokens: 12}, 1)
	require.Equal(t, 6.0, v["cc5m"])
	require.Equal(t, 12.0, v["cc1h"])
	edit := testCatalogEdit(&CatalogTariff{Mode: "token"})
	_, s := catalogBilling(t, edit)
	bd, err := s.CalculateCost(edit.Model, UsageTokens{InputTokens: 100, AudioInputTokens: 90, OutputTokens: 50, ImageOutputTokens: 25, CacheCreationTokens: 30, CacheCreation1hTokens: 3, CacheReadTokens: 10, AudioCacheReadTokens: 1}, 1)
	require.NoError(t, err)
	require.InDelta(t, 291e-6, bd.ActualCost, 1e-12)
}

func TestCatalogProfileAndPlazaVisibility(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(1.25)})
	edit.Profile = &CatalogProfile{DisplayName: " Test ", Icon: "AA", Tags: []string{"Fast", "Fast"}, Status: "preview", Description: "info", Endpoints: []string{"/v1/responses"}}
	svc, billing := catalogBilling(t, edit)
	entry := svc.GetIdentifiedModelPricing(edit.Model)
	require.Equal(t, "Test", entry.operatorProfile.DisplayName)
	require.Len(t, entry.operatorProfile.Tags, 1)
	require.Equal(t, edit.Tariff, snapshotCard(entry).Tariff)
	p := NewModelPlazaService(nil, nil, svc, billing, nil, nil)
	g := &Group{ID: 5, Platform: PlatformOpenAI}
	accounts := []Account{{
		ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{edit.Model: edit.Model}},
	}}
	list := p.pricedGroupModels(context.Background(), g, nil, accounts, nil, plazaDefaultPrices{})
	require.Len(t, list, 1)
	require.Equal(t, edit.Profile, list[0].Profile)
	require.Equal(t, "example", list[0].Provider)
	require.Equal(t, "per_request", list[0].TariffMode)
	require.Equal(t, 1.25, *list[0].Pricing.PerRequestPrice)
	entry.operatorProfile.Status = "hidden"
	require.Empty(t, p.pricedGroupModels(context.Background(), g, nil, accounts, nil, plazaDefaultPrices{}))
	for _, profile := range []*CatalogProfile{{Icon: "https://example.invalid/logo"}, {Icon: "<svg>"}, {Status: "admin"}, {Tags: []string{"a\nb"}}} {
		require.Error(t, normalizeCatalogProfile(profile))
	}
}

// Run only against an empty disposable database with migration 434.
func TestCatalogTariffPostgres(t *testing.T) {
	dsn := os.Getenv("SUB2API_CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx := context.Background()
	var empty bool
	require.NoError(t, db.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT FROM pg_tables WHERE schemaname='public')").Scan(&empty))
	require.True(t, empty, "refusing to use a non-empty database")
	ddl, err := os.ReadFile("../../migrations/434_global_price_catalog.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	start := func() *PricingService {
		s := NewPricingService(&config.Config{}, nil)
		s.catalog.db = db
		return s
	}
	svc := start()
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "base*2"})
	edit.Profile = &CatalogProfile{Status: "preview", DisplayName: "Example"}
	require.NoError(t, svc.EditPriceCatalog(ctx, 1, edit, NewBillingService(nil, svc)))
	require.Error(t, svc.EditPriceCatalog(ctx, 1, edit, NewBillingService(nil, svc)))
	other := start()
	require.NoError(t, other.refreshPriceCatalog(ctx))
	after := other.GetIdentifiedModelPricing(edit.Model)
	require.NotNil(t, after)
	require.Equal(t, edit.Profile.DisplayName, after.operatorProfile.DisplayName)
	bill := NewBillingService(nil, other)
	bd, err := bill.CalculateCost(edit.Model, UsageTokens{InputTokens: 1e6}, 1)
	require.NoError(t, err)
	require.Equal(t, 2.0, bd.ActualCost)
	edit.Revision, edit.Profile, edit.Tariff = 1, nil, nil
	require.NoError(t, other.EditPriceCatalog(ctx, 1, edit, bill))
	require.NotNil(t, other.GetIdentifiedModelPricing(edit.Model).operatorRule)
	edit.ClearProfile, edit.ClearTariff, edit.Revision = true, true, 2
	require.NoError(t, other.EditPriceCatalog(ctx, 1, edit, bill))
	require.Nil(t, other.GetIdentifiedModelPricing(edit.Model).operatorRule)
	require.Nil(t, other.GetIdentifiedModelPricing(edit.Model).operatorProfile)
	var audits int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM global_price_catalog_audit").Scan(&audits))
	require.Equal(t, 3, audits)

	// Editing only presentation must not create a manual price or block an
	// independently approved sync. Exercise persistence and a fresh gateway.
	state, err := other.editableCatalog(ctx, 3)
	require.NoError(t, err)
	state.Active.Synced = catalogCards{"synced-only": {Source: "synced", ImageOnly: true}}
	require.NoError(t, other.savePriceCatalog(ctx, state, 1, "edit", nil))
	profile := &CatalogProfile{DisplayName: "Images", Provider: "Operator", Tags: []string{"vision"}}
	displayEdit := CatalogEdit{Model: "synced-only", Revision: 4, ProfileOnly: true, Profile: profile}
	reject := displayEdit
	reject.Input = catalogUSD(1)
	require.Error(t, other.EditPriceCatalog(ctx, 1, reject, bill))
	require.NoError(t, other.EditPriceCatalog(ctx, 1, displayEdit, bill))
	state, err = other.readPriceCatalog(ctx)
	require.NoError(t, err)
	require.NotContains(t, state.Manual, displayEdit.Model)
	require.True(t, state.Active.Synced[displayEdit.Model].ImageOnly)
	require.Nil(t, state.Active.Synced[displayEdit.Model].Profile)
	next := catalogCard{Source: "synced"}
	next.InputCostPerToken = 7e-6
	state.Pending = catalogCards{displayEdit.Model: next}
	state.PendingHash = "checked"
	require.NoError(t, other.savePriceCatalog(ctx, state, 1, "check", nil))
	require.NoError(t, other.ApplyPriceCatalog(ctx, 6, 1, "checked", map[string]string{displayEdit.Model: "primary"}))
	fresh := start()
	require.NoError(t, fresh.refreshPriceCatalog(ctx))
	display, provider := fresh.catalogProfile("SYNCED-ONLY")
	require.Equal(t, "Images", display.DisplayName)
	require.Equal(t, "Operator", provider)
	require.Equal(t, 7e-6, fresh.GetIdentifiedModelPricing(displayEdit.Model).InputCostPerToken)
	alias, provider := fresh.catalogProfile("internal/synced-only")
	require.Nil(t, alias)
	require.Empty(t, provider)
	displayEdit.Profile, displayEdit.ClearProfile, displayEdit.Revision = nil, true, 7
	require.NoError(t, fresh.EditPriceCatalog(ctx, 1, displayEdit, bill))
	display, _ = fresh.catalogProfile(displayEdit.Model)
	require.Nil(t, display)
	require.Equal(t, 7e-6, fresh.GetIdentifiedModelPricing(displayEdit.Model).InputCostPerToken)
}

func TestCatalogPlazaExplicitDurationsAndMedia(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "token", Write5m: catalogUSD(0), Write30m: catalogUSD(4), Write12h: catalogUSD(7), ImageCached: catalogUSD(9), AudioInput: catalogUSD(2), AudioCached: catalogUSD(0), AudioOutput: catalogUSD(3), Storage: catalogUSD(0.5)})
	svc, b := catalogBilling(t, edit)
	plaza := NewModelPlazaService(nil, nil, svc, b, NewModelPricingResolver(nil, b), nil)
	group := Group{ID: 9, Platform: PlatformOpenAI}
	key := plazaModelKey{platform: group.Platform, name: edit.Model}
	m, ok := plaza.plazaQuote(context.Background(), &group, nil, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.NotNil(t, m.TokenRates)
	require.Equal(t, 3e-6, *m.Pricing.CacheWritePrice)
	require.Zero(t, *m.TokenRates.Write5m)
	require.Equal(t, 4e-6, *m.TokenRates.Write30m)
	require.Nil(t, m.TokenRates.Write1h)
	require.Equal(t, 7e-6, *m.TokenRates.Write12h)
	require.Zero(t, *m.TokenRates.AudioCached)
	require.Equal(t, 9e-6, *m.TokenRates.ImageCached)
	require.Equal(t, 0.5e-6, *m.TokenRates.Storage)
	groups := []PlazaGroup{{ID: group.ID, Models: []PlazaModel{m}}}
	plaza.FillVisibleDefaultPricing(context.Background(), groups, nil)
	require.Equal(t, m.TokenRates, groups[0].Models[0].DefaultTokenRates)
	group.ModelPricing = []ChannelModelPricing{{Models: []string{edit.Model}, InputPrice: catalogUSD(3e-6)}}
	override, ok := plaza.plazaQuote(context.Background(), &group, nil, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.Empty(t, override.TariffMode)
	require.Nil(t, override.TokenRates)
	edit.Tariff = &CatalogTariff{Mode: "expression", Expression: "base", Timezone: "UTC", AudioOutput: catalogUSD(5)}
	svc, _ = catalogBilling(t, edit)
	require.Nil(t, publicTokenRates(svc.GetIdentifiedModelPricing(edit.Model)))
}

func TestCatalogStorageQuoteAndExplicitFreeOverride(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "base*0.5", Storage: catalogUSD(2)})
	in := CatalogQuoteInput{CatalogEdit: edit, Usage: map[string]int64{"p": 1_000_000}, StorageTokenHours: 750_000}
	quote, err := QuoteCatalogPrice(in)
	require.NoError(t, err)
	require.Equal(t, 1.0, quote.Base)
	require.Equal(t, 1.5, quote.Storage)
	require.Equal(t, 2.0, quote.Amount)
	in.Tariff.Storage = nil
	_, err = QuoteCatalogPrice(in)
	require.Error(t, err)
	in.Tariff.Storage = catalogUSD(0)
	quote, err = QuoteCatalogPrice(in)
	require.NoError(t, err)
	require.Equal(t, 0.5, quote.Amount)
	for _, invalid := range []float64{-1, math.NaN(), math.Inf(1), 1e13} {
		in.StorageTokenHours = invalid
		_, err = QuoteCatalogPrice(in)
		require.Error(t, err)
	}
	_, billing := catalogBilling(t, edit)
	gateway := &GatewayService{billingService: billing}
	result := &ForwardResult{UpstreamModel: "gemini-2.5-pro", CacheStorageTokenHours: 1_000_000}
	require.Positive(t, gateway.cacheStorageCost(t.Context(), result, "other"))
	price, configured := gateway.cacheStoragePrice(t.Context(), result, edit.Model)
	require.True(t, configured)
	require.Zero(t, price)
	require.Zero(t, gateway.cacheStorageCost(t.Context(), result, edit.Model))
}

func TestCatalogFixedRateChannelTimeMatchesPlaza(t *testing.T) {
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(2)})
	prices, billing := catalogBilling(t, edit)
	resolver := NewModelPricingResolver(nil, billing)
	plaza := NewModelPlazaService(nil, nil, prices, billing, resolver, nil)
	grp := &Group{ID: 23, Platform: PlatformOpenAI}
	key := plazaModelKey{platform: grp.Platform, name: edit.Model}
	cache := newEmptyChannelCache()
	rule := &ChannelModelPricing{
		Platform: grp.Platform, Models: []string{edit.Model}, BillingMode: BillingModeToken,
		TimePricing: &ChannelTimePricing{Timezone: "UTC", Periods: []ChannelTimePricingPeriod{{StartTime: "01:00", EndTime: "03:00", Multiplier: 0.5}}},
	}
	cache.pricingByGroupModel[channelModelKey{groupID: grp.ID, platform: grp.Platform, model: edit.Model}] = rule
	model, ok := plaza.plazaQuote(context.Background(), grp, cache, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.NotNil(t, model.TimePricing)
	require.Len(t, model.TimePricing.Periods, 1)
	resolved := resolver.resolveConfiguredPricing(rule, edit.Model, PricingSourceChannel)
	in := CostInput{Model: edit.Model, RateMultiplier: 3, Resolver: resolver, Resolved: resolved, RequestCount: 1, PricingAt: time.Date(2026, 1, 5, 2, 0, 0, 0, time.UTC)}
	paid, err := billing.CalculateCostUnified(in)
	require.NoError(t, err)
	require.Equal(t, 3.0, paid.ActualCost)
	require.Equal(t, paid.ActualCost, *model.Pricing.PerRequestPrice*in.RateMultiplier*model.TimePricing.Periods[0].Multiplier)
}
