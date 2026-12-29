package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// PlazaOfficialPricing 模型广场展示用的官方参考价（USD per token），与计费同源：
// LiteLLM → 内置兜底价卡 → 模型策略。字段为 nil 表示该项缺失（0 视为未配置）。
type PlazaOfficialPricing struct {
	// Currency is the currency the numeric values are denominated in:
	// "CNY" for domestic-ledger models (official CNY list numeric taken
	// 1:1), "USD" otherwise. The plaza converts only across currencies;
	// a CNY numeric shown as CNY must not be multiplied by the USD rate.
	Currency           string
	InputPrice         *float64
	OutputPrice        *float64
	CacheWritePrice    *float64 // 5m 缓存写入（= LiteLLM cache_creation）
	CacheWrite1hPrice  *float64 // 1h 缓存写入，仅计费会区分 5m/1h 时给出
	CacheWrite12hPrice *float64 // OpenAI 12h cache-write price
	CacheReadPrice     *float64
	// Intervals 官方长上下文阶梯（多档时给出），不受分组开关影响。
	Intervals []PricingInterval
}

// PlazaModel 模型广场中单个模型条目：按实收口径合成的展示定价 + 官方参考价。
type PlazaModel struct {
	TokenRates        *PlazaTokenRates
	DefaultTokenRates *PlazaTokenRates
	Profile           *CatalogProfile
	Provider          string
	TariffMode        string
	PriceUnit         string // 按次价格实际对应的单位（秒、张等），空表示每次
	PriceRules        *PlazaPriceRules
	Name              string
	Platform          string
	Pricing           *ChannelModelPricing
	OfficialPricing   *PlazaOfficialPricing
	// V2 public defaults are independent of the group quote and its billing model.
	DefaultPricing          *ChannelModelPricing
	DefaultLongContextBasis ContextPricingBasis
	// APIs are the client APIs that admit this model in this group (V2).
	APIs []string
	// LongContextBasis 多档时的计价基准（整单 / 仅超出部分），单档为空。
	LongContextBasis ContextPricingBasis
	// TimePricing 计费会生效的分时倍率时段；无分时为 nil。
	TimePricing *TimePricingSchedule
}

// PlazaGroup 模型广场中以分组为顶层的条目。
//
// Models 只包含本组可用且有报价的模型，Composite 分组保留具体平台。
type PlazaGroup struct {
	ID                 int64
	Name               string
	Description        string
	I18n               GroupI18n
	Platform           string
	SubscriptionType   string
	RateMultiplier     float64
	PeakRateEnabled    bool
	PeakStart          string
	PeakEnd            string
	PeakRateMultiplier float64
	IsExclusive        bool
	// 图片按次实付倍率：ImageRateIndependent 为 true 时，图片计费模型的实付
	// = 档位价 × ImageRateMultiplier，不乘分组/用户专属倍率（与计费口径一致）。
	ImageRateIndependent bool
	ImageRateMultiplier  float64
	// 视频独立倍率与图片独立倍率分别配置，开启时覆盖分组/用户专属倍率。
	VideoRateIndependent bool
	VideoRateMultiplier  float64
	// LongContextPricingEnabled 分组是否按上下文长度应用阶梯价；关闭时模型展示的是最低档。
	LongContextPricingEnabled bool
	// StreamOnly and Client restrict how the group can be called.
	StreamOnly bool
	Client     string
	Models     []PlazaModel
}

// ModelPlazaService 聚合模型广场数据。
//
// 模型枚举取网关账号目录与适用价卡的交集；token 模型的展示单价与阶梯由 BillingService 的阶梯表
// 查询给出（与扣费走同一条解析链与计费函数），图片/按次模型沿用渠道/分组档位价。
type ModelPlazaService struct {
	channelRepo    ChannelRepository
	groupRepo      GroupRepository
	pricingService *PricingService
	billingService *BillingService
	resolver       *ModelPricingResolver
	gatewayService *GatewayService
}

