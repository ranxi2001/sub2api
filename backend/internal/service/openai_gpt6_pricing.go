package service

import "strings"

// gpt6DefaultPricing covers GPT-6.2 and GPT-6.3 Standard rates checked on
// 2026-12-11: https://developers.openai.com/api/docs/pricing
// The owner confirms the fork-only 6.2 Pro uses Astra rates. Exact catalog and
// channel prices take precedence; tier/context policies are separate.
func gpt6DefaultPricing(model string) *LiteLLMModelPricing {
	var input, output, write, read float64
	switch model {
	case "gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-astra-pro":
		input, output, write, read = 8e-6, 40e-6, 10e-6, 0.4e-6
	case "gpt-6.2-sol":
		input, output, write, read = 2e-6, 10e-6, 2.5e-6, 0.1e-6
	default:
		return nil
	}
	write12h := write * 2
	pricing := &LiteLLMModelPricing{
		InputCostPerToken:                   input,
		OutputCostPerToken:                  output,
		CacheCreationInputTokenCost:         write,
		CacheCreationInputTokenCost12h:      &write12h,
		CacheCreationInputTokenCostExplicit: true,
		CacheReadInputTokenCost:             read,
		LiteLLMProvider:                     "openai",
		Mode:                                "responses",
		SupportsPromptCaching:               true,
	}
	// Upstream publishes this policy for Sol/Astra, not the fork-only Pro ID.
	if model == "gpt-6.3-astra" || model == "gpt-6.2-sol" || model == "gpt-6.2-astra" {
		pricing.LongContextInputTokenThreshold = 272_000
		pricing.LongContextInputCostMultiplier = 2
		pricing.LongContextOutputCostMultiplier = 1.5
	}
	return pricing
}

// normalizeGPT63PricingModel only recognizes the published Astra price card and
// known billing aliases. It does not change routing, reasoning or tier support.
func normalizeGPT63PricingModel(model string) string {
	const base = "gpt-6.3-astra"
	canonical := canonicalizeOpenAIModelAliasSpelling(model)
	if canonical == base {
		return base
	}
	if suffix, ok := strings.CutPrefix(canonical, base+"-"); ok &&
		(suffix == "max" || suffix == "openai-compact" || isKnownCodexModelSuffix(suffix)) {
		return base
	}
	return ""
}
