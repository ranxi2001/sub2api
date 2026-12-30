package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/taskprice"
)

// PlazaTaskPrice is a public price description. In particular it does not
// carry the interface's address, authentication, or extraction paths.
type PlazaTaskPrice struct {
	Name           string                `json:"name"`
	Currency       string                `json:"currency"`
	Expression     string                `json:"expression"`
	Fields         []PlazaTaskPriceField `json:"fields"`
	Estimate       *PlazaTaskEstimate    `json:"estimate,omitempty"`
	SettlementRate float64               `json:"settlement_rate"`
}

type PlazaTaskPriceField struct {
	Key       string   `json:"key"`
	Type      string   `json:"type"`
	Unit      string   `json:"unit,omitempty"`
	UnitLabel string   `json:"unit_label,omitempty"`
	Values    []string `json:"values,omitempty"`
	Default   any      `json:"default,omitempty"`
}

type PlazaTaskEstimate struct {
	Amount float64        `json:"amount"`
	Tier   string         `json:"tier,omitempty"`
	Facts  map[string]any `json:"facts,omitempty"`
}

// Read once for the request and compile with the same rules as the gateway.
// Invalid or unavailable settings cannot prove that an interface is active.
func (s *ModelPlazaService) plazaTaskAPIs(ctx context.Context) map[string]*CustomAPIRoute {
	if s == nil || s.gatewayService == nil || s.gatewayService.settingService == nil || s.gatewayService.settingService.settingRepo == nil {
		return nil
	}
	raw, err := s.gatewayService.settingService.settingRepo.GetValue(ctx, settingCustomAPIs)
	if err != nil {
		return nil
	}
	apis, err := decodeCustomUpstream[CustomAPI](raw)
	if err != nil {
		return nil
	}
	routes, err := compileCustomAPIs(apis)
	if err != nil {
		return nil
	}
	return routes
}

// A model is advertised only when a schedulable account in this group can
// actually serve the interface and model. API key mappings are not known in the
// plaza; the description is for the displayed model before key mapping.
func (s *ModelPlazaService) plazaTaskPrices(ctx context.Context, group *Group, accounts []Account, model plazaModelKey, apis map[string]*CustomAPIRoute) []PlazaTaskPrice {
	if model.platform != PlatformOpenAI || (group.Platform != PlatformOpenAI && group.Platform != PlatformComposite) || s.billingService == nil {
		return nil
	}
	ids := make([]string, 0, len(apis))
	for id := range apis {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []PlazaTaskPrice
	for _, id := range ids {
		api := apis[id]
		if api == nil || api.Disabled || len(api.TaskPrices) == 0 {
			continue
		}
		if api.ModelParam == "" && api.Model != "" && !strings.Contains(api.Submit.Path, "{model}") && api.Model != model.name {
			continue
		}
		eligible := false
		for i := range accounts {
			a := &accounts[i]
			if a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey && a.IsSchedulable() && a.SupportsOpenAIEndpointCapability(CustomAPICapability(id)) && a.IsModelSupportedInGroup(&group.ID, model.name) {
				eligible = true
				break
			}
		}
		if !eligible {
			continue
		}
		profile := taskprice.Select(api.TaskPrices, model.name)
		if profile == nil {
			continue
		}
		currency := profile.Currency
		if currency == "" {
			currency = "USD"
		}
		quote := PlazaTaskPrice{Name: api.Name, Currency: currency, Expression: profile.Expression, SettlementRate: s.billingService.SettlePrice(ctx, 1, currency), Fields: make([]PlazaTaskPriceField, 0, len(profile.Fields))}
		for _, field := range profile.Fields {
			quote.Fields = append(quote.Fields, PlazaTaskPriceField{Key: field.Key, Type: field.Type, Unit: field.Unit, UnitLabel: field.UnitLabel, Values: field.Values, Default: field.Default})
		}
		if estimate, err := taskprice.Estimate(*profile, nil); err == nil {
			quote.Estimate = &PlazaTaskEstimate{Amount: estimate.Amount, Tier: estimate.Tier, Facts: estimate.Facts}
		}
		out = append(out, quote)
	}
	return out
}