// NewModelPlazaService 创建模型广场服务。
func NewModelPlazaService(
	channelRepo ChannelRepository,
	groupRepo GroupRepository,
	pricingService *PricingService,
	billingService *BillingService,
	resolver *ModelPricingResolver,
	gatewayService *GatewayService,
) *ModelPlazaService {
	return &ModelPlazaService{
		channelRepo:    channelRepo,
		groupRepo:      groupRepo,
		pricingService: pricingService,
		billingService: billingService,
		resolver:       resolver,
		gatewayService: gatewayService,
	}
}

// ListGroups 保留原有的分组视图及官方参考价。
func (s *ModelPlazaService) ListGroups(ctx context.Context) ([]PlazaGroup, error) {
	return s.ListGroupsForMode(ctx, ModelPlazaModeV1)
}

// ListGroupsForMode 返回模型广场数据：每个活跃分组附带其可用模型与定价。
//
// 按组取可调度账号支持的模型，开启「限制模型」才要求命中渠道价卡，否则逐模型补价：
//   - 渠道按 lower(name) 排序后遍历，保证同名模型去重结果确定；
//   - 普通分组按平台隔离，复合组按具体平台和模型名去重；
//   - token 模型的单价与阶梯按实收口径合成（见 ResolveContextPricingSchedule），
//     图片计费模型的档位价按实收口径合成（见 plazaImageDisplayPricing）；
//   - V1 附带官方参考价（查不到为 nil），V2 仅合成实收价；
//   - 只返回 Models 非空的分组；分组按 RateMultiplier 升序（同倍率按名称），
//     组内模型按名称排序。
//
// 可见性过滤（专属分组）不在此层做，由 handler 按登录态裁剪。
func (s *ModelPlazaService) ListGroupsForMode(ctx context.Context, mode string) ([]PlazaGroup, error) {
	channels, err := s.channelRepo.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	groups, err := s.groupRepo.ListActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active groups: %w", err)
	}

	sort.SliceStable(channels, func(i, j int) bool {
		return strings.ToLower(channels[i].Name) < strings.ToLower(channels[j].Name)
	})

	byGroup := make(map[int64][]*Channel)
	for i := range channels {
		ch := &channels[i]
		// Keep disabled bindings distinct from groups with no channel.
		for _, id := range ch.GroupIDs {
			byGroup[id] = append(byGroup[id], ch)
		}
	}

	ids := make([]int64, 0, len(groups))
	for i := range groups {
		ids = append(ids, groups[i].ID)
	}
	if len(ids) == 0 {
		return []PlazaGroup{}, nil
	}
	// A failed or partial catalog read must never turn a price card into
	// evidence of account support. Read all affected groups in one batch.
	accounts, err := s.plazaAccounts(ctx, ids)
	if err != nil {
		return nil, err
	}

	officialMemo := make(map[string]*PlazaOfficialPricing)
	defaults := make(plazaDefaultPrices)
	facts := make(map[string]ModelFacts)
	out := make([]PlazaGroup, 0, len(ids))
	for i := range groups {
		g := &groups[i]
		if len(accounts[g.ID]) == 0 {
			continue
		}
		models := s.pricedGroupModels(ctx, g, byGroup[g.ID], accounts[g.ID], nil, defaults)
		if len(models) == 0 {
			continue
		}
		if mode != ModelPlazaModeV2 {
			for j := range models {
				models[j].OfficialPricing = s.lookupOfficialPricing(ctx, models[j].Name, officialMemo)
			}
		} else {
			for j := range models {
				models[j].APIs = plazaModelAPIs(g, &models[j], s.modelFacts(models[j].Name, facts))
			}
		}
		out = append(out, PlazaGroup{
			Models:                    models,
			ID:                        g.ID,
			Name:                      g.Name,
			Description:               g.Description,
			I18n:                      g.I18n,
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
			Client:                    plazaGroupClient(g),
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RateMultiplier != out[j].RateMultiplier {
			return out[i].RateMultiplier < out[j].RateMultiplier
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (s *ModelPlazaService) modelFacts(name string, memo map[string]ModelFacts) ModelFacts {
	facts, ok := memo[name]
	if !ok {
		facts = s.pricingService.ModelFacts(name)
		memo[name] = facts
	}
	return facts
}

// VisibleFacts describes the given public model IDs. Independent scores are
// optional, and their source is returned only with them.
func (s *ModelPlazaService) VisibleFacts(names []string, scores bool) (map[string]*ModelFacts, *ModelScoreSource) {
	out := make(map[string]*ModelFacts, len(names))
	var source *ModelScoreSource
	for _, name := range names {
		if _, done := out[name]; done {
			continue
		}
		facts := s.pricingService.ModelFacts(name)
		if !scores {
			facts.Scores = nil
		}
		if len(facts.Scores) > 0 && source == nil {
			value := s.pricingService.BenchmarkSource()
			source = &value
		}
		if !facts.empty() {
			out[name] = &facts
		}
	}
	return out, source
}

func (s *ModelPlazaService) plazaAccounts(ctx context.Context, ids []int64) (map[int64][]Account, error) {
	if s.gatewayService == nil {
		return nil, fmt.Errorf("model plaza account catalog is unavailable")
	}
	reader, ok := s.gatewayService.accountRepo.(interface {
		ListSchedulableModelCatalogByGroupIDs(context.Context, []int64) (map[int64][]Account, error)
	})
	if !ok {
		return nil, fmt.Errorf("batched account model catalog is unavailable")
	}
	accounts, err := reader.ListSchedulableModelCatalogByGroupIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list account model catalog: %w", err)
	}
	return accounts, nil
}

// RestrictModels controls admission, not the source of a model's price.
// The status panel uses this same catalog, including group and user limits.
func (s *ModelPlazaService) pricedGroupModels(ctx context.Context, g *Group, channels []*Channel, accounts []Account, selected *PlazaPerformanceModel, defaults plazaDefaultPrices) []PlazaModel {
	seen := make(map[plazaModelKey]bool)
	var models []PlazaModel

	collect := func(ch *Channel) {
		if ch != nil && !ch.IsActive() {
			return
		}
		var prices, upstreamLimit *channelCache
		if ch != nil {
			prices = newEmptyChannelCache()
			expandPricingToCache(prices, ch, g.ID, g.Platform)
			if ch.RestrictModels && ch.BillingModelSource == BillingModelSourceUpstream {
				upstreamLimit = prices
			}
		}
		catalog := plazaAccountModels(g, accounts, upstreamLimit)
		add := func(platform, name string) {
			name = strings.TrimSpace(name)
			if selected != nil && (platform != selected.Platform || name != selected.Model) {
				return
			}
			key := plazaModelKey{platform, name}
			if name == "" || strings.Contains(name, "*") || seen[key] || !g.ModelAllowlist.Allows(name) {
				return
			}
			target := key
			if mapped := channelMappedTargetForPlaza(ch, platform, name); mapped != "" {
				target.name = mapped
			}
			if ch != nil && ch.RestrictModels && upstreamLimit == nil {
				restrictedName := billingModelForRestriction(ch.BillingModelSource, name, target.name)
				if lookupChannelPriceRule(prices, g.ID, platform, restrictedName) == nil {
					return
				}
			}
			if !catalog.allows(g, target) {
				return
			}
			billingKey := catalog.billingKey(ch, key, target)
			if billingKey.name == "" {
				return
			}
			m, ok := s.plazaQuote(ctx, g, prices, key, billingKey, defaults)
			// OpenAI can retry billing with the public name when an account's
			// internal name has no price. Eligibility was checked above.
			if !ok && platform == PlatformOpenAI && billingKey != key {
				m, ok = s.plazaQuote(ctx, g, prices, key, key, defaults)
			}
			if !ok {
				return
			}
			// Only disclose operator-supplied metadata of the public model.
			// Mapped/internal model descriptions and identifiers stay private.
			m.Profile, m.Provider = s.pricingService.catalogProfile(name)
			if m.Profile != nil && m.Profile.Status == "hidden" {
				return
			}
			m.Name = name // Keep the public ID for display, permissions and metrics.
			seen[key] = true
			models = append(models, m)
		}
		if ch != nil {
			for _, price := range ch.ModelPricing {
				if isPlatformPricingMatch(g.Platform, price.Platform) {
					for _, name := range price.Models {
						add(price.Platform, name)
					}
				}
			}
		}
		// Global prices never supply model names. Use only concrete candidates
		// from the group and recheck mappings and account permissions above.
		for platform, names := range catalog.names {
			for name := range names {
				add(platform, name)
			}
			if ch != nil {
				for alias := range ch.ModelMapping[platform] {
					add(platform, alias)
				}
			}
			// A concrete group rate can name a model covered by an account
			// wildcard. It still has to pass all account and channel checks.
			if len(catalog.wildcards[platform]) > 0 {
				for _, card := range g.ModelPricing {
					if card.Platform == "" || card.Platform == PlatformComposite || card.Platform == platform {
						for _, name := range card.Models {
							add(platform, name)
						}
					}
				}
			}
			if g.ModelAllowlistEnabled() {
				for _, name := range g.ModelAllowlist.Models {
					add(platform, name)
				}
			}
		}
	}
	if len(channels) == 0 {
		collect(nil)
	}
	for _, ch := range channels {
		collect(ch)
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Name != models[j].Name {
			return models[i].Name < models[j].Name
		}
		return models[i].Platform < models[j].Platform
	})
	return models
}

// Resolve a price only after the account and (optional) channel allowlist
// admitted the model. A multiplier-only rule still needs a known base rate.
func (s *ModelPlazaService) plazaQuote(ctx context.Context, g *Group, prices *channelCache, requested, key plazaModelKey, defaults plazaDefaultPrices) (PlazaModel, bool) {
	m := PlazaModel{Name: key.name, Platform: key.platform}
	if prices != nil {
		m.Pricing = lookupChannelPriceRule(prices, g.ID, key.platform, key.name)
	}
	if m.Pricing == nil && !plazaImageAllowed(g, requested, key) {
		return PlazaModel{}, false
	}
	if !channelModelPricingHasExplicitRate(m.Pricing) {
		override := matchGroupModelPricingModeForPlatform(g, key.name, "", key.platform)
		if !channelModelPricingHasExplicitRate(override) {
			if card := s.pricingService.GetIdentifiedModelPricing(key.name); card != nil && card.operatorRule != nil {
				if card.operatorRule.err != nil || plazaHostedClaudeAlias(key) {
					return PlazaModel{}, false
				}
				m.TariffMode, m.PriceUnit = card.operatorRule.tariff.Mode, card.operatorRule.tariff.Unit
				m.TokenRates = publicTokenRates(card)
				if m.TariffMode == "rules" {
					m.PriceRules = card.operatorRule.publicRules(card.basePricing(), timezone.Now())
					_, m.LongContextBasis = card.operatorRule.displayPrices(card.basePricing())
				}
				previous := m.Pricing
				m.Pricing = catalogDisplayCard(card)
				if override != nil {
					previous = override
				} else if previous != nil {
					m.TimePricing = resolvedTimePricingSchedule(&ResolvedPricing{channelPricing: previous, Source: PricingSourceChannel})
				}
				if previous != nil && m.Pricing != nil {
					m.Pricing.ReasoningEffortMultipliers = reasoningEffortMultipliersFromPricing(previous)
				}
				if m.Pricing == nil {
					return PlazaModel{}, false
				}
				return m, true
			}
			base := s.plazaDefaultPrice(g, key, defaults)
			if base == nil {
				return PlazaModel{}, false
			}
			if m.Pricing == nil || s.resolver == nil {
				m.Pricing = base
			}
		}
	}
	s.fillDisplayPricing(ctx, &m, g)
	return m, channelModelPricingHasExplicitRate(m.Pricing)
}

// fillDisplayPricing 把模型的展示定价换成实收口径：
// token 模型取计费阶梯表（单价与档位均由真实计费函数得出），
// 图片/按次模型（或阶梯表不可用时）沿用渠道定价与分组图片档位价。
func (s *ModelPlazaService) fillDisplayPricing(ctx context.Context, m *PlazaModel, g *Group) {
	if groupPricing := matchGroupModelPricingModeForPlatform(g, m.Name, "", m.Platform); groupPricing != nil {
		m.Pricing = groupPricing
		// 分组模型级固定价就是实收价，不能再被分组图片兜底档位覆盖。
		// 否则模型广场会显示 image_price_1k/2k/4k，而实际按 model_pricing 扣费。
		if groupPricing.BillingMode == BillingModeImage || groupPricing.BillingMode == BillingModePerRequest || groupPricing.BillingMode == BillingModeVideo {
			return
		}
	}
	// A global image/video price has no channel entry to tell the token
	// resolver about its billing mode. Preserve per-image and per-second tiers.
	if m.Pricing != nil && (m.Pricing.BillingMode == BillingModeImage || m.Pricing.BillingMode == BillingModeVideo) {
		m.Pricing = plazaImageDisplayPricing(m.Pricing, g)
		return
	}
	if s.billingService != nil && s.resolver != nil {
		sched, err := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{
			Model:    m.Name,
			Group:    g,
			Platform: m.Platform,
		})
		if err == nil && sched != nil && len(sched.Tiers) > 0 {
			m.Pricing = plazaPricingFromSchedule(m.Pricing, sched)
			if len(sched.Tiers) > 1 {
				m.LongContextBasis = sched.Basis
			}
			m.TimePricing = sched.TimePricing
			return
		}
	}
	m.Pricing = plazaImageDisplayPricing(m.Pricing, g)
}

// plazaPricingFromSchedule 把阶梯表压成展示用的 ChannelModelPricing：
// 平价取首档单价，多档时 Intervals 逐档给出绝对单价；图片/按次字段沿用原始定价。
func plazaPricingFromSchedule(raw *ChannelModelPricing, sched *ContextPricingSchedule) *ChannelModelPricing {
	out := &ChannelModelPricing{BillingMode: BillingModeToken}
	if raw != nil {
		out.ImageMinimumCharge = raw.ImageMinimumCharge
		out.ImageInputPrice = raw.ImageInputPrice
		out.ImageOutputPrice = raw.ImageOutputPrice
		out.PerRequestPrice = raw.PerRequestPrice
		out.ReasoningEffortMultipliers = reasoningEffortMultipliersFromPricing(raw)
	}
	first := sched.Tiers[0]
	out.InputPrice = first.Input
	out.OutputPrice = first.Output
	out.CacheWritePrice = first.CacheWrite
	out.CacheWrite1hPrice = first.CacheWrite1h
	out.CacheWrite12hPrice = first.CacheWrite12h
	out.CacheReadPrice = first.CacheRead
	if len(sched.Tiers) > 1 {
		out.Intervals = plazaIntervalsFromTiers(sched.Tiers)
	}
	return out
}

func plazaIntervalsFromTiers(tiers []ContextPricingTier) []PricingInterval {
	intervals := make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		intervals = append(intervals, PricingInterval{
			MinTokens:          t.MinTokens,
			MaxTokens:          t.MaxTokens,
			TierLabel:          t.Label,
			InputPrice:         t.Input,
			OutputPrice:        t.Output,
			CacheWritePrice:    t.CacheWrite,
			CacheWrite1hPrice:  t.CacheWrite1h,
			CacheWrite12hPrice: t.CacheWrite12h,
			CacheReadPrice:     t.CacheRead,
			SortOrder:          i,
		})
	}
	return intervals
}

