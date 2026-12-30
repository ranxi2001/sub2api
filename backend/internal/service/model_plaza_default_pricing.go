package service

import (
	"context"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

// Channel mapping controls the price lookup, never the public model ID.
// Upstream-priced and hosted accounts need one unambiguous billing target.
func (catalog plazaAccountCatalog) billingKey(ch *Channel, requested, target plazaModelKey) plazaModelKey {
	if ch != nil {
		switch ch.BillingModelSource {
		case BillingModelSourceRequested:
			return requested
		case BillingModelSourceChannelMapped, "":
			if target != requested {
				return target
			}
		}
	}
	if (ch != nil && ch.BillingModelSource == BillingModelSourceUpstream) || target.platform == PlatformOpenAI ||
		IsCNProvider(target.platform) || IsOpenCodeGo(target.platform) || IsOllamaCloud(target.platform) {
		target.name = catalog.upstream[target]
	}
	return target
}

func plazaImageAllowed(g *Group, requested, billing plazaModelKey) bool {
	if g.AllowImageGeneration {
		return true
	}
	if GeminiImageGenerationDenied(g, nil, requested.name, billing.name) {
		return false
	}
	return !isOpenAIImageGenerationModel(requested.name) && !isOpenAIImageGenerationModel(billing.name)
}

// Request-local cache of global prices (including misses). Never cache group
// overrides, account availability, personal rates or computed context tiers here.
type plazaDefaultPrices map[string]*ChannelModelPricing

// Hosted upstreams do not bill a Claude alias at the public Claude price.
func plazaHostedClaudeAlias(key plazaModelKey) bool {
	return (IsCNProvider(key.platform) || IsOpenCodeGo(key.platform) || IsOllamaCloud(key.platform)) &&
		strings.Contains(strings.ToLower(key.name), "claude")
}

func (s *ModelPlazaService) plazaDefaultPrice(ctx context.Context, g *Group, key plazaModelKey, memo plazaDefaultPrices) *ChannelModelPricing {
	if plazaHostedClaudeAlias(key) {
		return nil
	}
	if video := s.plazaVideoDefault(ctx, g, key); video != nil {
		return video
	}
	price, found := memo[key.name]
	if !found {
		price = s.lookupPlazaDefaultPrice(key.name)
		memo[key.name] = price
	}
	if price != nil && price.BillingMode == BillingModeImage && s.billingService != nil {
		return plazaMediaPrice(BillingModeImage, []string{ImageBillingSize1K, ImageBillingSize2K, ImageBillingSize4K}, func(label string) float64 {
			return s.billingService.getSettledImageUnitPrice(ctx, key.name, label, nil)
		})
	}
	if price != nil && price.BillingMode == BillingModeToken && s.billingService.BillingSettlement(ctx).Currency == "CNY" {
		factor := s.billingService.SettlePrice(ctx, 1, s.billingService.CatalogPriceCurrency(key.name))
		if factor != 1 {
			settled := price.Clone()
			scalePlazaCard(&settled, factor)
			return &settled
		}
	}
	return price
}

func (s *ModelPlazaService) plazaVideoDefault(ctx context.Context, g *Group, key plazaModelKey) *ChannelModelPricing {
	if key.platform == PlatformGrok && s.billingService != nil && strings.Contains(key.name, "video") {
		switch xai.DefaultModelMapping()[key.name] {
		case xai.DefaultImagineVideoModel, xai.DefaultImagineVideo15Model:
			model := xai.CanonicalImagineVideoModel(key.name)
			cfg := g.VideoPriceConfig()
			return plazaMediaPrice(BillingModeVideo, []string{VideoBillingResolution480P, VideoBillingResolution720P, VideoBillingResolution1080P}, func(label string) float64 {
				// Without a group, this is the original vendor price, not a wallet quote.
				if g == nil {
					return s.billingService.getVideoUnitPrice(model, label, nil)
				}
				return s.billingService.getSettledVideoUnitPrice(ctx, model, label, cfg)
			})
		}
	}
	return nil
}

func (s *ModelPlazaService) plazaImageDefault(name string, base *LiteLLMModelPricing) *ChannelModelPricing {
	_, grokImage := getDefaultGrokImagineImagePrice(name, ImageBillingSize1K)
	if grokImage || (base != nil && base.OutputCostPerImage > 0 && (base.TokenPricingAbsent || base.Mode == "image_generation")) {
		if s.billingService == nil {
			return synthesizePricingFromLiteLLM(base, &ChannelModelPricing{BillingMode: BillingModeImage})
		}
		return plazaMediaPrice(BillingModeImage, []string{ImageBillingSize1K, ImageBillingSize2K, ImageBillingSize4K}, func(label string) float64 {
			return s.billingService.getDefaultImagePrice(name, label)
		})
	}
	return nil
}

func (s *ModelPlazaService) lookupPlazaDefaultPrice(name string) *ChannelModelPricing {
	// GetModelPricing also guesses a family for unknown names. Only an
	// identified catalog entry or a known built-in price may create a card.
	base := s.pricingService.GetIdentifiedModelPricing(name)
	if image := s.plazaImageDefault(name, base); image != nil {
		return image
	}
	if base != nil && !base.TokenPricingAbsent {
		if base.InputCostPerToken <= 0 && base.OutputCostPerToken <= 0 && base.OutputCostPerImageToken <= 0 {
			return nil
		}
		return synthesizePricingFromLiteLLM(base, &ChannelModelPricing{BillingMode: BillingModeToken})
	}
	if s.billingService.HasIdentifiedPositiveTokenPricing(name) {
		// fillDisplayPricing resolves the actual unscaled billing schedule.
		return &ChannelModelPricing{BillingMode: BillingModeToken}
	}
	if stripped, ok := normalizePricingModelNameForLookup(name); ok && s.billingService.HasIdentifiedPositiveTokenPricing(stripped) {
		return &ChannelModelPricing{BillingMode: BillingModeToken}
	}
	return nil
}

func plazaMediaPrice(mode BillingMode, labels []string, price func(string) float64) *ChannelModelPricing {
	card := &ChannelModelPricing{BillingMode: mode}
	for i, label := range labels {
		v := price(label)
		card.Intervals = append(card.Intervals, PricingInterval{TierLabel: label, PerRequestPrice: &v, SortOrder: i})
	}
	card.PerRequestPrice = card.Intervals[0].PerRequestPrice
	return card
}

// FillVisibleDefaultPricing fills public catalog prices after model visibility
// is known. No mapped name, group multiplier or channel rule enters this lookup.
func (s *ModelPlazaService) FillVisibleDefaultPricing(ctx context.Context, groups []PlazaGroup, denied map[int64][]string) {
	s.fillVisibleOriginalPricing(ctx, groups, denied, false)
}

// FillVisibleTariffPricing adds the original dynamic tariffs to the classic view.
func (s *ModelPlazaService) FillVisibleTariffPricing(ctx context.Context, groups []PlazaGroup, denied map[int64][]string) {
	s.fillVisibleOriginalPricing(ctx, groups, denied, true)
}

func (s *ModelPlazaService) fillVisibleOriginalPricing(ctx context.Context, groups []PlazaGroup, denied map[int64][]string, dynamicOnly bool) {
	if s == nil || s.billingService == nil {
		return
	}
	ctx = s.plazaPricingContext(ctx)
	at := plazaPricingTime(ctx)
	memo := make(map[plazaModelKey]plazaOriginalPrice)
	resolver := NewModelPricingResolver(nil, s.billingService)
	for _, group := range groups {
		if ctx.Err() != nil {
			return
		}
		for i := range group.Models {
			m := &group.Models[i]
			if UserGroupDeniesModel(denied[group.ID], m.Name) {
				continue
			}
			key := plazaModelKey{platform: m.Platform, name: m.Name}
			q, ok := memo[key]
			if !ok {
				q = s.plazaOriginalPricing(key, resolver, at, dynamicOnly)
				memo[key] = q
			}
			m.DefaultPricing, m.DefaultLongContextBasis, m.DefaultTokenRates = q.pricing, q.basis, q.rates
			m.DefaultPriceRules, m.DefaultExpressionPricing = q.rules, q.expression
			m.DefaultPriceCurrency, m.DefaultPriceUnit = q.currency, q.unit
		}
	}
}

type plazaOriginalPrice struct {
	rates      *PlazaTokenRates
	pricing    *ChannelModelPricing
	basis      ContextPricingBasis
	rules      *PlazaPriceRules
	expression *PlazaExpressionPricing
	currency   string
	unit       string
}

func (s *ModelPlazaService) plazaOriginalPricing(key plazaModelKey, resolver *ModelPricingResolver, at time.Time, dynamicOnly bool) plazaOriginalPrice {
	var q plazaOriginalPrice
	if plazaHostedClaudeAlias(key) {
		return q
	}
	card := s.pricingService.GetIdentifiedModelPricing(key.name)
	if card != nil && card.operatorRule != nil && card.operatorRule.err == nil {
		rule := card.operatorRule
		switch rule.tariff.Mode {
		case "rules":
			q.rules = rule.publicRules(card.basePricing(), at)
		case "expression":
			q.expression = rule.publicExpression(card.basePricing(), at)
		}
		q.unit = rule.tariff.Unit
	}
	if dynamicOnly && q.rules == nil && q.expression == nil {
		return plazaOriginalPrice{}
	}
	q.pricing, q.basis, q.currency = s.publicDefaultPricing(key, resolver, at)
	if q.pricing != nil && q.pricing.BillingMode == BillingModeToken {
		q.rates = publicTokenRates(card)
	}
	return q
}

func (s *ModelPlazaService) publicDefaultPricing(key plazaModelKey, resolver *ModelPricingResolver, at time.Time) (*ChannelModelPricing, ContextPricingBasis, string) {
	name := strings.ToLower(strings.TrimSpace(key.name))
	// Keep the media schedule in sync with ordinary group quotes. Token
	// defaults below are independent of all group and channel overrides.
	if video := s.plazaVideoDefault(context.Background(), nil, key); video != nil {
		return video, "", "USD"
	}
	catalog := s.pricingService.GetIdentifiedModelPricing(name)
	if catalog != nil && catalog.operatorRule != nil {
		if catalog.operatorRule.err != nil {
			return nil, "", ""
		}
		switch catalog.operatorRule.tariff.Mode {
		case "expression":
			return nil, "", catalog.OriginalCurrency()
		case "rules":
			card, basis := catalog.operatorRule.displayPrices(catalog.basePricing())
			return card, basis, catalog.OriginalCurrency()
		}
		return catalogDisplayCard(catalog), "", catalog.OriginalCurrency()
	}
	if image := s.plazaImageDefault(name, catalog); image != nil {
		_, currency := s.billingService.defaultImageUnitPrice(name, ImageBillingSize1K)
		return image, "", currency
	}

	// Never re-enter fuzzy family matching after identifying a public ID.
	// Pin the same base for every probe, including cache and context tiers.
	if key.platform == PlatformOpenAI && name == "gpt-6" && catalog == nil {
		name = normalizeModelNameForPricing(name)
	}
	billing := s.billingService
	price, err := billing.getModelPricingAtOnce(name, at, true)
	if err != nil {
		if stripped, ok := normalizePricingModelNameForLookup(name); ok {
			name = stripped
			price, err = billing.getModelPricingAtOnce(name, at, true)
		}
	}
	// For an exact domestic model, mirror the ledger's precedence over the
	// international fallback. Tagged Ollama SKUs keep their existing price path.
	if domestic := billing.domesticFallbackPrices[name]; catalog == nil && domestic != nil && name == strings.ToLower(strings.TrimSpace(key.name)) {
		price = billing.applyModelSpecificPricingPolicyEx(name, domestic, true, at)
	} else if err != nil {
		return nil, "", ""
	}
	if price.InputPricePerToken <= 0 && price.OutputPricePerToken <= 0 && price.ImageInputPricePerToken <= 0 && price.ImageOutputPricePerToken <= 0 {
		return nil, "", ""
	}
	currency := catalogOriginalCurrency(price.OriginalCurrency(), price.domesticLedgerModel)
	resolved := &ResolvedPricing{Mode: BillingModeToken, BasePricing: price, longContextPricingEnabled: true}
	schedule, err := billing.plazaOriginalTokenSchedule(resolver, resolved, name)
	if err != nil || len(schedule.Tiers) == 0 {
		return nil, "", ""
	}
	card := plazaPricingFromSchedule(nil, schedule)
	card.ImageInputPrice = nonZeroPtr(price.ImageInputPricePerToken)
	card.ImageOutputPrice = nonZeroPtr(price.ImageOutputPricePerToken)
	if !channelModelPricingHasExplicitRate(card) {
		return nil, "", ""
	}
	if len(schedule.Tiers) > 1 {
		return card, schedule.Basis, currency
	}
	return card, "", currency
}

func (s *BillingService) plazaOriginalTokenSchedule(resolver *ModelPricingResolver, resolved *ResolvedPricing, name string) (*ContextPricingSchedule, error) {
	return probeContextSchedule(s.contextPricingBreakpoints(resolver, resolved, name), resolved, func(tokens UsageTokens) (*CostBreakdown, error) {
		return s.computeTokenBreakdown(resolved.BasePricing, tokens, 1, "", true), nil
	})
}

// Catalog expressions are private. The public mode indicates a variable
// amount, with no fabricated per-token rate or formula in the response.
// Visual rules are public, because they are a price list.
func catalogDisplayCard(p *LiteLLMModelPricing) *ChannelModelPricing {
	if p == nil || p.operatorRule == nil || p.operatorRule.err != nil {
		return nil
	}
	t := p.operatorRule.tariff
	if t.Mode == "per_request" {
		return &ChannelModelPricing{BillingMode: BillingModePerRequest, PerRequestPrice: t.PerRequest}
	}
	if t.Mode == "expression" {
		return &ChannelModelPricing{BillingMode: BillingModeToken}
	}
	if t.Mode == "rules" {
		card, _ := p.operatorRule.displayPrices(p.basePricing())
		return card
	}
	in, out := p.InputCostPerToken, p.OutputCostPerToken
	read, write := p.CacheReadInputTokenCost, p.CacheCreationInputTokenCost
	return &ChannelModelPricing{
		BillingMode: BillingModeToken,
		InputPrice:  &in, OutputPrice: &out,
		CacheReadPrice: &read, CacheWritePrice: &write,
		CacheWrite1hPrice:  explicitTokenUnit(t.Write1h),
		CacheWrite12hPrice: explicitTokenUnit(t.Write12h),
		ImageInputPrice:    explicitTokenUnit(t.ImageInput), ImageOutputPrice: explicitTokenUnit(t.ImageOutput),
	}
}

// PlazaTokenRates contains only the extra, explicitly advertised per-token
// amounts. A non-nil empty object means ordinary reads and writes, without
// inferring a duration from a platform name. Do not serialize CatalogTariff.
type PlazaTokenRates struct {
	Write5m     *float64 `json:"write_5m,omitempty"`
	Write30m    *float64 `json:"write_30m,omitempty"`
	Write1h     *float64 `json:"write_1h,omitempty"`
	Write12h    *float64 `json:"write_12h,omitempty"`
	ImageCached *float64 `json:"image_cached,omitempty"`
	AudioInput  *float64 `json:"audio_input,omitempty"`
	AudioCached *float64 `json:"audio_cached,omitempty"`
	AudioOutput *float64 `json:"audio_output,omitempty"`
	Storage     *float64 `json:"storage_per_hour,omitempty"`
}

func explicitTokenUnit(price *float64) *float64 {
	if price == nil {
		return nil
	}
	unit := *price / 1e6
	return &unit
}

func publicTokenRates(card *LiteLLMModelPricing) *PlazaTokenRates {
	if card == nil || card.operatorRule == nil || card.operatorRule.err != nil {
		return nil
	}
	switch card.operatorRule.tariff.Mode {
	case "rules":
		return card.operatorRule.displayRates()
	case "token":
		return card.operatorRule.tariff.publicRates()
	}
	return nil
}

// basePricing is the card's own price without any rule.
func (p *LiteLLMModelPricing) basePricing() *ModelPricing {
	return &ModelPricing{
		InputPricePerToken: p.InputCostPerToken, OutputPricePerToken: p.OutputCostPerToken,
		CacheReadPricePerToken: p.CacheReadInputTokenCost, CacheCreationPricePerToken: p.CacheCreationInputTokenCost,
	}
}

func (t *CatalogTariff) publicRates() *PlazaTokenRates {
	return &PlazaTokenRates{
		Write5m: explicitTokenUnit(t.Write5m), Write30m: explicitTokenUnit(t.Write30m),
		Write1h: explicitTokenUnit(t.Write1h), Write12h: explicitTokenUnit(t.Write12h),
		ImageCached: explicitTokenUnit(t.ImageCached), AudioInput: explicitTokenUnit(t.AudioInput),
		AudioCached: explicitTokenUnit(t.AudioCached), AudioOutput: explicitTokenUnit(t.AudioOutput),
		Storage: explicitTokenUnit(t.Storage),
	}
}
