//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func plazaGroups() []service.PlazaGroup {
	return []service.PlazaGroup{
		{ID: 1, Name: "public-standard", Platform: "anthropic", SubscriptionType: "standard", RateMultiplier: 1},
		{ID: 2, Name: "exclusive-a", Platform: "anthropic", IsExclusive: true, RateMultiplier: 0.5},
		{ID: 3, Name: "public-subscription", Platform: "openai", SubscriptionType: "subscription", RateMultiplier: 1},
		{ID: 4, Name: "exclusive-b", Platform: "openai", IsExclusive: true, RateMultiplier: 0.8},
	}
}

func TestFilterPlazaVisibleGroups_AnonymousSeesOnlyNonExclusive(t *testing.T) {
	// 匿名(allowedExclusive == nil):仅非专属分组;订阅型公开分组照常可见(橱窗语义)。
	visible := filterPlazaVisibleGroups(plazaGroups(), nil, false)
	require.Len(t, visible, 2)
	ids := []int64{visible[0].ID, visible[1].ID}
	require.ElementsMatch(t, []int64{1, 3}, ids)
}

func TestFilterPlazaVisibleGroups_AuthedSeesGrantedExclusive(t *testing.T) {
	// 登录:非专属 + 授权的专属;未授权的专属仍不可见。
	allowed := map[int64]struct{}{2: {}}
	visible := filterPlazaVisibleGroups(plazaGroups(), allowed, false)
	require.Len(t, visible, 3)
	ids := make([]int64, 0, len(visible))
	for _, g := range visible {
		ids = append(ids, g.ID)
	}
	require.ElementsMatch(t, []int64{1, 2, 3}, ids)
}

func TestFilterPlazaVisibleGroups_AuthedEmptySetSeesNoExclusive(t *testing.T) {
	// 登录但无任何专属授权(空集合,非 nil):与匿名同样只见非专属,
	// 但语义区分要保持——空集合不能被当作 nil 匿名分支。
	visible := filterPlazaVisibleGroups(plazaGroups(), map[int64]struct{}{}, false)
	require.Len(t, visible, 2)
}

func TestFilterPlazaVisibleGroups_RestrictedUserSeesOnlyGrantedPublic(t *testing.T) {
	// 开启公开分组限制后，公开分组也必须落在授权集合内，否则用户会在广场
	// 看到自己实际绑定不了的分组。
	allowed := map[int64]struct{}{1: {}, 2: {}}
	visible := filterPlazaVisibleGroups(plazaGroups(), allowed, true)
	ids := make([]int64, 0, len(visible))
	for _, g := range visible {
		ids = append(ids, g.ID)
	}
	// 3 是未授权的公开分组，受限后不可见；4 是未授权的专属分组，一贯不可见。
	require.ElementsMatch(t, []int64{1, 2}, ids)
}

func TestFilterPlazaVisibleGroups_RestrictionDoesNotAffectAnonymous(t *testing.T) {
	// 匿名没有用户记录，限制标志无从谈起，可见性必须与未受限时一致。
	visible := filterPlazaVisibleGroups(plazaGroups(), nil, true)
	ids := make([]int64, 0, len(visible))
	for _, g := range visible {
		ids = append(ids, g.ID)
	}
	require.ElementsMatch(t, []int64{1, 3}, ids)
}

