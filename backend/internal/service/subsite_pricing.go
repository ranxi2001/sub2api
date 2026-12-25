package service

import (
	"context"
	"math"

	"github.com/shopspring/decimal"
)

// Until M1 supplies an L2 reader, repositories without this interface start at L1.
type SubsiteUserGroupRateReader interface {
	GetUserGroupRate(ctx context.Context, siteID, userID, groupID int64) (*float64, error)
}

func (offer SubsiteGroup) canSell() bool {
	return offer.Enabled && offer.PricingGroup != nil && offer.PricingGroup.SubsiteDistributable
}

func ResolveSubsiteRates(ctx context.Context, site *Subsite, offer SubsiteGroup, userID int64, reader SubsiteUserGroupRateReader) (floor, effective float64, applied bool, err error) {
	group := offer.PricingGroup
	if group == nil {
		return 0, 0, false, nil
	}
	if site == nil || !offer.canSell() {
		standard := ComputeSubsiteFloorRate(group.RateMultiplier, nil)
		return standard, standard, false, nil
	}
	floor = ComputeSubsiteFloorRate(group.RateMultiplier, group.SubsiteMinRateMultiplier)
	var personal *float64
	if reader != nil && userID > 0 {
		personal, err = reader.GetUserGroupRate(ctx, site.ID, userID, offer.GroupID)
		if err != nil {
			return 0, 0, false, err
		}
	}
	configured := offer.SellMultiplier
	if personal != nil {
		configured = *personal
	} else if configured <= 0 {
		markup := site.MarkupRate
		if offer.MarkupOverride != nil {
			markup = *offer.MarkupOverride
		}
		configured = floor
		if markup > 0 && !math.IsInf(markup, 0) {
			configured = decimal.NewFromFloat(floor).Mul(decimal.NewFromFloat(markup).Add(decimal.NewFromInt(1))).InexactFloat64()
		}
	}
	return floor, ComputeSubsiteEffectiveRate(floor, configured, 0), true, nil
}

func (snapshot *AgentBillingSnapshot) SetSubsiteSplit() {
	_, cost, spread := ComputeSubsiteSpreadDecimal(snapshot.CustomerCost, snapshot.BaseCost, snapshot.SellMultiplier, snapshot.PurchaseMultiplier, true)
	snapshot.PurchaseAmount = cost.InexactFloat64()
	snapshot.CommissionAmount = spread.InexactFloat64()
}
