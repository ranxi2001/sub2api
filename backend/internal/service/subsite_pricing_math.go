package service

import (
	"github.com/shopspring/decimal"
	"math"
)

func ComputeSubsiteFloorRate(groupDefault float64, subsiteMinRate *float64) float64 {
	if subsiteMinRate != nil && !math.IsNaN(*subsiteMinRate) && !math.IsInf(*subsiteMinRate, 0) && *subsiteMinRate > 0 {
		return *subsiteMinRate
	}
	floor := groupDefault
	if math.IsNaN(floor) || math.IsInf(floor, 0) || floor < 0 {
		floor = 0
	}
	return floor
}
func ComputeSubsiteFloorRateWithOwnerDiscount(groupDefault float64, subsiteMinRate *float64, ownerPersonalRate *float64) float64 {
	baseFloor := ComputeSubsiteFloorRate(groupDefault, subsiteMinRate)
	if ownerPersonalRate != nil && !math.IsNaN(*ownerPersonalRate) && !math.IsInf(*ownerPersonalRate, 0) &&
		*ownerPersonalRate > 0 && *ownerPersonalRate < baseFloor {
		return *ownerPersonalRate
	}
	return baseFloor
}
func ComputeSubsiteEffectiveRate(floorRate, configuredRate, _ float64) float64 {
	if math.IsNaN(floorRate) || math.IsInf(floorRate, 0) || floorRate < 0 {
		floorRate = 0
	}
	if math.IsNaN(configuredRate) || math.IsInf(configuredRate, 0) || configuredRate <= 0 {
		return floorRate
	}
	if configuredRate < floorRate {
		return floorRate
	}
	return configuredRate
}
func ComputeSubsiteSpreadDecimal(billedUSD, baseCostUSD, effectiveRate, floorRate float64, eligibleForSpread bool) (billed, platformCost, spread decimal.Decimal) {
	if math.IsNaN(billedUSD) || math.IsInf(billedUSD, 0) || billedUSD <= 0 {
		return decimal.Zero, decimal.Zero, decimal.Zero
	}
	billed = decimal.NewFromFloat(billedUSD).Truncate(8)
	if !eligibleForSpread || effectiveRate <= 0 || floorRate <= 0 || effectiveRate <= floorRate {
		return billed, billed, decimal.Zero
	}
	if !math.IsNaN(effectiveRate) && !math.IsInf(effectiveRate, 0) && !math.IsNaN(floorRate) && !math.IsInf(floorRate, 0) {
		// Derive platformCost proportionally from billed * (floorRate / effectiveRate)
		// so peak/tier/tool multipliers applied to billed are scaled consistently on
		// platformCost too (and when no extra multiplier applies, billed/effectiveRate == baseCost).
		platformCost = billed.Mul(decimal.NewFromFloat(floorRate)).Div(decimal.NewFromFloat(effectiveRate)).Truncate(8)
	} else if !math.IsNaN(baseCostUSD) && !math.IsInf(baseCostUSD, 0) && baseCostUSD > 0 {
		platformCost = decimal.NewFromFloat(baseCostUSD).Mul(decimal.NewFromFloat(floorRate)).Truncate(8)
	} else {
		platformCost = billed
	}
	if platformCost.IsNegative() {
		platformCost = decimal.Zero
	}
	if platformCost.GreaterThan(billed) {
		platformCost = billed
	}
	spread = billed.Sub(platformCost).Truncate(8)
	if spread.IsNegative() {
		spread = decimal.Zero
	}
	return billed, platformCost, spread
}