func TestModelPlazaHandler_NilSettingServiceFailsClosed404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &ModelPlazaHandler{} // settingService == nil → fail-closed
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)

	h.Get(c)

	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestToModelPlazaGroupDTO_UserRateAndFieldWhitelist(t *testing.T) {
	g := service.PlazaGroup{
		ID: 2, Name: "vip", Description: "d", Platform: "anthropic",
		SubscriptionType: "standard", RateMultiplier: 1, IsExclusive: true,
		VideoRateIndependent: true, VideoRateMultiplier: 0.7,
		Models: []service.PlazaModel{{
			Name:     "claude-sonnet",
			Platform: "anthropic",
			Pricing: &service.ChannelModelPricing{
				BillingMode: service.BillingModeToken,
				InputPrice:  testPtr(3e-6),
			},
			OfficialPricing: &service.PlazaOfficialPricing{
				InputPrice:     testPtr(3e-6),
				CacheReadPrice: testPtr(3e-7),
			},
		}},
	}

	// 有专属倍率:user_rate_multiplier 序列化输出
	dto := toModelPlazaGroupDTO(&g, map[int64]float64{2: 0.5}, nil)
	raw, err := json.Marshal(dto)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))

	for _, key := range []string{
		"id", "name", "description", "platform", "subscription_type",
		"rate_multiplier", "user_rate_multiplier", "is_exclusive", "models",
		"peak_rate_enabled", "peak_start", "peak_end", "peak_rate_multiplier",
		"image_rate_independent", "image_rate_multiplier", "long_context_pricing_enabled",
		"video_rate_independent", "video_rate_multiplier",
	} {
		_, exists := decoded[key]
		require.Truef(t, exists, "plaza group DTO must expose %q", key)
	}
	require.InDelta(t, 0.5, decoded["user_rate_multiplier"].(float64), 1e-9)
	require.Equal(t, true, decoded["video_rate_independent"])
	require.Equal(t, 0.7, decoded["video_rate_multiplier"])

	// 模型条目:pricing + official_pricing 并存;official 缺失字段输出 null 而非省略
	models := decoded["models"].([]any)
	require.Len(t, models, 1)
	model := models[0].(map[string]any)
	require.Contains(t, model, "pricing")
	require.Contains(t, model, "official_pricing")
	official := model["official_pricing"].(map[string]any)
	require.Contains(t, official, "input_price")
	require.Contains(t, official, "cache_read_price")
	_, has1h := official["cache_write_1h_price"]
	require.False(t, has1h, "1h 缓存写价为 nil 时应 omitempty")
	_, hasOfficialIntervals := official["intervals"]
	require.False(t, hasOfficialIntervals, "官方无阶梯时 intervals 应 omitempty")
	_, hasBasis := model["long_context_basis"]
	require.False(t, hasBasis, "单档模型不输出 long_context_basis")
	_, hasTimePricing := model["time_pricing"]
	require.False(t, hasTimePricing, "无分时时不输出 time_pricing")

	// 无专属倍率:user_rate_multiplier 整个字段省略
	dtoNoRate := toModelPlazaGroupDTO(&g, nil, nil)
	rawNoRate, err := json.Marshal(dtoNoRate)
	require.NoError(t, err)
	var decodedNoRate map[string]any
	require.NoError(t, json.Unmarshal(rawNoRate, &decodedNoRate))
	_, hasRate := decodedNoRate["user_rate_multiplier"]
	require.False(t, hasRate, "无专属倍率时 user_rate_multiplier 应 omitempty")
}

func TestToModelPlazaOfficialPricing_NilPassthrough(t *testing.T) {
	require.Nil(t, toModelPlazaOfficialPricing(nil))
}

func TestToModelPlazaGroupDTO_LongContextTiersAndBasis(t *testing.T) {
	maxTokens := 272000
	g := service.PlazaGroup{
		ID: 3, Name: "ladder", Platform: "openai", SubscriptionType: "standard", RateMultiplier: 1,
		LongContextPricingEnabled: true,
		Models: []service.PlazaModel{{
			Name:     "gpt-5.4",
			Platform: "openai",
			Pricing: &service.ChannelModelPricing{
				BillingMode: service.BillingModeToken,
				InputPrice:  testPtr(2.5e-6),
				Intervals: []service.PricingInterval{
					{MinTokens: 0, MaxTokens: &maxTokens, TierLabel: "≤272K", InputPrice: testPtr(2.5e-6)},
					{MinTokens: 272000, TierLabel: ">272K", InputPrice: testPtr(5e-6)},
				},
			},
			OfficialPricing: &service.PlazaOfficialPricing{
				InputPrice: testPtr(2.5e-6),
				Intervals: []service.PricingInterval{
					{MinTokens: 0, MaxTokens: &maxTokens, TierLabel: "≤272K", InputPrice: testPtr(2.5e-6)},
					{MinTokens: 272000, TierLabel: ">272K", InputPrice: testPtr(5e-6)},
				},
			},
			LongContextBasis: service.ContextPricingBasisWholeRequest,
		}},
	}

	raw, err := json.Marshal(toModelPlazaGroupDTO(&g, nil, nil))
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, true, decoded["long_context_pricing_enabled"])

	model := decoded["models"].([]any)[0].(map[string]any)
	require.Equal(t, "whole_request", model["long_context_basis"])

	pricing := model["pricing"].(map[string]any)
	paidTiers := pricing["intervals"].([]any)
	require.Len(t, paidTiers, 2)
	require.Equal(t, ">272K", paidTiers[1].(map[string]any)["tier_label"])

	official := model["official_pricing"].(map[string]any)
	officialTiers := official["intervals"].([]any)
	require.Len(t, officialTiers, 2)
	first := officialTiers[0].(map[string]any)
	require.Equal(t, "≤272K", first["tier_label"])
	require.InDelta(t, 272000, first["max_tokens"].(float64), 0)
	require.Contains(t, first, "cache_write_price", "区间 DTO 字段齐全（nil 输出 null）")
}

