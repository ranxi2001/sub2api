package service

import (
	"context"
	"math"
)

type SubsiteOwnerOverride struct {
	DisplayName    *string  `json:"display_name"`
	MarkupOverride *float64 `json:"markup_override"`
	SellMultiplier *float64 `json:"sell_multiplier"`
}

type SubsiteOwnerPrice struct {
	Floor                   float64 `json:"floor"`
	EffectiveSellMultiplier float64 `json:"effective_sell_multiplier"`
	Source                  string  `json:"source"`
}

type SubsiteOwnerGroup struct {
	GroupID        int64    `json:"group_id"`
	GroupName      string   `json:"group_name"`
	DisplayName    string   `json:"display_name"`
	MarkupOverride *float64 `json:"markup_override"`
	SellMultiplier *float64 `json:"sell_multiplier"`
	SubsiteOwnerPrice
}

// M2 integration: resolve floor, effective price and source for the authorized catalog.
type SubsiteOwnerPriceResolver interface {
	ResolveOwnerPrices(ctx context.Context, siteID int64, groupIDs []int64) (map[int64]SubsiteOwnerPrice, error)
}

type SubsiteOwnerPricingStore interface {
	OwnerMarkup(context.Context, int64, int64) (float64, error)
	SetOwnerMarkup(context.Context, int64, int64, float64) error
	OwnerGroups(context.Context, int64, int64) ([]SubsiteOwnerGroup, error)
	SetOwnerOverride(context.Context, int64, int64, int64, SubsiteOwnerOverride) error
}

func invalidOwnerRate(rate float64) bool {
	return rate < 0 || rate > 999999.999999 || math.IsNaN(rate)
}

func (s *SubsiteService) OwnerMarkup(ctx context.Context, siteID, ownerID int64) (float64, error) {
	store, ok := s.repo.(SubsiteOwnerPricingStore)
	if !ok {
		return 0, ErrServiceUnavailable
	}
	return store.OwnerMarkup(ctx, siteID, ownerID)
}

func (s *SubsiteService) SetOwnerMarkup(ctx context.Context, siteID, ownerID int64, rate *float64) error {
	if rate == nil || invalidOwnerRate(*rate) {
		return SubsiteFieldErrors(map[string]string{"markup_rate": "NON_NEGATIVE_REQUIRED"})
	}
	store, ok := s.repo.(SubsiteOwnerPricingStore)
	if !ok {
		return ErrServiceUnavailable
	}
	return store.SetOwnerMarkup(ctx, siteID, ownerID, *rate)
}

func (s *SubsiteService) OwnerGroups(ctx context.Context, siteID, ownerID int64) ([]SubsiteOwnerGroup, error) {
	store, ok := s.repo.(SubsiteOwnerPricingStore)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	groups, err := store.OwnerGroups(ctx, siteID, ownerID)
	if err != nil || len(groups) == 0 {
		return groups, err
	}
	resolver, ok := s.repo.(SubsiteOwnerPriceResolver)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	ids := make([]int64, len(groups))
	for idx, group := range groups {
		ids[idx] = group.GroupID
	}
	prices, err := resolver.ResolveOwnerPrices(ctx, siteID, ids)
	if err != nil {
		return nil, err
	}
	for idx, group := range groups {
		price, found := prices[group.GroupID]
		if !found {
			return nil, ErrServiceUnavailable
		}
		groups[idx].SubsiteOwnerPrice = price
	}
	return groups, nil
}

func (s *SubsiteService) SetOwnerOverride(ctx context.Context, siteID, ownerID, groupID int64, override SubsiteOwnerOverride) error {
	switch {
	case groupID <= 0:
		return SubsiteFieldErrors(map[string]string{"group_id": "INVALID_ID"})
	case override.MarkupOverride != nil && override.SellMultiplier != nil:
		return SubsiteFieldErrors(map[string]string{"markup_override": "MUTUALLY_EXCLUSIVE", "sell_multiplier": "MUTUALLY_EXCLUSIVE"})
	case override.MarkupOverride != nil && invalidOwnerRate(*override.MarkupOverride):
		return SubsiteFieldErrors(map[string]string{"markup_override": "INVALID_RATE"})
	case override.SellMultiplier != nil && (invalidOwnerRate(*override.SellMultiplier) || *override.SellMultiplier < 0.000001 || *override.SellMultiplier > 100):
		return SubsiteFieldErrors(map[string]string{"sell_multiplier": "INVALID_RATE"})
	case override.DisplayName != nil && len([]rune(*override.DisplayName)) > 100:
		return SubsiteFieldErrors(map[string]string{"display_name": "INVALID_LENGTH"})
	}
	store, ok := s.repo.(SubsiteOwnerPricingStore)
	if !ok {
		return ErrServiceUnavailable
	}
	return store.SetOwnerOverride(ctx, siteID, ownerID, groupID, override)
}
