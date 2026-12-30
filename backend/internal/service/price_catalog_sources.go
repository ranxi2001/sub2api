package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Adapters return ignored IDs so an unrepresentable change cannot unprice a
// previously accepted model. Syntax/type errors reject the entire candidate.
func parseCatalogSource(rawURL string, body []byte) (catalogCards, map[string]bool, error) {
	var cards catalogCards
	var ignored map[string]bool
	var err error
	switch rawURL {
	case modelsDevURL:
		cards, ignored, err = parseModelsDev(body)
	case baseLLMURL:
		cards, ignored, err = parseBaseLLM(body)
	case openRouterCatalogURL:
		cards, ignored, err = parseOpenRouterCatalog(body)
	default:
		cards, ignored, err = parseLiteCatalog(body)
	}
	if err != nil {
		return nil, nil, err
	}
	if len(cards) == 0 {
		return nil, nil, fmt.Errorf("no supported prices in source file")
	}
	applyDomesticLedgerCards(cards)
	return cards, ignored, nil
}

// applyDomesticLedgerCards replaces source cards for reviewed domestic
// models with the fork's CNY ledger card. Every external source (LiteLLM
// files, models.dev, BaseLLM) publishes USD numbers, and for domestic
// vendors those numbers are the official CNY list price divided by an FX
// rate, so mapping them verbatim reprices a domestic model to roughly one
// seventh of the numeric this fork bills at (official CNY amounts taken
// 1:1; see docs/domestic-default-pricing.md). Substituting at parse time
// keeps the reviewed preview, the reference quotes and the applied synced
// layer on the ledger numeric, mirroring mergeDomesticPricingDefaults on
// the file/fallback path. Only exact ledger IDs are replaced: prefixed
// reseller routes keep the source price, and the catalog Manual layer
// still overrides the result.
func applyDomesticLedgerCards(cards catalogCards) {
	for name, card := range cards {
		p := domesticDefaultPricing(name)
		if p == nil {
			continue
		}
		ledger := snapshotCard(p)
		ledger.Source = card.Source
		cards[name] = ledger
	}
}
func parseLiteCatalog(body []byte) (catalogCards, map[string]bool, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(body, &raw) != nil {
		return nil, nil, fmt.Errorf("invalid LiteLLM JSON object")
	}
	ignored := map[string]bool{}
	names := map[string]bool{}
	for n, entry := range raw {
		if n == "sample_spec" {
			continue
		}
		name := strings.ToLower(n)
		if !validCatalogName(name) || names[name] {
			return nil, nil, fmt.Errorf("invalid or duplicate model ID")
		}
		names[name] = true
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(entry, &fields); err != nil || fields == nil {
			return nil, nil, fmt.Errorf("invalid price entry for %s", n)
		}
		for k, value := range fields {
			if strings.HasPrefix(k, "input_cost_per_token") || strings.HasPrefix(k, "output_cost_per_token") || k == "output_cost_per_image" || strings.HasPrefix(k, "output_cost_per_image_token") || strings.HasPrefix(k, "input_cost_per_image_token") || k == "cache_storage_cost_per_token_per_hour" || strings.HasPrefix(k, "cache_creation_input_token_cost") || strings.HasPrefix(k, "cache_read_input_token_cost") {
				var rate *float64
				if err := json.Unmarshal(value, &rate); err != nil || (rate != nil && (*rate < 0 || *rate > 1e9)) {
					return nil, nil, fmt.Errorf("invalid rate for %s (%s)", n, k)
				}
			}
		}
		var v LiteLLMRawEntry
		if json.Unmarshal(entry, &v) != nil {
			return nil, nil, fmt.Errorf("invalid LiteLLM fields for %s", n)
		}
		if v.InputCostPerToken == nil && v.OutputCostPerToken == nil && v.OutputCostPerImage == nil && v.OutputCostPerImageToken == nil && v.InputCostPerImageToken == nil {
			ignored[name] = true
		}
	}
	parsed, err := (&PricingService{}).parsePricingData(body)
	if err != nil {
		return nil, nil, fmt.Errorf("no valid LiteLLM pricing entries")
	}
	cards := catalogCards{}
	for n, p := range parsed {
		p.catalogSource = "synced"
		p.managedTokenRates = true
		p.priceOverrides = tokenPriceOverridesFromPatch(raw[n])
		cards[strings.ToLower(n)] = snapshotCard(p)
	}
	return cards, ignored, nil
}

type sourceRates map[string]float64

func tokenSourceCard(provider string, r sourceRates) (catalogCard, bool) {
	input, hasInput := r["input"]
	output, hasOutput := r["output"]
	if !hasInput || !hasOutput {
		return catalogCard{}, false
	}
	for _, v := range r {
		if v < 0 || v > 1e9 {
			return catalogCard{}, false
		}
	}
	_, write := r["cache_write"]
	p := LiteLLMModelPricing{catalogSource: "synced", managedTokenRates: true, priceOverrides: tokenPriceOverrides{input: true, output: true, cacheRead: true}, LiteLLMProvider: provider, Mode: "chat", InputCostPerToken: input / 1e6, OutputCostPerToken: output / 1e6, CacheReadInputTokenCost: r["cache_read"] / 1e6, CacheCreationInputTokenCost: r["cache_write"] / 1e6, CacheCreationInputTokenCostAbove1hr: r["write_1h"] / 1e6, CacheCreationInputTokenCostExplicit: write, SupportsPromptCaching: write || r["cache_read"] > 0}
	if v, ok := r["write_12h"]; ok {
		perToken := v / 1e6
		p.CacheCreationInputTokenCost12h = &perToken
	}
	return snapshotCard(&p), true
}