func testPtr(v float64) *float64 { return &v }

func TestToModelPlazaGroupDTO_TimePricing(t *testing.T) {
	g := service.PlazaGroup{
		ID: 4, Name: "cn", Platform: "deepseek", SubscriptionType: "standard", RateMultiplier: 1,
		Models: []service.PlazaModel{{
			Name:     "deepseek-chat",
			Platform: "deepseek",
			Pricing:  &service.ChannelModelPricing{BillingMode: service.BillingModeToken, InputPrice: testPtr(0.28e-6)},
			TimePricing: &service.TimePricingSchedule{Timezone: "Asia/Shanghai", Periods: []service.TimePricingPeriod{
				{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5},
			}},
		}, {
			Name:     "deepseek-reasoner",
			Platform: "deepseek",
			Pricing:  &service.ChannelModelPricing{BillingMode: service.BillingModeToken, InputPrice: testPtr(0.56e-6)},
			TimePricing: &service.TimePricingSchedule{Timezone: "Asia/Shanghai", WeekdaysOnly: true, Periods: []service.TimePricingPeriod{
				{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5},
			}},
		}},
	}
	raw, err := json.Marshal(toModelPlazaGroupDTO(&g, nil, nil))
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	model := decoded["models"].([]any)[0].(map[string]any)
	tp := model["time_pricing"].(map[string]any)
	require.Equal(t, "Asia/Shanghai", tp["timezone"])
	_, hasWeekdaysOnly := tp["weekdays_only"]
	require.False(t, hasWeekdaysOnly, "未开启仅工作日时字段省略")
	periods := tp["periods"].([]any)
	require.Len(t, periods, 1)
	first := periods[0].(map[string]any)
	require.Equal(t, "00:30", first["start_time"])
	require.Equal(t, "08:30", first["end_time"])
	require.InDelta(t, 0.5, first["multiplier"].(float64), 1e-12)

	weekdaysModel := decoded["models"].([]any)[1].(map[string]any)
	weekdaysTP := weekdaysModel["time_pricing"].(map[string]any)
	require.Equal(t, true, weekdaysTP["weekdays_only"])
}

func TestFilterPlazaVisibleGroups_SubscribedExclusiveGroup(t *testing.T) {
	groups := []service.PlazaGroup{
		{ID: 42, IsExclusive: true, SubscriptionType: "subscription"},
		{ID: 43, IsExclusive: true, SubscriptionType: "subscription"},
		{ID: 44, IsExclusive: true, SubscriptionType: "standard"},
	}
	require.Empty(t, filterPlazaVisibleGroups(groups, nil, false))
	for _, restricted := range []bool{false, true} {
		visible := filterPlazaVisibleGroups(groups, map[int64]struct{}{42: {}}, restricted)
		require.Len(t, visible, 1)
		require.Equal(t, int64(42), visible[0].ID)
	}
}

type plazaVarySettingRepo struct{ service.SettingRepository }

func (plazaVarySettingRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingKeyModelPlazaEnabled: "true", "model_plaza_usd_to_cny_rate": "7.2"}, nil
}

type plazaVaryChannelRepo struct {
	service.ChannelRepository
	channels []service.Channel
}

