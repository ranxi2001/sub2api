package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

// Check the whole group before testing individual models, even for a composite
// group. A card with an explicit zero rate or a wildcard is still a rule.
func plazaHasChannelPrices(g *Group, channels []*Channel) bool {
	for _, ch := range channels {
		if !ch.IsActive() {
			continue
		}
		for _, card := range ch.ModelPricing {
			if isPlatformPricingMatch(g.Platform, card.Platform) && len(card.Models) > 0 {
				return true
			}
		}
	}
	return false
}

// Channel mapping controls the price lookup, never the public model ID.
// Upstream-priced and hosted accounts need one unambiguous billing target.
func (catalog plazaAccountCatalog) defaultBillingKey(ch *Channel, requested, target plazaModelKey) plazaModelKey {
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
