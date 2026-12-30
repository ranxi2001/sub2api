package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const customAPITaskPricingVersion = 1

var errInvalidCustomAPITaskPrice = errors.New("invalid custom API task price snapshot")

// A task keeps only the effective rates, candidate order, and tariff rules
// needed to price its own usage. It does not retain a catalog or group copy.
type customAPITaskPrice struct {
	Version       int                      `json:"version"`
	Kind          string                   `json:"kind"`
	Unit          string                   `json:"unit,omitempty"`
	Rate          *float64                 `json:"rate"`
	Settlement    *BillingSettlementConfig `json:"settlement,omitempty"`
	HasCustomRate bool                     `json:"has_custom_rate,omitempty"`
	Candidates    []customAPITaskPriceCard `json:"candidates"`
}

type customAPITaskPriceCard struct {
	Model           string                   `json:"model"`
	Mode            BillingMode              `json:"mode"`
	Currency        string                   `json:"currency,omitempty"`
	Base            *ModelPricing            `json:"base,omitempty"`
	Tariff          *CatalogTariff           `json:"tariff,omitempty"`
	Tiers           []customAPITaskPriceTier `json:"tiers,omitempty"`
	RequestPrice    float64                  `json:"request_price,omitempty"`
	LongContext     bool                     `json:"long_context,omitempty"`
	TimeMultiplier  float64                  `json:"time_multiplier,omitempty"`
	ModelMultiplier float64                  `json:"model_multiplier"`
}

type customAPITaskPriceTier struct {
	MinTokens    int           `json:"min_tokens"`
	MaxTokens    *int          `json:"max_tokens,omitempty"`
	Tokens       *ModelPricing `json:"tokens,omitempty"`
	RequestPrice float64       `json:"request_price,omitempty"`
}

func (p *customAPITaskPrice) billingSettlement() BillingSettlementConfig {
	if p != nil && p.Settlement != nil {
		return *p.Settlement
	}
	// A task accepted before settlement configuration retains its legacy price.
	return BillingSettlementConfig{Currency: "USD"}
}

// CaptureCustomTaskPricing resolves prices before the selected account submits
// the task. The probe only checks admission; its quantities are never saved.
func (s *OpenAIGatewayService) CaptureCustomTaskPricing(ctx context.Context, task *CustomAPITask, key *APIKey, account *Account, header http.Header, body []byte) error {
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple && !simpleModeKeyRateLimitBillingEnabled(s.cfg, key) {
		return nil
	}
	if s.billingService == nil {
		return ErrModelPricingUnavailable
	}
	ctx = usagePricingContext(ctx, key, task.Data.QuotaPlatform)
	if key.AgentPricing != nil {
		ctx = WithAgentBillingTerms(ctx, key.AgentPricing)
	}
	base := s.openAICustomerBaseMultiplier(ctx, key, key.User, account)
	rate, _ := computePeakAwareMultipliers(key, base, task.CreatedAt)
	settlement := s.billingService.BillingSettlement(ctx)
	ctx = withBillingSettlement(ctx, settlement)
	p := customAPITaskPrice{Version: customAPITaskPricingVersion, Kind: task.Data.Meter.Kind, Unit: task.Data.Meter.Unit, Rate: &rate, Settlement: &settlement}
	if p.Kind == customAPIFormula {
		return p.freezeFormula(task)
	}
	result := CustomAPIResult(task.Model, task.UpstreamModel, task.Data.Meter)
	_, _, models := s.openAIRecordUsageBillingModels(ctx, account, key, result, customAPITaskChannelUsageFields(task))
	settings := s.settingService.modelBillingConfigForUsage(ctx)
	var fields pricingRequestFields
	for _, model := range models {
		card, configured := s.freezeCustomTaskPriceCard(ctx, key, model, task.CreatedAt)
		p.HasCustomRate = p.HasCustomRate || configured
		if card == nil {
			continue
		}
		if card.Tariff != nil {
			fields.add(card.Tariff.compile())
		}
		card.ModelMultiplier = settings.multiplier(model, key.GroupID)
		p.Candidates = append(p.Candidates, *card)
	}
	var request *PricingRequest
	if !fields.empty() {
		request = fields.read(header, body)
	}
	ctx = WithPricingTask(ctx, &PricingTask{Request: request, CreatedAt: task.CreatedAt})
	if err := p.checkAdmission(ctx, s.billingService, task.CreatedAt); err != nil {
		return err
	}
	// Encoding now detaches the snapshot from mutable rate pointers before I/O.
	raw, err := json.Marshal(p)
	if err == nil {
		task.Data.Pricing, task.Data.Request = raw, request
	}
	return err
}

