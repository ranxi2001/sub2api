package handler

import (
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// ModelPlazaHandler 处理「模型广场」查询。
//
// 广场路由挂 OptionalJWT 中间件：匿名可访问（除非 require_auth 开启），带 token 则
// 识别用户。可见性规则（橱窗语义，与「可用渠道」的可绑定语义不同）：
//   - 匿名：仅非专属分组（订阅型照常展示）；
//   - 登录：非专属分组 + user_allowed_groups 授权或持有有效订阅的专属分组；
//     若该用户开启了公开分组限制，则公开分组同样需要落在授权集合内。
type ModelPlazaHandler struct {
	plazaService   *service.ModelPlazaService
	apiKeyService  *service.APIKeyService
	settingService *service.SettingService
	performance    *service.ModelPlazaPerformanceService
}

// NewModelPlazaHandler 创建模型广场 handler。
func NewModelPlazaHandler(
	plazaService *service.ModelPlazaService,
	apiKeyService *service.APIKeyService,
	settingService *service.SettingService,
	performance *service.ModelPlazaPerformanceService,
) *ModelPlazaHandler {
	return &ModelPlazaHandler{
		plazaService:   plazaService,
		apiKeyService:  apiKeyService,
		settingService: settingService,
		performance:    performance,
	}
}

// modelPlazaOfficialPricing 官方参考价（原始币种每 token，与计费目录同源）。
type modelPlazaOfficialPricing struct {
	// Currency 官方参考价数字本身的计价币种（国模人民币基准为 CNY，其余 USD）。
	Currency           string   `json:"currency,omitempty"`
	InputPrice         *float64 `json:"input_price"`
	OutputPrice        *float64 `json:"output_price"`
	CacheWritePrice    *float64 `json:"cache_write_price"`
	CacheWrite1hPrice  *float64 `json:"cache_write_1h_price,omitempty"`
	CacheWrite12hPrice *float64 `json:"cache_write_12h_price,omitempty"`
	CacheReadPrice     *float64 `json:"cache_read_price"`
	// Intervals 官方长上下文阶梯，仅多档模型给出。
	Intervals []userPricingIntervalDTO `json:"intervals,omitempty"`
}

// modelPlazaTimePricingPeriod 分时倍率时段（配置时区当天 [start, end)）。
type modelPlazaTimePricingPeriod struct {
	StartTime  string  `json:"start_time"`
	EndTime    string  `json:"end_time"`
	Multiplier float64 `json:"multiplier"`
}

// modelPlazaTimePricing 计费会生效的分时倍率（仅倍率 ≠ 1 的时段）。
// WeekdaysOnly 为 true 时时段仅周一至周五生效，周末整天按标准价计费。
type modelPlazaTimePricing struct {
	Timezone     string                        `json:"timezone"`
	WeekdaysOnly bool                          `json:"weekdays_only,omitempty"`
	Periods      []modelPlazaTimePricingPeriod `json:"periods"`
}

// modelPlazaModel 广场模型条目：实收口径展示定价（白名单形态）+ 官方参考价。
type modelPlazaModel struct {
	TaskPricing              []service.PlazaTaskPrice        `json:"task_pricing,omitempty"`
	TokenRates               *service.PlazaTokenRates        `json:"token_rates,omitempty"`
	DefaultTokenRates        *service.PlazaTokenRates        `json:"default_token_rates,omitempty"`
	Profile                  *service.CatalogProfile         `json:"profile,omitempty"`
	Provider                 string                          `json:"provider,omitempty"`
	TariffMode               string                          `json:"tariff_mode,omitempty"`
	PriceUnit                string                          `json:"price_unit,omitempty"`
	PriceRules               *service.PlazaPriceRules        `json:"price_rules,omitempty"`
	ExpressionPricing        *service.PlazaExpressionPricing `json:"expression_pricing,omitempty"`
	Name                     string                          `json:"name"`
	Platform                 string                          `json:"platform"`
	Pricing                  *userSupportedModelPricing      `json:"pricing"`
	OfficialPricing          *modelPlazaOfficialPricing      `json:"official_pricing"`
	DefaultPricing           *userSupportedModelPricing      `json:"default_pricing,omitempty"`
	DefaultLongContextBasis  string                          `json:"default_long_context_basis,omitempty"`
	DefaultPriceCurrency     string                          `json:"default_price_currency,omitempty"`
	DefaultPriceUnit         string                          `json:"default_price_unit,omitempty"`
	DefaultPriceRules        *service.PlazaPriceRules        `json:"default_price_rules,omitempty"`
	DefaultExpressionPricing *service.PlazaExpressionPricing `json:"default_expression_pricing,omitempty"`
	// LongContextBasis 多档时的计价基准："whole_request"（整单按档）| "marginal"（仅超出部分）。
	LongContextBasis string `json:"long_context_basis,omitempty"`
	// TimePricing 分时倍率时段，落在时段内的请求整单乘倍率；无分时省略。
	TimePricing *modelPlazaTimePricing `json:"time_pricing,omitempty"`
	// APIs 该分组内可用来调用此模型的客户端接口，推荐的在前（仅 V2）。
	APIs []string `json:"apis,omitempty"`
	// Stats 本站最近 24 小时的实测表现，请求太少时省略（仅开启状态展示时）。
	Stats *service.PlazaPerformanceMetrics `json:"stats,omitempty"`
}

// modelPlazaGroup 广场分组条目（白名单字段）。
type modelPlazaGroup struct {
	ID                 int64    `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Platform           string   `json:"platform"`
	SubscriptionType   string   `json:"subscription_type"`
	RateMultiplier     float64  `json:"rate_multiplier"`
	UserRateMultiplier *float64 `json:"user_rate_multiplier,omitempty"`
	PeakRateEnabled    bool     `json:"peak_rate_enabled"`
	PeakStart          string   `json:"peak_start"`
	PeakEnd            string   `json:"peak_end"`
	PeakRateMultiplier float64  `json:"peak_rate_multiplier"`
	IsExclusive        bool     `json:"is_exclusive"`
	// 生图独立倍率：为 true 时图片计费模型的实付倍率取 ImageRateMultiplier，
	// 不取分组/用户专属倍率。
	ImageRateIndependent bool    `json:"image_rate_independent"`
	ImageRateMultiplier  float64 `json:"image_rate_multiplier"`
	VideoRateIndependent bool    `json:"video_rate_independent"`
	VideoRateMultiplier  float64 `json:"video_rate_multiplier"`
	// 分组是否启用长上下文阶梯计费；关闭时模型实付列只展示最低档/基础价。
	LongContextPricingEnabled bool `json:"long_context_pricing_enabled"`
	// 调用限制：只接受流式请求 / 只接受指定客户端。
	StreamOnly bool              `json:"stream_only,omitempty"`
	Client     string            `json:"client,omitempty"`
	Models     []modelPlazaModel `json:"models"`
}

// modelPlazaResponse 广场页响应。
type modelPlazaResponse struct {
	PerformanceEnabled bool                               `json:"performance_enabled,omitempty"`
	Mode               string                             `json:"mode"`
	Description        string                             `json:"description"`
	USDToCNYRate       float64                            `json:"usd_to_cny_rate"`
	BillingSettlement  *modelPlazaSettlement              `json:"billing_settlement,omitempty"`
	Currency           service.ModelPlazaCurrencySettings `json:"currency"`
	Groups             []modelPlazaGroup                  `json:"groups"`
	// Facts 按公开模型名给出参数，避免同一模型在多个分组里重复传输（仅 V2）。
	Facts       map[string]*service.ModelFacts `json:"facts,omitempty"`
	ScoreSource *service.ModelScoreSource      `json:"score_source,omitempty"`
	// Popular 按近 24 小时请求数从多到少排列的模型，只给顺序，不给数量。
	Popular []plazaModelRef `json:"popular,omitempty"`
}

type modelPlazaSettlement struct {
	Currency     string  `json:"currency"`
	USDToCNYRate float64 `json:"usd_to_cny_rate"`
}

type plazaModelRef struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
}

// Get 返回模型广场数据。
// GET /api/v1/model-plaza
func (h *ModelPlazaHandler) Get(c *gin.Context) {
	if h.settingService == nil {
		response.NotFound(c, "Model plaza is not enabled")
		return
	}
	rt := h.settingService.GetModelPlazaRuntime(c.Request.Context())
	if !rt.Enabled {
		response.NotFound(c, "Model plaza is not enabled")
		return
	}

	subject, authed := middleware.GetAuthSubjectFromContext(c)
	if rt.RequireAuth && !authed {
		response.Unauthorized(c, "Authentication required")
		return
	}

	settlement := h.settingService.GetBillingSettlement(c.Request.Context())
	pricingCtx := service.WithPlazaPricingSnapshot(c.Request.Context(), settlement)
	groups, err := h.plazaService.ListGroupsForMode(pricingCtx, rt.Mode)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// allowedGroups == nil 表示匿名；登录用户恒为非 nil（可能为空集合）。
	var allowedGroups map[int64]struct{}
	var restrictPublicGroups bool
	var userRates map[int64]float64
	var agentRates map[int64]float64
	showDefaults := rt.Mode == service.ModelPlazaModeV2 || settlement.Currency == "CNY"
	var deniedModels map[int64][]string
	var viewerID int64
	if authed {
		viewerID = subject.UserID
	}
	visible, siteRates, err := h.apiKeyService.SubsitePlaza(c.Request.Context(), viewerID, groups)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if siteRates != nil {
		agentRates = siteRates
		if authed {
			userRates = siteRates
		}
		c.Header("Cache-Control", "private, no-store")
	} else if authed {
		allowedGroups, restrictPublicGroups, err = h.apiKeyService.GetUserGroupVisibility(c.Request.Context(), subject.UserID)
		if err != nil {
			// 可见性数据拿不到时不能静默降级成匿名视图（会错漏专属分组），直接报错。
			response.ErrorFrom(c, err)
			return
		}
		userRates, err = h.apiKeyService.GetUserGroupRates(c.Request.Context(), subject.UserID)
		if err != nil {
			// A personalized price cannot be replaced with a public price on read failure.
			response.ErrorFrom(c, err)
			return
		}
		agentRates, err = h.apiKeyService.GetAgentSellingMultipliers(c.Request.Context(), subject.UserID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	if authed {
		deniedModels, err = h.apiKeyService.GetUserGroupDeniedModels(c.Request.Context(), subject.UserID)
		if err != nil {
			// A missing permission snapshot must never widen a personalized list.
			response.ErrorFrom(c, err)
			return
		}
	}

	if siteRates == nil {
		visible = filterPlazaVisibleGroups(groups, allowedGroups, restrictPublicGroups)
	}
	if showDefaults {
		h.plazaService.FillVisibleDefaultPricing(pricingCtx, visible, deniedModels)
	} else {
		h.plazaService.FillVisibleTariffPricing(pricingCtx, visible, deniedModels)
	}

	// 追加语言缓存维度，保留 CORS 的 Vary: Origin 和用户模型限制。
	c.Writer.Header().Add("Vary", "Accept-Language")
	out := toLocalizedModelPlazaGroups(visible, userRates, c.GetHeader("Accept-Language"), deniedModels)
	for i := range out {
		if factor, ok := agentRates[out[i].ID]; ok {
			out[i].ImageRateMultiplier *= factor
			out[i].VideoRateMultiplier *= factor
			for j := range out[i].Models {
				if p := out[i].Models[j].Pricing; p != nil && p.ImageMinimumCharge != nil {
					v := *p.ImageMinimumCharge * factor
					p.ImageMinimumCharge = &v
				}
			}
		}
	}
	result := modelPlazaResponse{
		Mode:               rt.Mode,
		PerformanceEnabled: h.performance.Enabled(c.Request.Context(), rt),
		Description:        rt.Description,
		USDToCNYRate:       rt.USDToCNYRate,
		Currency:           visiblePlazaCurrency(rt, out),
		Groups:             out,
	}
	if settlement.Currency == "CNY" {
		result.BillingSettlement = &modelPlazaSettlement{Currency: settlement.Currency, USDToCNYRate: settlement.USDToCNYRate}
	}
	if rt.Mode == service.ModelPlazaModeV2 {
		var names []string
		for _, group := range out {
			for _, model := range group.Models {
				names = append(names, model.Name)
			}
		}
		result.Facts, result.ScoreSource = h.plazaService.VisibleFacts(names, rt.ScoresEnabled)
		if result.PerformanceEnabled {
			result.Popular = addPlazaStats(out, h.performance.Totals(c.Request.Context()))
		}
	}
	response.Success(c, result)
}

// addPlazaStats fills the measured results of models that this viewer already
// sees and orders those models by their requests in the visible groups.
func addPlazaStats(groups []modelPlazaGroup, totals map[service.PlazaPerformanceKey]service.PlazaPerformanceHour) []plazaModelRef {
	requests := make(map[plazaModelRef]int64)
	for i := range groups {
		for j := range groups[i].Models {
			m := &groups[i].Models[j]
			total, ok := totals[service.PlazaPerformanceKey{
				GroupID:               groups[i].ID,
				PlazaPerformanceModel: service.PlazaPerformanceModel{Platform: m.Platform, Model: m.Name},
			}]
			if !ok {
				continue
			}
			m.Stats = total.Summary()
			requests[plazaModelRef{m.Platform, m.Name}] += total.Requests()
		}
	}
	order := make([]plazaModelRef, 0, len(requests))
	for ref := range requests {
		order = append(order, ref)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if requests[a] != requests[b] {
			return requests[a] > requests[b]
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Platform < b.Platform
	})
	return order
}

// filterPlazaVisibleGroups 按登录态裁剪分组可见性。
// allowedGroups == nil 表示匿名（仅非专属）；非 nil 包含普通授权及有效订阅分组。
// restrictPublicGroups 为 true 时，公开分组也必须落在 allowedGroups 内，否则用户会
// 在广场看到自己实际绑定不了的分组。
func filterPlazaVisibleGroups(
	groups []service.PlazaGroup,
	allowedGroups map[int64]struct{},
	restrictPublicGroups bool,
) []service.PlazaGroup {
	visible := make([]service.PlazaGroup, 0, len(groups))
	for _, g := range groups {
		if service.PlazaGroupVisible(g.ID, g.IsExclusive, allowedGroups, restrictPublicGroups) {
			visible = append(visible, g)
		}
	}
	return visible
}

// toLocalizedModelPlazaGroups 本地化可见分组，同时保留用户模型限制。
func toLocalizedModelPlazaGroups(visible []service.PlazaGroup, userRates map[int64]float64, acceptLanguage string, deniedByGroup ...map[int64][]string) []modelPlazaGroup {
	out := make([]modelPlazaGroup, 0, len(visible))
	for i := range visible {
		var denied []string
		if len(deniedByGroup) > 0 {
			denied = deniedByGroup[0][visible[i].ID]
		}
		group := toModelPlazaGroupDTO(&visible[i], userRates, denied)
		if len(denied) > 0 && len(group.Models) == 0 {
			continue
		}
		group.Name, group.Description = visible[i].I18n.Localize(acceptLanguage, group.Name, group.Description)
		out = append(out, group)
	}
	return out
}

// toModelPlazaGroupDTO 合并用户专属倍率并隐藏该用户被禁用的模型。
func toModelPlazaGroupDTO(g *service.PlazaGroup, userRates map[int64]float64, deniedModels []string) modelPlazaGroup {
	models := make([]modelPlazaModel, 0, len(g.Models))
	for i := range g.Models {
		m := &g.Models[i]
		if service.UserGroupDeniesModel(deniedModels, m.Name) {
			continue
		}
		models = append(models, modelPlazaModel{
			TaskPricing: m.TaskPricing,
			Profile:     m.Profile, Provider: m.Provider, TariffMode: m.TariffMode, PriceUnit: m.PriceUnit, PriceRules: m.PriceRules,
			TokenRates: m.TokenRates, DefaultTokenRates: m.DefaultTokenRates,
			Name:                     m.Name,
			Platform:                 m.Platform,
			Pricing:                  toUserPricing(m.Pricing),
			DefaultPricing:           toUserPricing(m.DefaultPricing),
			DefaultLongContextBasis:  string(m.DefaultLongContextBasis),
			DefaultPriceCurrency:     m.DefaultPriceCurrency,
			DefaultPriceUnit:         m.DefaultPriceUnit,
			DefaultPriceRules:        m.DefaultPriceRules,
			ExpressionPricing:        m.ExpressionPricing,
			DefaultExpressionPricing: m.DefaultExpressionPricing,
			OfficialPricing:          toModelPlazaOfficialPricing(m.OfficialPricing),
			LongContextBasis:         string(m.LongContextBasis),
			TimePricing:              toModelPlazaTimePricing(m.TimePricing),
			APIs:                     m.APIs,
		})
	}
	dto := modelPlazaGroup{
		ID:                        g.ID,
		Name:                      g.Name,
		Description:               g.Description,
		Platform:                  g.Platform,
		SubscriptionType:          g.SubscriptionType,
		RateMultiplier:            g.RateMultiplier,
		PeakRateEnabled:           g.PeakRateEnabled,
		PeakStart:                 g.PeakStart,
		PeakEnd:                   g.PeakEnd,
		PeakRateMultiplier:        g.PeakRateMultiplier,
		IsExclusive:               g.IsExclusive,
		ImageRateIndependent:      g.ImageRateIndependent,
		ImageRateMultiplier:       g.ImageRateMultiplier,
		VideoRateIndependent:      g.VideoRateIndependent,
		VideoRateMultiplier:       g.VideoRateMultiplier,
		LongContextPricingEnabled: g.LongContextPricingEnabled,
		StreamOnly:                g.StreamOnly,
		Client:                    g.Client,
		Models:                    models,
	}
	if rate, ok := userRates[g.ID]; ok {
		dto.UserRateMultiplier = &rate
	}
	return dto
}

// toModelPlazaTimePricing 转换分时倍率；nil 透传（JSON 省略）。
func toModelPlazaTimePricing(p *service.TimePricingSchedule) *modelPlazaTimePricing {
	if p == nil || len(p.Periods) == 0 {
		return nil
	}
	periods := make([]modelPlazaTimePricingPeriod, 0, len(p.Periods))
	for _, period := range p.Periods {
		periods = append(periods, modelPlazaTimePricingPeriod{
			StartTime:  period.StartTime,
			EndTime:    period.EndTime,
			Multiplier: period.Multiplier,
		})
	}
	return &modelPlazaTimePricing{Timezone: p.Timezone, WeekdaysOnly: p.WeekdaysOnly, Periods: periods}
}

// toModelPlazaOfficialPricing 转换官方参考价；nil 透传（前端显示 "-"）。
func toModelPlazaOfficialPricing(p *service.PlazaOfficialPricing) *modelPlazaOfficialPricing {
	if p == nil {
		return nil
	}
	return &modelPlazaOfficialPricing{
		Currency:           p.Currency,
		InputPrice:         p.InputPrice,
		OutputPrice:        p.OutputPrice,
		CacheWritePrice:    p.CacheWritePrice,
		CacheWrite1hPrice:  p.CacheWrite1hPrice,
		CacheWrite12hPrice: p.CacheWrite12hPrice,
		CacheReadPrice:     p.CacheReadPrice,
		Intervals:          toUserPricingIntervals(p.Intervals),
	}
}

// Currency override IDs follow the same visibility boundary as the model list.
func visiblePlazaCurrency(rt service.ModelPlazaRuntime, groups []modelPlazaGroup) service.ModelPlazaCurrencySettings {
	settings := rt.Currency
	result := settings
	result.OfficialPlatformCurrencies = map[string]string{}
	result.OfficialModelCurrencies = map[string]string{}
	if rt.Mode == service.ModelPlazaModeV2 {
		return result
	}
	for _, group := range groups {
		for _, model := range group.Models {
			platform := strings.ToLower(strings.TrimSpace(model.Platform))
			name := strings.ToLower(strings.TrimSpace(model.Name))
			if currency, ok := settings.OfficialPlatformCurrencies[platform]; ok {
				result.OfficialPlatformCurrencies[platform] = currency
			}
			if currency, ok := settings.OfficialModelCurrencies[name]; ok {
				result.OfficialModelCurrencies[name] = currency
			}
		}
	}
	return result
}
