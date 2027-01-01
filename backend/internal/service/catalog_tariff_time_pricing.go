package service

import (
	"fmt"
	"time"
)

// validateCatalogTariffTimePricing keeps the catalog API's error wording
// separate from channel CRUD while sharing the same schedule validator.
func validateCatalogTariffTimePricing(tariff *CatalogTariff) error {
	if tariff == nil || tariff.TimePricing == nil {
		return nil
	}
	if err := validateChannelTimePricing(tariff.TimePricing); err != nil {
		return fmt.Errorf("invalid time pricing: %w", err)
	}
	return nil
}

// applyCatalogTariffTimePricing applies one schedule after the selected tariff
// mode has produced its breakdown. This makes the policy orthogonal to token,
// per-request, rules and expression pricing and keeps quote/runtime parity.
func applyCatalogTariffTimePricing(tariff *CatalogTariff, breakdown *CostBreakdown, at time.Time) {
	if tariff == nil || tariff.TimePricing == nil || len(tariff.TimePricing.Periods) == 0 || breakdown == nil {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	applyCostBreakdownMultiplier(breakdown, tariff.TimePricing.MultiplierAt(at))
}
