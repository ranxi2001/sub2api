package service

import (
	_ "embed"
	"maps"
	"strings"
)

// domesticPricingJSON is the fork's reviewed CNY numeric ledger baseline.
// Keep the dated official sources in the snapshot and docs/domestic-default-pricing.md.
// It is embedded so an upstream catalog refresh or a missing fallback file cannot
// silently restore USD rates for these exact domestic API model IDs.
//
//go:embed domestic_model_pricing.json
var domesticPricingJSON []byte

var domesticPricingDefaults = func() map[string]*LiteLLMModelPricing {
	data, err := (&PricingService{}).parsePricingData(domesticPricingJSON)
	if err != nil {
		panic("invalid embedded domestic pricing: " + err.Error())
	}
	for model, pricing := range data {
		pricing.domesticLedgerModel = model
	}
	return data
}()

// Only exact API IDs are reviewed. Do not assign a price to unknown variants or
// third-party provider-prefixed routes by guessing their model family.
func domesticDefaultPricing(model string) *LiteLLMModelPricing {
	return domesticPricingDefaults[strings.ToLower(strings.TrimSpace(model))]
}

func (s *PricingService) mergeDomesticPricingDefaults(data map[string]*LiteLLMModelPricing) map[string]*LiteLLMModelPricing {
	// Reuse the parser so operator override_file patches still take precedence,
	// including explicit zeroes, null removal and disabled context tiers.
	defaults, err := s.parsePricingData(domesticPricingJSON)
	if err != nil {
		// The embedded artifact is validated at initialization; only an invalid
		// operator patch can make this parse empty. Keep the existing catalog.
		return data
	}
	if data == nil {
		data = make(map[string]*LiteLLMModelPricing)
	}
	for model, pricing := range defaults {
		pricing.domesticLedgerModel = model
	}
	maps.Copy(data, defaults)
	return data
}

func domesticDefaultBillingPricing(model string) *ModelPricing {
	p := domesticDefaultPricing(model)
	if p == nil {
		return nil
	}
	return &ModelPricing{
		domesticLedgerModel:                strings.ToLower(strings.TrimSpace(model)),
		InputPricePerToken:                 p.InputCostPerToken,
		InputPricePerTokenPriority:         p.InputCostPerTokenPriority,
		OutputPricePerToken:                p.OutputCostPerToken,
		OutputPricePerTokenPriority:        p.OutputCostPerTokenPriority,
		CacheReadPricePerToken:             p.CacheReadInputTokenCost,
		CacheReadPricePerTokenPriority:     p.CacheReadInputTokenCostPriority,
		CacheCreationPricePerToken:         p.CacheCreationInputTokenCost,
		CacheCreationPriceExplicit:         p.CacheCreationInputTokenCostExplicit,
		CacheCreationPricePerTokenPriority: p.CacheCreationInputTokenCostPriority,
		CacheCreation5mPrice:               p.CacheCreationInputTokenCost,
		CacheCreation1hPrice:               p.CacheCreationInputTokenCostAbove1hr,
		SupportsCacheBreakdown:             p.CacheCreationInputTokenCostAbove1hr > p.CacheCreationInputTokenCost,
		LongContextInputThreshold:          p.LongContextInputTokenThreshold,
		LongContextInputMultiplier:         p.LongContextInputCostMultiplier,
		LongContextOutputMultiplier:        p.LongContextOutputCostMultiplier,
	}
}
