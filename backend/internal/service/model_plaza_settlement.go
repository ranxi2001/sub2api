package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

type plazaPricingClockKey struct{}

// WithPlazaPricingSnapshot keeps rate conversion, response metadata and clock
// conditions consistent throughout a single response.
func WithPlazaPricingSnapshot(ctx context.Context, cfg BillingSettlementConfig) context.Context {
	return context.WithValue(withBillingSettlement(ctx, cfg), plazaPricingClockKey{}, timezone.Now())
}

func (s *ModelPlazaService) plazaPricingContext(ctx context.Context) context.Context {
	if ctx != nil && !plazaPricingTime(ctx).IsZero() {
		return ctx
	}
	return WithPlazaPricingSnapshot(ctx, s.billingService.BillingSettlement(ctx))
}

func plazaPricingTime(ctx context.Context) time.Time {
	at, _ := ctx.Value(plazaPricingClockKey{}).(time.Time)
	return at
}

func (s *ModelPlazaService) fillPlazaCatalogTariff(ctx context.Context, m *PlazaModel, card *LiteLLMModelPricing, groupOverride *ChannelModelPricing) {
	ctx = s.plazaPricingContext(ctx)
	previous := m.Pricing
	rule, at := card.operatorRule, plazaPricingTime(ctx)
	factor := s.billingService.SettlePrice(ctx, 1, card.OriginalCurrency())
	m.TariffMode, m.PriceUnit = rule.tariff.Mode, rule.tariff.Unit
	m.Pricing = catalogDisplayCard(card)
	m.TokenRates = publicTokenRates(card)
	switch m.TariffMode {
	case "rules":
		m.PriceRules = rule.publicRules(card.basePricing(), at)
		if m.Pricing != nil && len(m.Pricing.Intervals) > 1 {
			m.LongContextBasis = ContextPricingBasisWholeRequest
		}
	case "expression":
		m.ExpressionPricing = rule.publicExpression(card.basePricing(), at)
	}
	var timePricing *ChannelTimePricing
	if groupOverride != nil {
		previous = groupOverride
		timePricing = groupOverride.TimePricing
	} else if previous != nil && previous.TimePricing != nil {
		timePricing = previous.TimePricing
	} else {
		timePricing = rule.tariff.TimePricing
	}
	m.TimePricing = timePricingSchedule(timePricing)
	if m.Pricing != nil {
		m.Pricing.ReasoningEffortMultipliers = reasoningEffortMultipliersFromPricing(previous)
	}
	scalePlazaCard(m.Pricing, factor)
	scalePlazaTokenRates(m.TokenRates, factor)
	scalePlazaPriceRules(m.PriceRules, factor)
	scalePlazaExpression(m.ExpressionPricing, factor)
}

// These projections are new price cards. Individual values may still share
// pointers with the original catalog and must be replaced when scaled.
func scalePlazaCard(p *ChannelModelPricing, factor float64) {
	if p == nil || factor == 1 {
		return
	}
	scalePlazaPrices(factor, &p.InputPrice, &p.OutputPrice, &p.CacheReadPrice, &p.CacheWritePrice,
		&p.CacheWrite1hPrice, &p.CacheWrite12hPrice, &p.ImageInputPrice, &p.ImageOutputPrice, &p.PerRequestPrice, &p.ImageMinimumCharge)
	for i := range p.Intervals {
		iv := &p.Intervals[i]
		scalePlazaPrices(factor, &iv.InputPrice, &iv.OutputPrice, &iv.CacheReadPrice, &iv.CacheWritePrice,
			&iv.CacheWrite1hPrice, &iv.CacheWrite12hPrice, &iv.PerRequestPrice)
	}
}

func scalePlazaTokenRates(p *PlazaTokenRates, factor float64) {
	if p == nil || factor == 1 {
		return
	}
	scalePlazaPrices(factor, &p.Write5m, &p.Write30m, &p.Write1h, &p.Write12h, &p.ImageCached,
		&p.AudioInput, &p.AudioCached, &p.AudioOutput, &p.Storage)
}

func scalePlazaPriceRules(p *PlazaPriceRules, factor float64) {
	if p == nil || factor == 1 {
		return
	}
	scalePlazaPriceMap(p.Base, factor)
	scalePlazaPrices(factor, &p.MinCharge)
	for i := range p.Tiers {
		scalePlazaPriceMap(p.Tiers[i].Prices, factor)
	}
	for i := range p.Adjustments {
		scalePlazaPrices(factor, &p.Adjustments[i].Fee)
	}
}

func scalePlazaExpression(p *PlazaExpressionPricing, factor float64) {
	if p == nil || factor == 1 {
		return
	}
	for i := range p.Tiers {
		scalePlazaPriceMap(p.Tiers[i].Prices, factor)
		p.Tiers[i].FixedFee *= factor
	}
}

func scalePlazaPrices(factor float64, fields ...**float64) {
	for _, field := range fields {
		if *field != nil {
			v := **field * factor
			*field = &v
		}
	}
}

func scalePlazaPriceMap(prices map[string]float64, factor float64) {
	for key, value := range prices {
		prices[key] = value * factor
	}
}
