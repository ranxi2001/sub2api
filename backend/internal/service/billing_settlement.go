package service

import (
	"context"
	"math"
	"strings"
)

type billingSettlementProvider interface {
	GetBillingSettlement(context.Context) BillingSettlementConfig
}

type billingSettlementContextKey struct{}

// SetBillingSettlementProvider attaches the system settings before serving requests.
func (s *BillingService) SetBillingSettlementProvider(provider billingSettlementProvider) {
	s.settlementProvider = provider
}

// BillingSettlement uses a frozen policy when the caller prices or completes a task.
func (s *BillingService) BillingSettlement(ctx context.Context) BillingSettlementConfig {
	if ctx != nil {
		if snapshot, ok := ctx.Value(billingSettlementContextKey{}).(BillingSettlementConfig); ok {
			return snapshot
		}
	} else {
		ctx = context.Background()
	}
	if s != nil && s.settlementProvider != nil {
		return s.settlementProvider.GetBillingSettlement(ctx)
	}
	return BillingSettlementConfig{Currency: "USD"}
}

func withBillingSettlement(ctx context.Context, cfg BillingSettlementConfig) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, billingSettlementContextKey{}, cfg)
}

// WithBillingSettlement fixes the exchange policy for the lifetime of a request.
func (s *BillingService) WithBillingSettlement(ctx context.Context) context.Context {
	if s == nil || s.settlementProvider == nil {
		return ctx
	}
	if ctx != nil {
		if _, ok := ctx.Value(billingSettlementContextKey{}).(BillingSettlementConfig); ok {
			return ctx
		}
	}
	return withBillingSettlement(ctx, s.BillingSettlement(ctx))
}

func (s *GatewayService) WithBillingSettlement(ctx context.Context) context.Context {
	if s == nil {
		return ctx
	}
	return s.billingService.WithBillingSettlement(ctx)
}

func (s *OpenAIGatewayService) WithBillingSettlement(ctx context.Context) context.Context {
	if s == nil {
		return ctx
	}
	return s.billingService.WithBillingSettlement(ctx)
}

func settlementFactor(cfg BillingSettlementConfig, currency string) float64 {
	if cfg.Currency == "CNY" && currency == "USD" && cfg.USDToCNYRate > 0 && !math.IsInf(cfg.USDToCNYRate, 0) {
		return cfg.USDToCNYRate
	}
	return 1
}

// SettlePrice converts source-currency prices to the wallet unit. Operator rates
// without a source currency are already in the wallet unit.
func (s *BillingService) SettlePrice(ctx context.Context, amount float64, currency string) float64 {
	if currency != "USD" || amount == 0 {
		return amount
	}
	return amount * settlementFactor(s.BillingSettlement(ctx), currency)
}

func catalogOriginalCurrency(explicit, domestic string) string {
	if explicit == "USD" || explicit == "CNY" {
		return explicit
	}
	if domestic != "" {
		return "CNY"
	}
	return "USD"
}

// OriginalCurrency is the denomination of the source card, before wallet settlement.
func (p *LiteLLMModelPricing) OriginalCurrency() string {
	if p == nil {
		return "USD"
	}
	return catalogOriginalCurrency(p.sourceCurrency, p.domesticLedgerModel)
}

func (p *ModelPricing) OriginalCurrency() string {
	if p == nil {
		return ""
	}
	return p.sourceCurrency
}

// CatalogPriceCurrency reports the original currency of a model's resolved card.
func (s *BillingService) CatalogPriceCurrency(model string) string {
	if s != nil {
		if s.pricingService != nil {
			if pricing := s.pricingService.GetIdentifiedModelPricing(model); pricing != nil {
				return pricing.OriginalCurrency()
			}
		}
		if pricing, err := s.GetModelPricing(model); err == nil {
			return pricing.sourceCurrency
		}
	}
	return "USD"
}