func (s *OpenAIGatewayService) freezeCustomTaskPriceCard(ctx context.Context, key *APIKey, model string, at time.Time) (*customAPITaskPriceCard, bool) {
	card := &customAPITaskPriceCard{Model: model, Mode: BillingModeToken, TimeMultiplier: 1}
	if s.resolver == nil {
		price, err := s.billingService.getModelPricingAt(model, at)
		if err != nil {
			return nil, false
		}
		card.Base, card.LongContext = price, true
		card.Currency = price.OriginalCurrency()
		if price.operatorRule != nil {
			card.Tariff = price.operatorRule.tariff
		}
		return card, false
	}
	var gid *int64
	if key.Group != nil {
		gid = &key.Group.ID
	}
	resolved := s.resolver.Resolve(ctx, PricingInput{Model: model, GroupID: gid, Group: key.Group})
	resolved = s.billingService.settledResolvedPricing(ctx, resolved, s.resolver)
	configured := resolved.Source == PricingSourceGroup || resolved.Source == PricingSourceChannel
	card.Mode = resolved.Mode
	switch resolved.Mode {
	case BillingModePerRequest, BillingModeImage, BillingModeVideo:
		card.RequestPrice = resolved.DefaultPerRequestPrice
		for _, tier := range resolved.RequestTiers {
			frozen := customAPITaskPriceTier{MinTokens: tier.MinTokens, MaxTokens: tier.MaxTokens}
			if tier.PerRequestPrice != nil {
				frozen.RequestPrice = *tier.PerRequestPrice
			}
			card.Tiers = append(card.Tiers, frozen)
		}
		return card, configured
	}
	card.Mode = BillingModeToken
	card.TimeMultiplier = resolvedChannelTimeMultiplier(resolved, at)
	if resolved.BasePricing != nil && resolved.BasePricing.operatorRule != nil {
		card.Tariff = resolved.BasePricing.operatorRule.tariff
	}
	freeze := func(price *ModelPricing) *ModelPricing {
		if price == nil {
			return nil
		}
		return s.billingService.applyResolvedTokenPricingPolicy(resolved, model, price, at)
	}
	if resolved.longContextPricingEnabled {
		card.Base = freeze(resolved.BasePricing)
		card.LongContext = len(resolved.Intervals) == 0
		for _, tier := range resolved.Intervals {
			oneTier := *resolved
			oneTier.Intervals = []PricingInterval{tier}
			price := s.resolver.GetIntervalPricing(&oneTier, tier.MinTokens+1)
			card.Tiers = append(card.Tiers, customAPITaskPriceTier{MinTokens: tier.MinTokens, MaxTokens: tier.MaxTokens, Tokens: freeze(price)})
		}
	} else {
		card.Base = freeze(s.resolver.GetIntervalPricing(resolved, 1))
	}
	if card.Base == nil && len(card.Tiers) == 0 {
		return nil, configured
	}
	card.Currency = card.Base.OriginalCurrency()
	return card, configured
}

func (p *customAPITaskPrice) checkAdmission(ctx context.Context, billing *BillingService, at time.Time) error {
	check := func(kind string) (*CostBreakdown, error) {
		meter := CustomAPIMeter{Kind: kind, Units: 1}
		var tokens UsageTokens
		if kind == CustomAPIPerToken {
			tokens = UsageTokens{InputTokens: 1000, OutputTokens: 1000}
		}
		return p.cost(ctx, billing, meter, tokens, at)
	}
	cost, err := check(p.Kind)
	if err != nil || cost.TotalCost > 0 || p.Kind == CustomAPIPerToken {
		return err
	}
	// A positive token rate does not price usage measured in units or requests.
	cost, err = check(CustomAPIPerToken)
	if err != nil || cost.TotalCost != 0 {
		return ErrModelPricingUnavailable
	}
	return nil
}

func (p *customAPITaskPrice) cost(ctx context.Context, billing *BillingService, meter CustomAPIMeter, tokens UsageTokens, at time.Time) (*CostBreakdown, error) {
	if p.Version != customAPITaskPricingVersion || p.Rate == nil || !validFrozenCustomAmount(*p.Rate) || billing == nil {
		return nil, errInvalidCustomAPITaskPrice
	}
	if p.Kind == customAPIFormula {
		return meter.formulaCost(*p.Rate)
	}
	input := CostInput{Ctx: withBillingSettlement(ctx, p.billingSettlement()), Tokens: tokens, RequestCount: 1, RateMultiplier: *p.Rate, PricingAt: at, Resolver: &ModelPricingResolver{}}
	if meter.Kind == CustomAPIPerUnit {
		input.MeteredUnits, input.UsageUnits = meter.Units, meter.Units
	}
	for _, card := range p.Candidates {
		input.Model = card.Model
		cost, err := card.cost(billing, input)
		if errors.Is(err, ErrModelPricingUnavailable) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if cost.BillingMode == string(BillingModeToken) {
			if !validFrozenCustomAmount(card.ModelMultiplier) || card.ModelMultiplier == 0 {
				return nil, errInvalidCustomAPITaskPrice
			}
			cost.ActualCost *= card.ModelMultiplier
			cost.modelBillingMultiplier = card.ModelMultiplier
		}
		if !validFrozenCustomAmount(cost.TotalCost) || !validFrozenCustomAmount(cost.ActualCost) {
			return nil, errInvalidCustomAPITaskPrice
		}
		if meter.Kind != CustomAPIPerToken {
			cost.BillingMode = string(BillingModePerRequest)
		}
		if meter.Kind == CustomAPIPerUnit {
			quantity := strconv.FormatFloat(math.Round(meter.Units*1000)/1000, 'f', -1, 64)
			cost.addPricingRule(strings.TrimSpace(quantity + " " + meter.Unit))
		}
		return cost, nil
	}
	return nil, ErrModelPricingUnavailable
}