// Native providers publish bare upstream IDs. Reseller prices keep their
// provider prefix, so two providers cannot race to set a bare model's price.
var modelsDevNative = map[string]string{"openai": "openai", "anthropic": "anthropic", "google": "gemini", "xai": "xai", "deepseek": "deepseek", "moonshotai": "moonshotai", "mistral": "mistral", "alibaba": "qwen", "minimax": "minimax", "zai": "zai"}

func nativeCatalogID(provider, name string) bool {
	prefixes := map[string][]string{"alibaba": {"qwen", "qwq", "wan"}, "openai": {"gpt-", "o1", "o3", "o4", "chatgpt", "text-", "whisper", "codex", "dall-e"}, "anthropic": {"claude-"}, "google": {"gemini-", "gemma-", "imagen-", "veo-"}, "xai": {"grok-"}, "moonshotai": {"kimi-", "moonshot-"}, "deepseek": {"deepseek-"}, "zai": {"glm-", "cogview-"}, "minimax": {"minimax-", "abab"}, "mistral": {"mistral", "codestral", "devstral", "ministral", "pixtral", "magistral", "voxtral", "labs-"}}
	for _, p := range prefixes[provider] {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
func parseModelsDev(body []byte) (catalogCards, map[string]bool, error) {
	var providers map[string]struct {
		Models map[string]struct {
			Cost map[string]json.RawMessage `json:"cost"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &providers) != nil {
		return nil, nil, fmt.Errorf("invalid models.dev JSON")
	}
	cards := catalogCards{}
	ignored := map[string]bool{}
	for id, provider := range providers {
		for model, m := range provider.Models {
			name := strings.ToLower(model)
			label, native := modelsDevNative[id]
			// Some native vendors also resell other vendors’ models (e.g. Kimi on Alibaba).
			if !native || !nativeCatalogID(id, name) {
				label = id
				name = id + "/" + name
			}
			if !validCatalogName(name) {
				return nil, nil, fmt.Errorf("invalid models.dev model ID")
			}
			r := sourceRates{}
			supported := true
			for k, v := range m.Cost {
				switch k {
				case "input", "output", "cache_read", "cache_write":
					var rate *float64
					if json.Unmarshal(v, &rate) != nil || rate == nil || *rate < 0 {
						return nil, nil, fmt.Errorf("invalid models.dev rate for %s", name)
					}
					r[k] = *rate
				default:
					supported = false
				}
			}
			c, ok := tokenSourceCard(label, r)
			if !ok || !supported {
				ignored[name] = true
				continue
			}
			if _, exists := cards[name]; exists {
				return nil, nil, fmt.Errorf("ambiguous models.dev model ID %s", name)
			}
			cards[name] = c
		}
	}
	return cards, ignored, nil
}

var flatTier = regexp.MustCompile(`^tier\("standard",\s*([^()]*)\)$`)
var flatTerm = regexp.MustCompile(`^(p|c|cr|cc|cc1h|cc12h)\s*\*\s*([0-9]+(?:\.[0-9]+)?(?:[eE]-?[0-9]+)?)$`)

func parseBaseLLM(body []byte) (catalogCards, map[string]bool, error) {
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Expr map[string]string `json:"billing_expr"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &response) != nil || !response.Success {
		return nil, nil, fmt.Errorf("invalid BaseLLM price response")
	}
	fields := map[string]string{"p": "input", "c": "output", "cr": "cache_read", "cc": "cache_write", "cc1h": "write_1h", "cc12h": "write_12h"}
	cards := catalogCards{}
	ignored := map[string]bool{}
	for n, expr := range response.Data.Expr {
		name := strings.ToLower(n)
		if !validCatalogName(name) {
			return nil, nil, fmt.Errorf("invalid BaseLLM model ID")
		}
		parts := flatTier.FindStringSubmatch(expr)
		if parts == nil {
			ignored[name] = true
			continue
		}
		rates := sourceRates{}
		valid := true
		for _, term := range strings.Split(parts[1], "+") {
			m := flatTerm.FindStringSubmatch(strings.TrimSpace(term))
			if m == nil {
				valid = false
				break
			}
			key := fields[m[1]]
			if _, ok := rates[key]; ok {
				valid = false
				break
			}
			rate, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid BaseLLM rate for %s", n)
			}
			rates[key] = rate
		}
		c, ok := tokenSourceCard("", rates)
		if !valid || !ok {
			ignored[name] = true
			continue
		}
		if _, ok := cards[name]; ok {
			return nil, nil, fmt.Errorf("duplicate BaseLLM model ID %s", name)
		}
		cards[name] = c
	}
	return cards, ignored, nil
}