func (r plazaVaryChannelRepo) ListAll(context.Context) ([]service.Channel, error) {
	return r.channels, nil
}

type plazaVaryGroupRepo struct {
	service.GroupRepository
	groups []service.Group
}

func (r plazaVaryGroupRepo) ListActive(context.Context) ([]service.Group, error) {
	return r.groups, nil
}

type plazaCatalogRepo struct{ service.AccountRepository }

func (plazaCatalogRepo) ListSchedulableModelCatalogByGroupIDs(context.Context, []int64) (map[int64][]service.Account, error) {
	// The second group is deliberately absent from this sparse snapshot.
	return map[int64][]service.Account{10: {{
		ID: 1, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Schedulable: true, Status: service.StatusActive,
		Credentials: map[string]any{"model_mapping": map[string]any{"claude-sonnet-4": "claude-sonnet-4", "account-only": "upstream"}},
	}}}, nil
}

func TestModelPlazaHandler_ModePreservesOffersAndSelectsPriceDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	settings := &settingHandlerPublicRepoStub{values: map[string]string{
		service.SettingKeyModelPlazaEnabled:  "true",
		service.SettingKeyModelPlazaCurrency: `{"customer_currency":"CNY","official_model_currencies":{"claude-sonnet-4":"CNY"},"official_platform_currencies":{"anthropic":"CNY"}}`,
	}}
	channels := plazaVaryChannelRepo{channels: []service.Channel{{
		ID: 1, Status: service.StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []service.ChannelModelPricing{{
			Platform: "anthropic", Models: []string{"claude-sonnet-4", "price-only"},
			BillingMode: service.BillingModeToken, InputPrice: testPtr(2e-6),
		}},
	}}}
	groups := plazaVaryGroupRepo{groups: []service.Group{
		{ID: 10, Platform: "anthropic", RateMultiplier: 0.5},
		{ID: 20, Platform: "anthropic", RateMultiplier: 1},
	}}
	gateway := newGatewayModelsHandlerForTest(plazaCatalogRepo{}).gatewayService
	h := NewModelPlazaHandler(
		service.NewModelPlazaService(channels, groups, nil, service.NewBillingService(cfg, nil), nil, gateway),
		nil, service.NewSettingService(settings, cfg), nil,
	)
	// Missing/invalid settings preserve V1. Switching back restores the same reference overrides.
	for _, step := range []struct{ stored, want string }{{"", "v1"}, {"v2", "v2"}, {"v1", "v1"}, {"unknown", "v1"}} {
		if step.stored != "" {
			settings.values[service.SettingKeyModelPlazaMode] = step.stored
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)
		h.Get(c)
		require.Equal(t, http.StatusOK, w.Code)
		data := gjson.GetBytes(w.Body.Bytes(), "data")
		require.Equal(t, step.want, data.Get("mode").String())
		require.Equal(t, "CNY", data.Get("currency.customer_currency").String())
		require.Equal(t, int64(1), data.Get("groups.#").Int())
		require.Equal(t, int64(10), data.Get("groups.0.id").Int())
		require.Equal(t, int64(1), data.Get("groups.0.models.#").Int())
		require.Equal(t, "claude-sonnet-4", data.Get("groups.0.models.0.name").String())
		require.Equal(t, 0.5, data.Get("groups.0.rate_multiplier").Float())
		model := data.Get("groups.0.models.0")
		require.Equal(t, 2e-6, model.Get("pricing.input_price").Float())
		if step.want == "v2" {
			require.Equal(t, "token", model.Get("default_pricing.billing_mode").String())
			require.InDelta(t, 3e-6, model.Get("default_pricing.input_price").Float(), 1e-15)
			require.False(t, model.Get("default_pricing.models").Exists())
			require.False(t, model.Get("default_long_context_basis").Exists())
			require.Equal(t, "null", model.Get("official_pricing").Raw)
			require.JSONEq(t, "{}", data.Get("currency.official_model_currencies").Raw)
			require.JSONEq(t, "{}", data.Get("currency.official_platform_currencies").Raw)
		} else {
			require.False(t, model.Get("default_pricing").Exists())
			require.False(t, model.Get("default_long_context_basis").Exists())
			require.Positive(t, model.Get("official_pricing.input_price").Float())
			require.Equal(t, "CNY", data.Get("currency.official_model_currencies.claude-sonnet-4").String())
			require.Equal(t, "CNY", data.Get("currency.official_platform_currencies.anthropic").String())
		}
	}
}

