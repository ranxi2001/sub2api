package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/taskprice"
)

// A task formula already prices a complete call. Catalog rates, token-only
// model multipliers and unit counters must never be applied on top of it.
const customAPIFormula = "formula"

func validateTaskPrices(profiles []taskprice.Profile) error {
	if len(profiles) > 100 {
		return fmt.Errorf("too many task price profiles")
	}
	for _, p := range profiles {
		for _, model := range p.Models {
			if len(model) > 256 || strings.ContainsAny(model, " \t\r\n*") {
				return fmt.Errorf("task prices require exact model IDs")
			}
		}
	}
	return taskprice.Validate(profiles)
}

// ExpectCustomAPI uses the model after the key's mapping. A selected formula
// that cannot be priced is not permission to fall through to a cheaper card.
func (s *OpenAIGatewayService) ExpectCustomAPI(ctx context.Context, api *CustomAPIRoute, model string, request []byte) (CustomAPIMeter, error) {
	profile := taskprice.Select(api.TaskPrices, model)
	if profile == nil {
		return api.Expect(request), nil
	}
	snap, err := taskprice.Estimate(*profile, request)
	if err != nil {
		return CustomAPIMeter{}, err
	}
	snap.SettlementRate = s.billingService.SettlePrice(ctx, 1, firstNonEmpty(profile.Currency, "USD"))
	return CustomAPIMeter{Kind: customAPIFormula, TaskPrice: snap}, nil
}

// Events that carry no usage must not clear previously reported values.
// An invalid upstream measurement retains the last validated estimate and
// leaves a trace in the usage log. A reported zero is a valid measurement.
func (m CustomAPIMeter) measureTaskPrice(response []byte) CustomAPIMeter {
	response = bytes.TrimSpace(response)
	if m.TaskPrice == nil || len(response) == 0 || bytes.Equal(response, []byte("[DONE]")) {
		return m
	}
	snap, err := taskprice.Complete(m.TaskPrice, response)
	if err != nil {
		m.EstimateRetained = true
		return m
	}
	m.TaskPrice = snap
	return m
}

func (m CustomAPIMeter) formulaCost(multiplier float64) (*CostBreakdown, error) {
	if m.Kind != customAPIFormula || m.TaskPrice == nil || !validFrozenCustomAmount(multiplier) {
		return nil, errInvalidCustomAPITaskPrice
	}
	// Recheck persisted facts using the submitted definition, never live admin
	// settings. In particular, a corrupt amount must not turn into a free call.
	snap, err := taskprice.Complete(m.TaskPrice, nil)
	if err != nil || snap.SettlementRate <= 0 || snap.Profile.Currency == "CNY" && snap.SettlementRate != 1 {
		return nil, errInvalidCustomAPITaskPrice
	}
	amount := snap.Amount * snap.SettlementRate
	actual := amount * multiplier
	if !validFrozenCustomAmount(amount) || !validFrozenCustomAmount(actual) {
		return nil, errInvalidCustomAPITaskPrice
	}
	cost := &CostBreakdown{OutputCost: amount, TotalCost: amount, ActualCost: actual, BillingMode: string(BillingModePerRequest)}
	cost.addPricingRule(snap.Tier)
	if m.EstimateRetained {
		cost.addPricingRule("estimate retained")
	}
	return cost, nil
}

func (p *customAPITaskPrice) freezeFormula(task *CustomAPITask) error {
	if _, err := task.Data.Meter.formulaCost(*p.Rate); err != nil {
		return err
	}
	// Keep the billing model for logging. The immutable formula, quantities and
	// exchange rate live on the task meter alongside the completion readings.
	p.Candidates = []customAPITaskPriceCard{{Model: task.Model, Mode: BillingModePerRequest}}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	task.Data.Pricing = data
	task.Data.Request = nil
	return nil
}

func (s *OpenAIGatewayService) customQuoteCurrency(ctx context.Context, model string, meter CustomAPIMeter) string {
	if s.billingService.BillingSettlement(ctx).Currency == "CNY" {
		return "CNY"
	}
	if meter.TaskPrice != nil {
		return firstNonEmpty(meter.TaskPrice.Profile.Currency, "USD")
	}
	return s.billingService.CatalogPriceCurrency(model)
}