func (card customAPITaskPriceCard) cost(billing *BillingService, input CostInput) (*CostBreakdown, error) {
	contextTokens := input.Tokens.InputTokens + input.Tokens.CacheReadTokens + input.Tokens.CacheCreationTokens
	price, unitPrice := card.Base, card.RequestPrice
	for _, tier := range card.Tiers {
		if contextTokens > tier.MinTokens && (tier.MaxTokens == nil || contextTokens <= *tier.MaxTokens) {
			price = tier.Tokens
			if tier.RequestPrice != 0 {
				unitPrice = tier.RequestPrice
			}
			break
		}
	}
	switch card.Mode {
	case BillingModePerRequest, BillingModeImage, BillingModeVideo:
		cost, err := billing.calculatePerRequestCost(&ResolvedPricing{DefaultPerRequestPrice: unitPrice}, input)
		cost.BillingMode = string(card.Mode)
		return cost, err
	case BillingModeToken:
		if price == nil {
			return nil, ErrModelPricingUnavailable
		}
		if !validFrozenCustomAmount(card.TimeMultiplier) || card.TimeMultiplier == 0 {
			return nil, errInvalidCustomAPITaskPrice
		}
		rates := *price
		rates.sourceCurrency = card.Currency
		if card.Tariff != nil {
			rates.operatorRule = card.Tariff.compile()
		}
		cost, err := billing.priceUsage(&rates, input, card.LongContext)
		if err != nil {
			return nil, err
		}
		applyCostBreakdownMultiplier(cost, card.TimeMultiplier)
		if cost.BillingMode == "" {
			cost.BillingMode = string(BillingModeToken)
		}
		return cost, nil
	default:
		return nil, errInvalidCustomAPITaskPrice
	}
}

func validFrozenCustomAmount(amount float64) bool {
	return amount >= 0 && !math.IsInf(amount, 0)
}

func customAPITaskPriceFromData(task *CustomAPITask) (*customAPITaskPrice, error) {
	if len(task.Data.Pricing) == 0 {
		return nil, nil // Pre-upgrade tasks use their original settlement path.
	}
	var price customAPITaskPrice
	if err := json.Unmarshal(task.Data.Pricing, &price); err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalidCustomAPITaskPrice, err)
	}
	if price.Version != customAPITaskPricingVersion || price.Rate == nil || !validFrozenCustomAmount(*price.Rate) ||
		len(price.Candidates) == 0 || task.CreatedAt.IsZero() ||
		price.Kind != task.Data.Meter.Kind || price.Unit != task.Data.Meter.Unit ||
		!task.Data.Meter.Measured() || !validFrozenCustomAmount(task.Data.Meter.Units) {
		return nil, errInvalidCustomAPITaskPrice
	}
	return &price, nil
}

func (s *OpenAIGatewayService) openAICustomerBaseMultiplier(ctx context.Context, key *APIKey, user *User, account *Account) float64 {
	rate := 1.0
	if s.cfg != nil {
		rate = s.cfg.Default.RateMultiplier
	}
	if key.GroupID != nil && key.Group != nil {
		rate = s.ResolveUserGroupRateMultiplier(ctx, user.ID, *key.GroupID, key.Group.RateMultiplier)
	}
	return rate * account.UserGroupRateMultiplier()
}

func (s *OpenAIGatewayService) openAIRecordUsageBillingModels(ctx context.Context, account *Account, key *APIKey, result *OpenAIForwardResult, fields ChannelUsageFields) (requested, primary string, candidates []string) {
	requested, primary, candidates = openAIUsageBillingModels(result, fields)
	if result.PricingTask != nil && result.PricingTask.customAPIPrice != nil {
		candidates = nil
		for _, card := range result.PricingTask.customAPIPrice.Candidates {
			candidates = append(candidates, card.Model)
		}
		return requested, candidates[0], candidates
	}
	if key != nil && key.Group != nil && key.Group.Platform == PlatformComposite && strings.TrimSpace(result.UpstreamModel) != "" &&
		(accountServesHostedModels(account) || s.billingService == nil || !s.billingService.HasIdentifiedPositiveTokenPricing(primary)) &&
		!compositeAliasHasExplicitChannelPrice(s.resolveOpenAIChannelPricing(ctx, primary, key), primary) {
		primary = strings.TrimSpace(result.UpstreamModel)
		candidates = usageBillingModelCandidates(primary, candidates...)
	}
	return requested, primary, s.filterCNProviderBillingModelCandidates(ctx, account, key, candidates)
}
