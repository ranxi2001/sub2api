package service

import (
	"context"
	"strings"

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

func (s *ModelPlazaService) plazaDefaultPrice(g *Group, key plazaModelKey, memo plazaDefaultPrices) *ChannelModelPricing {
	// Hosted upstreams do not bill a Claude alias at the public Claude price.
	if (IsCNProvider(key.platform) || IsOpenCodeGo(key.platform) || IsOllamaCloud(key.platform)) &&
		strings.Contains(strings.ToLower(key.name), "claude") {
		return nil
	}
	if key.platform == PlatformGrok && s.billingService != nil && strings.Contains(key.name, "video") {
		switch xai.DefaultModelMapping()[key.name] {
		case xai.DefaultImagineVideoModel, xai.DefaultImagineVideo15Model:
			model := xai.CanonicalImagineVideoModel(key.name)
			cfg := g.VideoPriceConfig()
			return plazaMediaPrice(BillingModeVideo, []string{VideoBillingResolution480P, VideoBillingResolution720P, VideoBillingResolution1080P}, func(label string) float64 {
				return s.billingService.getVideoUnitPrice(model, label, cfg)
			})
		}
	}
	if price, found := memo[key.name]; found {
		return price
	}
	price := s.lookupPlazaDefaultPrice(key.name)
	memo[key.name] = price
	return price
}

func (s *ModelPlazaService) lookupPlazaDefaultPrice(name string) *ChannelModelPricing {
	// GetModelPricing also guesses a family for unknown names. Only an
	// identified catalog entry or a known built-in price may create a card.
	base := s.pricingService.GetIdentifiedModelPricing(name)
	_, grokImage := getDefaultGrokImagineImagePrice(name, ImageBillingSize1K)
	if grokImage || (base != nil && base.OutputCostPerImage > 0 && (base.TokenPricingAbsent || base.Mode == "image_generation")) {
		if s.billingService == nil {
			return synthesizePricingFromLiteLLM(base, &ChannelModelPricing{BillingMode: BillingModeImage})
		}
		return plazaMediaPrice(BillingModeImage, []string{ImageBillingSize1K, ImageBillingSize2K, ImageBillingSize4K}, func(label string) float64 {
			return s.billingService.getDefaultImagePrice(name, label)
		})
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

// FillVisibleDefaultPricing runs after group visibility is known. A request
// caches both hits and misses by public model and platform. No mapped name,
// group multiplier or channel rule enters this independent price lookup.
func (s *ModelPlazaService) FillVisibleDefaultPricing(ctx context.Context, groups []PlazaGroup, denied map[int64][]string) {
	if s == nil || s.billingService == nil {
		return
	}
	type quote struct {
		pricing *ChannelModelPricing
		basis   ContextPricingBasis
	}
	memo := make(map[plazaModelKey]quote)
	bases := make(plazaDefaultPrices)
	resolver := NewModelPricingResolver(nil, s.billingService)
	for _, group := range groups {
		for i := range group.Models {
			m := &group.Models[i]
			if UserGroupDeniesModel(denied[group.ID], m.Name) {
				continue
			}
			key := plazaModelKey{platform: m.Platform, name: m.Name}
			q, ok := memo[key]
			if !ok {
				q.pricing, q.basis = s.publicDefaultPricing(ctx, key, resolver, bases)
				memo[key] = q
			}
			m.DefaultPricing, m.DefaultLongContextBasis = q.pricing, q.basis
		}
	}
}

func (s *ModelPlazaService) publicDefaultPricing(ctx context.Context, key plazaModelKey, resolver *ModelPricingResolver, bases plazaDefaultPrices) (*ChannelModelPricing, ContextPricingBasis) {
	// GPT-6 is the second public spelling of Astra. A minimal installation
	// with no external catalog has only the canonical built-in price.
	if key.platform == PlatformOpenAI && strings.EqualFold(key.name, "gpt-6") && s.pricingService.GetIdentifiedModelPricing(key.name) == nil {
		key.name = normalizeModelNameForPricing("gpt-6")
	}
	base := s.plazaDefaultPrice(nil, key, bases)
	if base == nil {
		return nil, ""
	}
	var basis ContextPricingBasis
	if base.BillingMode == BillingModeToken {
		// An absent group selects the configured global schedule, including
		// cache prices and long-context tiers, even for a flat-rate group.
		schedule, err := s.billingService.ResolveContextPricingSchedule(ctx, resolver, ContextPricingScheduleInput{Model: key.name, Platform: key.platform})
		if err != nil || schedule == nil || len(schedule.Tiers) == 0 {
			return nil, ""
		}
		base = plazaPricingFromSchedule(base, schedule)
		if len(schedule.Tiers) > 1 {
			basis = schedule.Basis
		}
	}
	if !channelModelPricingHasExplicitRate(base) {
		return nil, ""
	}
	return base, basis
}
