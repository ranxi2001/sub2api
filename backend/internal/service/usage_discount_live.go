package service

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type DiscountStatus struct {
	Enabled       bool       `json:"enabled"`
	Revision      int64      `json:"revision"`
	DraftRevision int64      `json:"draft_revision"`
	StartsAt      *time.Time `json:"starts_at,omitempty"`
	EndsAt        *time.Time `json:"ends_at,omitempty"`
	Count         int        `json:"count"`
}

type DiscountAction struct {
	Enabled       *bool `json:"enabled"`
	Revision      int64 `json:"revision"`
	DraftRevision int64 `json:"draft_revision"`
}

type discountPublisher interface {
	DiscountStatus(context.Context) (DiscountStatus, error)
	PublishDiscount(context.Context, *DiscountAction) (DiscountStatus, error)
}

func (s *UsageService) DiscountStatus(ctx context.Context, action *DiscountAction) (DiscountStatus, error) {
	repo, ok := s.usageRepo.(discountPublisher)
	if !ok {
		return DiscountStatus{}, errors.New("discount publication unavailable")
	}
	if action == nil {
		return repo.DiscountStatus(ctx)
	}
	if action.Enabled == nil || (s.discountDisabled && *action.Enabled) {
		return DiscountStatus{}, ErrDiscountRevision
	}
	return repo.PublishDiscount(ctx, action)
}

type discountReader interface {
	UsageDiscountRate(context.Context, int64, int64, time.Time, float64) (float64, error)
}

// Only replace the customer multiplier on ordinary token charges. Never change
// upstream accounting, custom price cards, or a more favorable existing rate.
func applyUsageDiscount(ctx context.Context, repo UsageLogRepository, cfg *config.Config, key *APIKey, user *User, account *Account, at time.Time, cost *CostBreakdown, current float64, customPricing func() bool) (float64, *float64) {
	if key == nil || key.Group == nil || key.GroupID == nil || key.Group.ID != *key.GroupID || key.TeamID != nil || key.AgentPricing != nil || AgentBillingTermsFromContext(ctx) != nil || key.Group.IsSubscriptionType() || user == nil || user.SubsiteID != nil || account == nil || at.IsZero() || (cfg != nil && cfg.RunMode == config.RunModeSimple) {
		return current, nil
	}
	if current <= 0 || cost == nil || cost.TotalCost <= 0 || cost.ActualCost <= 0 || cost.ImageInputCost != 0 || cost.ImageOutputCost != 0 || (cost.BillingMode != "" && cost.BillingMode != string(BillingModeToken)) || costModelBillingMultiplier(cost) != 1 || account.UserGroupRateMultiplier() != 1 || math.Abs(cost.TotalCost*current-cost.ActualCost) > 1e-12 {
		return current, nil
	}
	floor, ok := accountCostMultiplierNumber(account.Extra[AccountCostMultiplierExtraKey])
	if !ok || floor <= 0 || floor >= current {
		return current, nil
	}
	reader, ok := repo.(discountReader)
	if !ok {
		return current, nil
	}
	rate, err := reader.UsageDiscountRate(ctx, user.ID, *key.GroupID, at, key.Group.RateMultiplier)
	if err != nil || !(rate >= floor && rate < current && rate < key.Group.RateMultiplier) || customPricing() {
		return current, nil
	}
	original := current
	cost.ActualCost = cost.TotalCost * rate
	return rate, &original
}