func TestModelPlazaHandler_SettlementQuoteAndOriginalCurrency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	settings := &settingHandlerPublicRepoStub{values: map[string]string{
		service.SettingKeyModelPlazaEnabled: "true",
		service.SettingKeyBillingSettlement: `{"billing_settlement_currency":"CNY","billing_usd_to_cny_rate":7.3}`,
		"model_plaza_usd_to_cny_rate":       "8.4",
	}}
	groups := plazaVaryGroupRepo{groups: []service.Group{{
		ID: 10, Platform: service.PlatformAnthropic, RateMultiplier: 0.5,
		ModelPricing: []service.ChannelModelPricing{{
			Models: []string{"claude-sonnet-4"}, BillingMode: service.BillingModeToken, InputPrice: testPtr(2e-6),
		}},
	}}}
	gateway := newGatewayModelsHandlerForTest(plazaCatalogRepo{}).gatewayService
	billing := service.NewBillingService(cfg, nil)
	h := NewModelPlazaHandler(
		service.NewModelPlazaService(plazaVaryChannelRepo{}, groups, nil, billing, service.NewModelPricingResolver(nil, billing), gateway),
		nil, service.NewSettingService(settings, cfg), nil,
	)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)
	h.Get(c)
	require.Equal(t, http.StatusOK, w.Code)
	data := gjson.GetBytes(w.Body.Bytes(), "data")
	require.Equal(t, 8.4, data.Get("usd_to_cny_rate").Float())
	require.JSONEq(t, `{"currency":"CNY","usd_to_cny_rate":7.3}`, data.Get("billing_settlement").Raw)
	require.Equal(t, 0.5, data.Get("groups.0.rate_multiplier").Float())
	model := data.Get("groups.0.models.0")
	require.Equal(t, "USD", model.Get("official_pricing.currency").String())
	require.Equal(t, "USD", model.Get("default_price_currency").String())
	require.InDelta(t, 15e-6, model.Get("default_pricing.output_price").Float(), 1e-15)
	require.InDelta(t, 2e-6, model.Get("pricing.input_price").Float(), 1e-15)
	require.InDelta(t, 109.5e-6, model.Get("pricing.output_price").Float(), 1e-15)
}

func TestModelPlazaHandler_VaryKeepsCORSOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewModelPlazaHandler(
		service.NewModelPlazaService(plazaVaryChannelRepo{}, plazaVaryGroupRepo{}, nil, nil, nil, nil),
		nil,
		service.NewSettingService(plazaVarySettingRepo{}, &config.Config{}), nil,
	)
	r := gin.New()
	r.Use(middleware.CORS(config.CORSConfig{AllowedOrigins: []string{"https://a.example", "https://b.example"}}))
	r.GET("/api/v1/model-plaza", h.Get)

	for _, origin := range []string{"https://a.example", "https://b.example"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept-Language", "en")
		w := httptest.NewRecorder()

		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, origin, w.Header().Get("Access-Control-Allow-Origin"))
		// 共享缓存需同时按来源与语言区分，否则 A 来源的响应可能被复用给 B。
		require.Equal(t, []string{"Origin", "Accept-Language"}, w.Header().Values("Vary"))
		require.Contains(t, w.Body.String(), `"usd_to_cny_rate":7.2`)
		require.Contains(t, w.Body.String(), `"wallet_currency":"USD"`)
	}
}

func TestModelPlazaOmitGroupAfterUserDeniesEntireIntersection(t *testing.T) {
	visible := []service.PlazaGroup{{ID: 10, Models: []service.PlazaModel{{Name: "only"}}}}
	require.Empty(t, toLocalizedModelPlazaGroups(visible, nil, "zh", map[int64][]string{10: {"only"}}))
	require.Len(t, toLocalizedModelPlazaGroups(visible, nil, "zh"), 1)
}
