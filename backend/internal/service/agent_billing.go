package service

import (
	"context"
	"errors"
	"math"

	"github.com/shopspring/decimal"
)

// Agent prices are an additional factor over the existing customer charge,
// including personal discounts, media prices and peak schedules. Account
// procurement and recharge rebates must never inherit this factor.
type agentBillingReader interface {
	GetAgentSellingMultipliers(context.Context, int64) (map[int64]float64, error)
	GetAgentBillingTerms(context.Context, int64, int64) (*AgentBillingSnapshot, error)
}

func prepareAgentUsageBilling(ctx context.Context, requestID string, usage *UsageLog, p *postUsageBillingParams, deps *billingDeps) error {
	if p == nil || deps == nil || usage == nil || usage.GroupID == nil || p.Cost == nil || p.User == nil || p.APIKey == nil || p.SimpleModeKeyRateLimitOnly || p.IsSubscriptionBill {
		if usage != nil {
			usage.AgentPricing = nil
		}
		return nil
	}
	snapshot := usage.AgentPricing
	if snapshot != nil {
		copy := *snapshot
		snapshot = &copy
	}
	if snapshot == nil {
		return nil
	}
	if requestID == "" {
		return errors.New("agent billing requires a stable request id")
	}
	validateRate := validateAgentRateMultiplier
	if snapshot.SubsiteID != nil {
		validateRate = validateAgentRateBounds
	}
	if err := validateRate(snapshot.SellMultiplier); err != nil {
		return err
	}
	if err := validateRate(snapshot.PurchaseMultiplier); err != nil {
		return err
	}
	if snapshot.PurchaseMultiplier > snapshot.SellMultiplier {
		return errors.New("agent purchase multiplier exceeds sale")
	}
	if math.IsNaN(p.Cost.ActualCost) || math.IsInf(p.Cost.ActualCost, 0) || p.Cost.ActualCost < 0 {
		return errors.New("invalid agent base cost")
	}
	base := decimal.NewFromFloat(p.Cost.ActualCost).Round(UsageBillingMonetaryScale)
	snapshot.BaseCost = base.InexactFloat64()
	snapshot.CustomerCost = base.Mul(decimal.NewFromFloat(snapshot.SellMultiplier)).Round(UsageBillingMonetaryScale).InexactFloat64()
	if snapshot.SubsiteID != nil {
		snapshot.SetSubsiteSplit()
	} else {
		snapshot.PurchaseAmount = base.Mul(decimal.NewFromFloat(snapshot.PurchaseMultiplier)).Round(UsageBillingMonetaryScale).InexactFloat64()
		snapshot.CommissionAmount = decimal.NewFromFloat(snapshot.CustomerCost).Sub(decimal.NewFromFloat(snapshot.PurchaseAmount)).InexactFloat64()
	}
	p.Cost.ActualCost = snapshot.CustomerCost
	usage.ActualCost = snapshot.CustomerCost
	usage.RateMultiplier *= snapshot.SellMultiplier
	usage.AgentPricing = snapshot
	if usage.CustomerCostDetails != nil {
		details := *usage.CustomerCostDetails
		details.ActualCost = snapshot.CustomerCost
		details.Multiplier *= snapshot.SellMultiplier
		details.ImageMinimumCharge *= snapshot.SellMultiplier
		details.ImageMinimumChargeAdjustment *= snapshot.SellMultiplier
		if details.ProbePenalty != nil {
			penalty := *details.ProbePenalty
			penalty.ActualCost = snapshot.CustomerCost
			penalty.MinimumCharge = snapshot.CustomerCost
			penalty.Adjustment = QuantizeUsageBillingAmount(snapshot.CustomerCost - QuantizeUsageBillingAmount(details.TotalCost*details.Multiplier))
			penalty.OutputTokenPrice *= snapshot.SellMultiplier
			if snapshot.SellMultiplier == 0 {
				penalty.BillingOutputTokens = penalty.OriginalOutputTokens
			}
			details.ProbePenalty = &penalty
		}
		usage.CustomerCostDetails = &details
	}
	return nil
}

// GetAgentSellingMultipliers exposes only customer prices, never purchase terms.
func (s *APIKeyService) GetAgentSellingMultipliers(ctx context.Context, userID int64) (map[int64]float64, error) {
	rates, _, err := s.sellingRates(ctx, userID)
	return rates, err
}

func (s *APIKeyService) sellingRates(ctx context.Context, userID int64) (map[int64]float64, bool, error) {
	if s.subsites != nil && s.userRepo != nil {
		user, err := s.userRepo.GetByID(ctx, userID)
		if err != nil {
			return nil, false, err
		}
		site, groups, err := s.subsiteGroupsForUser(ctx, user)
		if err != nil {
			return nil, false, err
		}
		if groups != nil {
			rates := make(map[int64]float64, len(groups))
			reader, _ := s.subsites.repo.(SubsiteUserGroupRateReader)
			for id, group := range groups {
				_, effective, applied, err := ResolveSubsiteRates(ctx, site, group, userID, reader)
				if err != nil {
					return nil, true, err
				}
				if applied {
					rates[id] = effective
				}
			}
			return rates, true, nil
		}
	}
	if reader, ok := s.userGroupRateRepo.(agentBillingReader); ok {
		rates, err := reader.GetAgentSellingMultipliers(ctx, userID)
		return rates, false, err
	}
	return map[int64]float64{}, false, nil
}

func (s *APIKeyService) CaptureAgentBillingTerms(ctx context.Context, userID, groupID int64) (*AgentBillingSnapshot, error) {
	if s == nil || s.userGroupRateRepo == nil {
		return nil, nil
	}
	reader, ok := s.userGroupRateRepo.(agentBillingReader)
	if !ok {
		return nil, nil
	}
	return reader.GetAgentBillingTerms(ctx, userID, groupID)
}

func agentQuotedCost(key *APIKey, base float64) float64 {
	if key != nil && key.AgentPricing != nil && key.GroupID != nil && *key.GroupID == key.AgentPricing.GroupID {
		return QuantizeUsageBillingAmount(QuantizeUsageBillingAmount(base) * key.AgentPricing.SellMultiplier)
	}
	return base
}