// plazaImageDisplayPricing 为图片计费模型合成展示定价，使档位价与实收口径一致：
//   - 1K/2K/4K 单价 = 分组图片价 > 渠道同档位价 > 渠道默认按次价；
//   - 8K 仅在分组图片价或渠道 8K 档位价显式配置时展示（不回落到渠道默认按次价）；
//   - 无价的档不展示；分组未配任何图片价或定价非图片模式时原样返回。
//
// 返回克隆，不修改入参（渠道定价指针指向缓存共享数据）。
func plazaImageDisplayPricing(p *ChannelModelPricing, g *Group) *ChannelModelPricing {
	if p == nil || g == nil || p.BillingMode != BillingModeImage {
		return p
	}
	if g.ImagePrice1K == nil && g.ImagePrice2K == nil && g.ImagePrice4K == nil && g.ImagePrice8K == nil {
		return p
	}
	channelExplicitTierPrice := func(label string) *float64 {
		for i := range p.Intervals {
			if p.Intervals[i].TierLabel == label && p.Intervals[i].PerRequestPrice != nil {
				return p.Intervals[i].PerRequestPrice
			}
		}
		return nil
	}
	channelTierPrice := func(label string) *float64 {
		if explicit := channelExplicitTierPrice(label); explicit != nil {
			return explicit
		}
		return p.PerRequestPrice
	}
	tiers := []struct {
		label            string
		groupPrice       *float64
		fallbackToPerReq bool
	}{
		{"1K", g.ImagePrice1K, true},
		{"2K", g.ImagePrice2K, true},
		{"4K", g.ImagePrice4K, true},
		{"8K", g.ImagePrice8K, false},
	}
	clone := *p
	clone.Intervals = make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		price := t.groupPrice
		if price == nil {
			if t.fallbackToPerReq {
				price = channelTierPrice(t.label)
			} else {
				price = channelExplicitTierPrice(t.label)
			}
		}
		if price == nil {
			continue
		}
		v := *price
		clone.Intervals = append(clone.Intervals, PricingInterval{
			TierLabel:       t.label,
			PerRequestPrice: &v,
			SortOrder:       i,
		})
	}
	return &clone
}

