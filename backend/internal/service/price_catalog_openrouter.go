package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const openRouterCatalogURL = "https://openrouter.ai/api/v1/models"

var openRouterCatalogID = regexp.MustCompile(`^~?[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._:-]*$`)
var openRouterDecimal = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)

func parseOpenRouterCatalog(body []byte) (catalogCards, map[string]bool, error) {
	var response struct {
		Data []struct {
			ID      string                     `json:"id"`
			Pricing map[string]json.RawMessage `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Data == nil {
		return nil, nil, fmt.Errorf("invalid OpenRouter Models API response")
	}
	cards := make(catalogCards, len(response.Data))
	ignored := map[string]bool{}
	for _, model := range response.Data {
		id := model.ID
		if !validCatalogName(id) || !openRouterCatalogID.MatchString(id) {
			return nil, nil, fmt.Errorf("invalid OpenRouter model ID")
		}
		if _, exists := cards[id]; exists || ignored[id] {
			return nil, nil, fmt.Errorf("duplicate OpenRouter model ID %s", id)
		}
		card, supported, err := openRouterSourceCard(model.Pricing)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid OpenRouter pricing for %s: %w", id, err)
		}
		// A latest alias or the free router may change route without changing ID.
		if !supported || strings.HasPrefix(id, "~") || id == "openrouter/free" {
			ignored[id] = true
			continue
		}
		cards[id] = card
	}
	return cards, ignored, nil
}

func openRouterSourceCard(pricing map[string]json.RawMessage) (catalogCard, bool, error) {
	rates := make(map[string]float64, 4)
	supported := true
	for field, raw := range pricing {
		switch field {
		case "prompt", "completion", "input_cache_read", "input_cache_write":
			rate, err := openRouterTokenRate(raw)
			if err != nil {
				return catalogCard{}, false, fmt.Errorf("invalid %s rate", field)
			}
			if rate == -1 {
				supported = false
			}
			rates[field] = rate
		case "overrides":
			var overrides []json.RawMessage
			if err := json.Unmarshal(raw, &overrides); err != nil || overrides == nil {
				return catalogCard{}, false, fmt.Errorf("invalid pricing overrides")
			}
			supported = supported && len(overrides) == 0
		default:
			// Extra charges and future pricing dimensions cannot be flattened.
			// An explicit zero contributes nothing and is safe to ignore.
			rate, err := openRouterTokenRate(raw)
			supported = supported && err == nil && rate == 0
		}
	}
	input, hasInput := rates["prompt"]
	output, hasOutput := rates["completion"]
	if !supported || !hasInput || !hasOutput {
		return catalogCard{}, false, nil
	}
	read, hasRead := rates["input_cache_read"]
	write, hasWrite := rates["input_cache_write"]
	// These are separate cache rates. With no separate rate, use the prompt
	// rate for usage reported in a cache bucket. Explicit free rates stay free.
	if !hasRead {
		read = input
	}
	if !hasWrite {
		write = input
	}
	return snapshotCard(&LiteLLMModelPricing{
		catalogSource: "synced", exactModelPrice: true, managedTokenRates: true,
		priceOverrides:  tokenPriceOverrides{input: true, output: true, cacheRead: true},
		LiteLLMProvider: "openrouter", Mode: "chat",
		InputCostPerToken: input, OutputCostPerToken: output,
		CacheReadInputTokenCost: read, CacheCreationInputTokenCost: write,
		CacheCreationInputTokenCostExplicit: hasWrite, SupportsPromptCaching: hasRead || hasWrite,
	}), true, nil
}

func openRouterTokenRate(raw json.RawMessage) (float64, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, err
	}
	if value == "-1" {
		return -1, nil
	}
	if !openRouterDecimal.MatchString(value) {
		return 0, fmt.Errorf("expected a USD decimal string")
	}
	rate, err := strconv.ParseFloat(value, 64)
	mantissa := value
	if exponent := strings.IndexAny(value, "eE"); exponent >= 0 {
		mantissa = value[:exponent]
	}
	if err != nil || rate > 1e3 || (rate == 0 && strings.ContainsAny(mantissa, "123456789")) {
		return 0, fmt.Errorf("rate outside catalog range")
	}
	return rate, nil
}