func catalogCurrencyInput(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// QuoteCatalogPrice evaluates the draft in its original denomination, then
// quotes every monetary value in the same unit used for charging the wallet.
func (s *BillingService) QuoteCatalogPrice(ctx context.Context, in CatalogQuoteInput) (CatalogQuote, error) {
	quote, err := QuoteCatalogPrice(in)
	if err != nil {
		return quote, err
	}
	settings := s.BillingSettlement(ctx)
	if settings.Currency != "CNY" {
		return quote, nil
	}
	quote.Currency = "CNY"
	m := settlementFactor(settings, quote.SourceCurrency)
	quote.Amount *= m
	quote.Base *= m
	quote.Storage *= m
	for i := range quote.Compare {
		quote.Compare[i].Amount *= m
	}
	for i := range quote.Steps {
		step := &quote.Steps[i]
		step.Amount *= m
		if step.Kind == "fee" || step.Kind == "min_charge" {
			step.Value *= m
		}
	}
	return quote, nil
}

// With explicit group or channel rates, the price card can mix new wallet
// rates and inherited foreign rates. Convert the inherited card before any
// overrides are applied, including optional interval fields and explicit zeroes.
func (s *BillingService) settleInheritedTokenPricing(ctx context.Context, base *ModelPricing, override *ChannelModelPricing) *ModelPricing {
	if base == nil || !channelModelPricingHasExplicitRate(override) {
		return base
	}
	m := settlementFactor(s.BillingSettlement(ctx), base.sourceCurrency)
	if m == 1 {
		return base
	}
	p := *base
	p.sourceCurrency = ""
	p.InputPricePerToken *= m
	p.InputPricePerTokenPriority *= m
	p.OutputPricePerToken *= m
	p.OutputPricePerTokenPriority *= m
	p.CacheCreationPricePerToken *= m
	p.CacheCreationPricePerTokenPriority *= m
	p.CacheReadPricePerToken *= m
	p.CacheReadPricePerTokenPriority *= m
	p.CacheCreation5mPrice *= m
	p.CacheCreation1hPrice *= m
	p.ImageInputPricePerToken *= m
	p.ImageCacheReadPricePerToken *= m
	p.ImageOutputPricePerToken *= m
	if p.CacheCreation12hPricePerToken != nil {
		price := *p.CacheCreation12hPricePerToken * m
		p.CacheCreation12hPricePerToken = &price
	}
	return &p
}

func (s *BillingService) settledResolvedPricing(ctx context.Context, resolved *ResolvedPricing, resolver *ModelPricingResolver) *ResolvedPricing {
	if resolved == nil || resolved.channelPricing == nil {
		return resolved
	}
	native := resolved.catalogBasePricing
	base := s.settleInheritedTokenPricing(ctx, native, resolved.channelPricing)
	if base == native {
		return resolved
	}
	settled := *resolved
	settled.BasePricing = base
	resolver.applyTokenOverrides(settled.channelPricing, &settled)
	return &settled
}

func (s *BillingService) getSettledVideoUnitPrice(ctx context.Context, model, resolution string, cfg *VideoPriceConfig) float64 {
	price, currency := s.videoUnitPrice(model, resolution, cfg)
	return s.SettlePrice(ctx, price, currency)
}

// getImageUnitPrice 获取图片单价
func (s *BillingService) getSettledImageUnitPrice(ctx context.Context, model string, imageSize string, groupConfig *ImagePriceConfig) float64 {
	// 优先使用分组配置的价格
	if groupConfig != nil {
		switch imageSize {
		case "1K":
			if groupConfig.Price1K != nil {
				return *groupConfig.Price1K
			}
		case "2K":
			if groupConfig.Price2K != nil {
				return *groupConfig.Price2K
			}
		case "4K":
			if groupConfig.Price4K != nil {
				return *groupConfig.Price4K
			}
		case "8K":
			if groupConfig.Price8K != nil {
				return *groupConfig.Price8K
			}
		}
	}

	// 回退到 LiteLLM 默认价格
	price, currency := s.defaultImageUnitPrice(model, imageSize)
	return s.SettlePrice(ctx, price, currency)
}

func (s *BillingService) getVideoUnitPrice(model string, resolution string, groupConfig *VideoPriceConfig) float64 {
	price, _ := s.videoUnitPrice(model, resolution, groupConfig)
	return price
}

func (s *BillingService) videoUnitPrice(model string, resolution string, groupConfig *VideoPriceConfig) (float64, string) {
	// Order: (a) per-model map (b) flat group video_price_* (c) model-aware code defaults.
	if groupConfig != nil {
		if price := LookupVideoModelPrice(groupConfig.ModelPrices, model, resolution); price != nil {
			return *price, ""
		}
		switch NormalizeVideoBillingResolutionOrDefault(resolution) {
		case VideoBillingResolution480P:
			if groupConfig.Price480P != nil {
				return *groupConfig.Price480P, ""
			}
		case VideoBillingResolution720P:
			if groupConfig.Price720P != nil {
				return *groupConfig.Price720P, ""
			}
		case VideoBillingResolution1080P:
			if groupConfig.Price1080P != nil {
				return *groupConfig.Price1080P, ""
			}
		}
	}

	return s.defaultVideoUnitPrice(model, resolution)
}

// getDefaultImagePrice 获取 LiteLLM 默认图片价格
func (s *BillingService) getDefaultImagePrice(model string, imageSize string) float64 {
	price, _ := s.defaultImageUnitPrice(model, imageSize)
	return price
}

func (s *BillingService) defaultImageUnitPrice(model string, imageSize string) (float64, string) {
	if price, ok := getDefaultGrokImagineImagePrice(model, imageSize); ok {
		return price, "USD"
	}
	if price, ok := getDefaultGeminiNanoBanana3ImagePrice(model, imageSize); ok {
		return price, "USD"
	}

	basePrice, currency := defaultImageGenerationPrice, "USD"

	// 从 PricingService 获取 output_cost_per_image
	if s.pricingService != nil {
		pricing := s.pricingService.GetModelPricing(model)
		if pricing != nil && pricing.OutputCostPerImage > 0 {
			basePrice = pricing.OutputCostPerImage
			currency = pricing.OriginalCurrency()
		}
	}

	// 2K 尺寸 1.5 倍，4K 尺寸翻倍，8K 尺寸 4 倍
	if imageSize == "2K" {
		return basePrice * 1.5, currency
	}
	if imageSize == "4K" {
		return basePrice * 2, currency
	}
	if imageSize == "8K" {
		return basePrice * 4, currency
	}

	return basePrice, currency
}

func (s *BillingService) getDefaultVideoPrice(model string, resolution string) float64 {
	price, _ := s.defaultVideoUnitPrice(model, resolution)
	return price
}

func (s *BillingService) defaultVideoUnitPrice(model string, resolution string) (float64, string) {
	if price, ok := getDefaultGrokImagineVideoPrice(model, resolution); ok {
		return price, "USD"
	}

	// The bundled LiteLLM schema does not expose an output video generation price.
	// Keep the historical model default as the fallback (interpreted as a per-second
	// rate; today only Grok models reach video billing, so this path is a safety net),
	// while letting group-level video prices override it independently from image prices.
	return s.defaultImageUnitPrice(model, ImageBillingSize2K)
}