// lookupOfficialPricing 查询模型的官方参考价（与计费同源：LiteLLM → 内置兜底 → 模型策略），
// 带 memo 避免同名模型重复解析。官方阶梯按无分组、无渠道的口径查阶梯表。
// billingService 为 nil（测试场景）或查不到时返回 nil。
func (s *ModelPlazaService) lookupOfficialPricing(ctx context.Context, modelName string, memo map[string]*PlazaOfficialPricing) *PlazaOfficialPricing {
	if s.billingService == nil {
		return nil
	}
	if cached, ok := memo[modelName]; ok {
		return cached
	}
	// 广场兼容别名使用对应官方模型的参考价；客户价仍由原模型的分组/渠道配置决定。
	officialModel := modelName
	if strings.EqualFold(strings.TrimSpace(modelName), "deepseek-pro") {
		officialModel = "deepseek-v4-pro"
	}
	var result *PlazaOfficialPricing
	if mp, err := s.billingService.GetModelPricing(officialModel); err == nil && mp != nil && mp.operatorRule == nil {
		result = &PlazaOfficialPricing{
			Currency:        "USD",
			InputPrice:      nonZeroPtr(mp.InputPricePerToken),
			OutputPrice:     nonZeroPtr(mp.OutputPricePerToken),
			CacheWritePrice: nonZeroPtr(mp.CacheCreationPricePerToken),
			CacheReadPrice:  nonZeroPtr(mp.CacheReadPricePerToken),
		}
		if mp.domesticLedgerModel != "" {
			result.Currency = "CNY"
		}
		// 计费只在支持 5m/1h 分档时使用 1h 价，其余情况 1h 价对用户无意义。
		if mp.SupportsCacheBreakdown {
			result.CacheWrite1hPrice = nonZeroPtr(mp.CacheCreation1hPrice)
		}
		result.CacheWrite12hPrice = mp.CacheCreation12hPricePerToken
		if s.resolver != nil {
			sched, schedErr := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{Model: officialModel})
			if schedErr == nil && sched != nil && len(sched.Tiers) > 1 {
				result.Intervals = plazaIntervalsFromTiers(sched.Tiers)
			}
		}
		if result.InputPrice == nil && result.OutputPrice == nil && result.CacheWritePrice == nil &&
			result.CacheWrite1hPrice == nil && result.CacheWrite12hPrice == nil && result.CacheReadPrice == nil && len(result.Intervals) == 0 {
			result = nil
		}
	}
	memo[modelName] = result
	return result
}
