package repository

import (
	"math"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// Batch prices already include the frozen sale multiplier. Reconstruct the
// procurement split from those immutable terms, never from today's price card.
func batchImageAgentSettlementCommand(c *service.BatchImageBalanceHoldCommand) (*service.UsageBillingCommand, error) {
	s := *c.AgentPricing
	if math.IsNaN(s.SellMultiplier) || math.IsInf(s.SellMultiplier, 0) || math.IsNaN(s.PurchaseMultiplier) || math.IsInf(s.PurchaseMultiplier, 0) ||
		s.PurchaseMultiplier < 0 || s.SellMultiplier < s.PurchaseMultiplier || s.SellMultiplier > 100 {
		return nil, service.ErrUsageBillingRequestConflict
	}
	customer := decimal.NewFromFloat(c.ActualAmount)
	base := decimal.Zero
	if s.SellMultiplier > 0 {
		base = customer.Div(decimal.NewFromFloat(s.SellMultiplier))
	} else if c.ActualAmount != 0 {
		return nil, service.ErrUsageBillingRequestConflict
	}
	s.BaseCost = base.Round(service.UsageBillingMonetaryScale).InexactFloat64()
	s.CustomerCost = c.ActualAmount
	if s.SubsiteID != nil {
		s.SetSubsiteSplit()
	} else {
		purchase := base.Mul(decimal.NewFromFloat(s.PurchaseMultiplier)).Round(service.UsageBillingMonetaryScale)
		s.PurchaseAmount = purchase.InexactFloat64()
		s.CommissionAmount = customer.Sub(purchase).InexactFloat64()
	}
	return &service.UsageBillingCommand{RequestID: c.RequestID, APIKeyID: c.APIKeyID, UserID: c.UserID, TeamID: c.TeamID,
		ImageCount: 1, BalanceCost: c.ActualAmount, AgentPricing: &s, QuotedActualCost: &s.CustomerCost, RequestFingerprint: c.RequestFingerprint}, nil
}
