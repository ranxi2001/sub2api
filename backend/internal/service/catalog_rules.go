package service

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// CatalogRules is a price list that an administrator edits without writing an
// expression. The first tier whose conditions hold sets the unit prices, and
// the card's own prices cover every other request. Adjustments then change the
// amount of the whole request.
type CatalogRules struct {
	Tiers       []CatalogTier       `json:"tiers,omitempty"`
	Adjustments []CatalogAdjustment `json:"adjustments,omitempty"`
	// Combine is "first" to use only the first matching adjustment.
	Combine   string   `json:"combine,omitempty"`
	MinCharge *float64 `json:"min_charge,omitempty"`
}

// Prices are per million tokens, "per_request" per request or unit. A price
// that is left out is the card's own.
type CatalogTier struct {
	Name   string             `json:"name"`
	When   []CatalogCondition `json:"when"`
	Prices map[string]float64 `json:"prices"`
}

type CatalogAdjustment struct {
	Name       string             `json:"name"`
	When       []CatalogCondition `json:"when,omitempty"`
	Multiplier *float64           `json:"multiplier,omitempty"`
	Fee        *float64           `json:"fee,omitempty"` // Per request.
}

// CatalogCondition compares one detail of a request. All conditions of a rule
// must hold.
type CatalogCondition struct {
	Field  string   `json:"field"`
	Op     string   `json:"op,omitempty"`
	Key    string   `json:"key,omitempty"`
	Value  *float64 `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	From   string   `json:"from,omitempty"`
	To     string   `json:"to,omitempty"`
}

const (
	maxCatalogRules      = 20
	maxCatalogConditions = 8
	maxCatalogValues     = 20
	maxCatalogMultiplier = 1000
	maxRuleNameRunes     = 40
)

// catalogRates pairs each separate quantity with its price. A quantity without
// its own price uses the general one.
var catalogRates = []struct{ usage, price, general string }{
	{"p", "input", ""}, {"c", "output", ""}, {"cr", "read", ""}, {"cc", "write", ""},
	{"cc5m", "write_5m", "write"}, {"cc30m", "write_30m", "write"}, {"cc1h", "write_1h", "write"}, {"cc12h", "write_12h", "write"},
	{"img", "image_input", "input"}, {"ic", "image_cached", "read"}, {"io", "image_output", "output"},
	{"ai", "audio_input", "input"}, {"ac", "audio_cached", "read"}, {"ao", "audio_output", "output"},
}

func knownCatalogPrice(name string) bool {
	return name == "per_request" || slices.ContainsFunc(catalogRates, func(rate struct{ usage, price, general string }) bool { return rate.price == name })
}

func validRuleName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.RuneCountInString(name) <= maxRuleNameRunes &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

type compiledCatalogRules struct {
	source      *CatalogRules
	tiers       []*catalogProgram
	adjustments []*catalogProgram
}

func invalidRule(kind string, index int, message string) error {
	return infraerrors.BadRequest("INVALID_PRICE_RULE", message).WithMetadata(map[string]string{
		"kind": kind, "index": strconv.Itoa(index),
	})
}

func (rules *CatalogRules) compile() (*compiledCatalogRules, error) {
	if rules == nil || len(rules.Tiers)+len(rules.Adjustments) == 0 && rules.MinCharge == nil {
		return nil, invalidRule("rules", 0, "Add at least one price tier, adjustment or minimum charge.")
	}
	if len(rules.Tiers) > maxCatalogRules || len(rules.Adjustments) > maxCatalogRules {
		return nil, invalidRule("rules", 0, "Use at most 20 price tiers and 20 adjustments.")
	}
	if rules.Combine != "" && rules.Combine != "all" && rules.Combine != "first" {
		return nil, invalidRule("rules", 0, "Unknown way to combine adjustments.")
	}
	if rules.MinCharge != nil && !validCatalogAmount(*rules.MinCharge) {
		return nil, invalidRule("rules", 0, "Enter a non-negative minimum charge.")
	}
	out := &compiledCatalogRules{source: rules}
	for i, tier := range rules.Tiers {
		if !validRuleName(tier.Name) {
			return nil, invalidRule("tier", i, "Name each price tier, with at most 40 characters.")
		}
		if len(tier.When) == 0 {
			return nil, invalidRule("tier", i, "Give each price tier a condition. The base prices cover every other request.")
		}
		if len(tier.Prices) == 0 {
			return nil, invalidRule("tier", i, "Set at least one price in each tier.")
		}
		for name, price := range tier.Prices {
			if !knownCatalogPrice(name) || !validCatalogAmount(price) {
				return nil, invalidRule("tier", i, "Enter non-negative prices up to 1000000000 in each tier.")
			}
		}
		program, err := compileConditions(tier.When)
		if err != nil {
			return nil, invalidRule("tier", i, infraerrors.Message(err))
		}
		out.tiers = append(out.tiers, program)
	}
	for i, adjustment := range rules.Adjustments {
		if !validRuleName(adjustment.Name) {
			return nil, invalidRule("adjustment", i, "Name each adjustment, with at most 40 characters.")
		}
		if adjustment.Multiplier == nil && adjustment.Fee == nil {
			return nil, invalidRule("adjustment", i, "Give each adjustment a multiplier or a fee per request.")
		}
		if m := adjustment.Multiplier; m != nil && !(*m >= 0 && *m <= maxCatalogMultiplier) {
			return nil, invalidRule("adjustment", i, "Use a multiplier between 0 and 1000.")
		}
		if adjustment.Fee != nil && !validCatalogAmount(*adjustment.Fee) {
			return nil, invalidRule("adjustment", i, "Enter a non-negative fee per request.")
		}
		program, err := compileConditions(adjustment.When)
		if err != nil {
			return nil, invalidRule("adjustment", i, infraerrors.Message(err))
		}
		out.adjustments = append(out.adjustments, program)
	}
	return out, nil
}

// compileConditions goes through the expression language, so a visual rule and
// the expression generated from it cannot disagree.
func compileConditions(when []CatalogCondition) (*catalogProgram, error) {
	expression, err := conditionsExpression(when)
	if err != nil {
		return nil, err
	}
	return compileCatalogExpression(expression)
}

func conditionsExpression(when []CatalogCondition) (string, error) {
	if len(when) > maxCatalogConditions {
		return "", invalidCatalog("Use at most 8 conditions in one rule.")
	}
	if len(when) == 0 {
		return "1", nil
	}
	parts := make([]string, len(when))
	for i := range when {
		part, err := when[i].expression()
		if err != nil {
			return "", err
		}
		parts[i] = part
	}
	return strings.Join(parts, " && "), nil
}

func expressionNumber(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

// oneOf spells "is one of". A trailing comparison keeps its own brackets.
func oneOf(values []string, item func(string) string) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = item(value)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, " || ") + ")"
}

func (c CatalogCondition) expression() (string, error) {
	comparison, compares := map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}[c.Op]
	if len(c.Values) > maxCatalogValues {
		return "", invalidCatalog("Use at most 20 values in one condition.")
	}
	switch c.Field {
	case "context", "output":
		if !compares || c.Value == nil || *c.Value < 0 || *c.Value > 1e9 || *c.Value != math.Trunc(*c.Value) {
			return "", invalidCatalog("Compare a token count with a whole number up to 1000000000.")
		}
		name := map[string]string{"context": "ctx", "output": "out"}[c.Field]
		return name + " " + comparison + " " + expressionNumber(*c.Value), nil
	case "time":
		return fmt.Sprintf("time_between(%s, %s)", strconv.Quote(c.From), strconv.Quote(c.To)), nil
	case "date":
		return fmt.Sprintf("date_between(%s, %s)", strconv.Quote(c.From), strconv.Quote(c.To)), nil
	case "weekday":
		if len(c.Values) == 0 || slices.ContainsFunc(c.Values, func(v string) bool { return len(v) != 1 || v < "0" || v > "6" }) {
			return "", invalidCatalog("Choose at least one day of the week.")
		}
		return oneOf(c.Values, func(v string) string { return "weekday == " + v }), nil
	case "service_tier":
		if len(c.Values) == 0 || slices.ContainsFunc(c.Values, func(v string) bool {
			return !slices.Contains([]string{"standard", "priority", "flex", OpenAIFastTierUltrafast}, v)
		}) {
			return "", invalidCatalog("Choose at least one service tier.")
		}
		return oneOf(c.Values, func(v string) string {
			if v == "standard" {
				v = ""
			}
			return "service_tier == " + strconv.Quote(v)
		}), nil
	case "effort":
		if len(c.Values) == 0 || slices.Contains(c.Values, "") {
			return "", invalidCatalog("Choose at least one reasoning effort.")
		}
		return oneOf(c.Values, func(v string) string { return "effort == " + strconv.Quote(v) }), nil
	case "param", "header":
		return c.requestExpression(comparison, compares)
	}
	return "", invalidCatalog("Unknown condition in a price rule.")
}

func (c CatalogCondition) requestExpression(comparison string, compares bool) (string, error) {
	field := c.Field + "(" + strconv.Quote(c.Key) + ")"
	if compares {
		if c.Value == nil || math.Abs(*c.Value) > 1e12 || math.IsNaN(*c.Value) {
			return "", invalidCatalog("Enter a number to compare the request field with.")
		}
		return field + " " + comparison + " " + expressionNumber(*c.Value), nil
	}
	switch c.Op {
	case "exists":
		return "exists(" + field + ")", nil
	case "missing":
		return "!exists(" + field + ")", nil
	case "is", "is_not", "contains":
		if len(c.Values) == 0 || slices.Contains(c.Values, "") {
			return "", invalidCatalog("Enter at least one value for the request field.")
		}
		match := oneOf(c.Values, func(v string) string {
			if c.Op == "contains" {
				return "has(" + field + ", " + strconv.Quote(v) + ")"
			}
			return field + " == " + strconv.Quote(v)
		})
		if c.Op == "is_not" {
			return "!(" + match + ")", nil
		}
		return match, nil
	}
	return "", invalidCatalog("Unknown comparison for a request field.")
}

// tierAt returns the prices that apply, or nil for the card's own.
func (r *compiledCatalogRules) tierAt(s *catalogScope) *CatalogTier {
	for i, program := range r.tiers {
		if program.evaluate(s) != 0 {
			return &r.source.Tiers[i]
		}
	}
	return nil
}

// adjust applies the adjustments and the minimum charge to a request's
// subtotal. Fees come after every multiplier, so a discount does not reduce
// them. They need a billed request: usage of zero stays free.
func (r *compiledCatalogRules) adjust(s *catalogScope, bd *CostBreakdown) {
	billed := 0.0
	if s.numbers["ctx"]+s.numbers["out"]+s.numbers["units"] > 0 {
		billed = s.numbers["requests"]
	}
	type charge struct {
		name   string
		amount float64
	}
	var fees []charge
	for i, program := range r.adjustments {
		if program.evaluate(s) == 0 {
			continue
		}
		rule := r.source.Adjustments[i]
		s.matched = append(s.matched, rule.Name)
		if rule.Multiplier != nil {
			applyCostBreakdownMultiplier(bd, *rule.Multiplier)
			s.trace("multiplier", rule.Name, *rule.Multiplier, bd.TotalCost)
		}
		if rule.Fee != nil {
			fees = append(fees, charge{rule.Name, *rule.Fee})
		}
		if r.source.Combine == "first" {
			break
		}
	}
	for _, fee := range fees {
		bd.TotalCost += fee.amount * billed
		s.trace("fee", fee.name, fee.amount, bd.TotalCost)
	}
	if floor := r.source.MinCharge; floor != nil && billed > 0 && bd.TotalCost < *floor {
		bd.minChargeTopUp = *floor - bd.TotalCost
		bd.TotalCost = *floor
		s.trace("min_charge", "", *floor, bd.TotalCost)
	}
}

// expression writes the same price as one expression, for an administrator
// who wants to go beyond the visual rules.
func (r *compiledCatalogRules) expression(t *CatalogTariff, p *ModelPricing) string {
	flat := func(price *float64) string {
		if price == nil || *price == 0 {
			return ""
		}
		return " + choose(units > 0, units, requests) * " + expressionNumber(*price)
	}
	amount := "base"
	if extra := flat(t.PerRequest); extra != "" {
		amount = "(base" + extra + ")"
	}
	for i := len(r.source.Tiers) - 1; i >= 0; i-- {
		tier := r.source.Tiers[i]
		when, _ := conditionsExpression(tier.When)
		extra := flat(t.PerRequest)
		if price, ok := tier.Prices["per_request"]; ok {
			extra = flat(&price)
		}
		amount = fmt.Sprintf("choose(%s, label(%s, %s), %s)", when, strconv.Quote(tier.Name), tierExpression(t.unitPrices(p, tier.Prices))+extra, amount)
	}
	var factors, fees []string
	multiplier, fee := "1", "0"
	for i := len(r.source.Adjustments) - 1; i >= 0; i-- {
		rule := r.source.Adjustments[i]
		when, _ := conditionsExpression(rule.When)
		name := strconv.Quote(rule.Name)
		m, f := 1.0, 0.0
		if rule.Multiplier != nil {
			m = *rule.Multiplier
		}
		if rule.Fee != nil {
			f = *rule.Fee
		}
		if r.source.Combine == "first" {
			multiplier = fmt.Sprintf("choose(%s, label(%s, %s), %s)", when, name, expressionNumber(m), multiplier)
			fee = fmt.Sprintf("choose(%s, %s, %s)", when, expressionNumber(f), fee)
			continue
		}
		factors = append(factors, fmt.Sprintf("choose(%s, label(%s, %s), 1)", when, name, expressionNumber(m)))
		if rule.Fee != nil {
			fees = append(fees, fmt.Sprintf("choose(%s, %s, 0)", when, expressionNumber(f)))
		}
	}
	if multiplier != "1" {
		factors = []string{multiplier}
	}
	if fee != "0" {
		fees = []string{fee}
	}
	slices.Reverse(factors)
	slices.Reverse(fees)
	out := strings.Join(append([]string{amount}, factors...), "\n  * ")
	if len(fees) > 0 {
		out += "\n  + choose(ctx + out + units > 0, requests, 0) * (" + strings.Join(fees, " + ") + ")"
	}
	if floor := r.source.MinCharge; floor != nil {
		out = fmt.Sprintf("max(%s, choose((ctx + out + units) * requests > 0, %s, 0))", out, expressionNumber(*floor))
	}
	return out
}

func tierExpression(units catalogVariables) string {
	terms := make([]string, 0, len(catalogRates))
	for _, rate := range catalogRates {
		if unit := units[rate.usage]; unit != 0 {
			terms = append(terms, rate.usage+" * "+expressionNumber(roundContextPrice(unit*1e6)))
		}
	}
	if len(terms) == 0 {
		return "0"
	}
	return "(" + strings.Join(terms, " + ") + ") / 1000000"
}

// contextTiers lists the unit prices of an ordinary request by context size,
// for the price tables: outside every period, without special parameters. The
// rules themselves describe the other requests.
func (r *catalogRule) contextTiers(p *ModelPricing) []ContextPricingTier {
	if r == nil || r.err != nil || r.rules == nil {
		return nil
	}
	tiers := make([]ContextPricingTier, 0, 4)
	for _, segment := range buildContextSegments(r.breakpoints()) {
		scope := &catalogScope{numbers: catalogVariables{"ctx": float64(segment.min + 1), "out": 1}}
		var prices map[string]float64
		for i, program := range r.rules.tiers {
			if !clockRule(r.rules.source.Tiers[i].When) && program.evaluate(scope) != 0 {
				prices = r.rules.source.Tiers[i].Prices
				break
			}
		}
		units, factor := r.tariff.unitPrices(p, prices), r.rules.ordinaryMultiplier(scope)
		unit := func(name string) *float64 { price := roundContextPrice(units[name] * factor); return &price }
		tiers = append(tiers, ContextPricingTier{
			MinTokens: segment.min, MaxTokens: segment.max,
			Input: unit("p"), Output: unit("c"), CacheRead: unit("cr"), CacheWrite: unit("cc"),
			CacheWrite1h: unit("cc1h"), CacheWrite12h: unit("cc12h"),
		})
	}
	tiers = mergeEqualContextTiers(tiers)
	applyContextTierLabels(tiers, contextBreakpointPlan{})
	return tiers
}

func (r *compiledCatalogRules) ordinaryMultiplier(s *catalogScope) float64 {
	factor := 1.0
	for i, program := range r.adjustments {
		rule := r.source.Adjustments[i]
		if clockRule(rule.When) || program.evaluate(s) == 0 {
			continue
		}
		if rule.Multiplier != nil {
			factor *= *rule.Multiplier
		}
		if r.source.Combine == "first" {
			break
		}
	}
	return factor
}

func clockRule(when []CatalogCondition) bool {
	return slices.ContainsFunc(when, func(c CatalogCondition) bool { return slices.Contains([]string{"time", "date", "weekday"}, c.Field) })
}

func (r *catalogRule) breakpoints() []int {
	var out []int
	switch {
	case r.rules != nil:
		for _, program := range slices.Concat(r.rules.tiers, r.rules.adjustments) {
			out = append(out, program.breakpoints...)
		}
	case r.program != nil:
		out = slices.Clone(r.program.breakpoints)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// displayPrices turns the rules into the plaza's price card, with one line for
// each context size.
func (r *catalogRule) displayPrices(p *ModelPricing) (*ChannelModelPricing, ContextPricingBasis) {
	if t := r.tariff; t.PerRequest != nil && p.InputPricePerToken == 0 && p.OutputPricePerToken == 0 {
		price := roundContextPrice(*t.PerRequest * r.rules.ordinaryMultiplier(&catalogScope{numbers: catalogVariables{"units": 1, "requests": 1}}))
		return &ChannelModelPricing{BillingMode: BillingModePerRequest, PerRequestPrice: &price}, ""
	}
	tiers := r.contextTiers(p)
	if len(tiers) == 0 {
		return nil, ""
	}
	overridden := func(name string) bool {
		return r.tariff.optionalPrices()[name] != nil || slices.ContainsFunc(r.rules.source.Tiers, func(tier CatalogTier) bool {
			_, ok := tier.Prices[name]
			return ok
		})
	}
	for i := range tiers {
		if !overridden("write_1h") {
			tiers[i].CacheWrite1h = nil
		}
		if !overridden("write_12h") {
			tiers[i].CacheWrite12h = nil
		}
	}
	basis := ContextPricingBasis("")
	if len(tiers) > 1 {
		basis = ContextPricingBasisWholeRequest
	}
	return plazaPricingFromSchedule(nil, &ContextPricingSchedule{Basis: basis, Tiers: tiers}), basis
}

// displayRates lists the card's extra prices that every context size shares.
// The others appear with the rules.
func (r *catalogRule) displayRates() *PlazaTokenRates {
	factor := r.rules.ordinaryMultiplier(&catalogScope{numbers: catalogVariables{"ctx": 1, "out": 1}})
	for _, segment := range buildContextSegments(r.breakpoints()) {
		if r.rules.ordinaryMultiplier(&catalogScope{numbers: catalogVariables{"ctx": float64(segment.min + 1), "out": 1}}) != factor {
			return &PlazaTokenRates{Storage: explicitTokenUnit(r.tariff.Storage)}
		}
	}
	card := *r.tariff
	for name, price := range map[string]**float64{
		"write_5m": &card.Write5m, "write_30m": &card.Write30m, "write_1h": &card.Write1h, "write_12h": &card.Write12h,
		"image_cached": &card.ImageCached, "audio_input": &card.AudioInput, "audio_cached": &card.AudioCached, "audio_output": &card.AudioOutput,
	} {
		shared := *price != nil && !slices.ContainsFunc(r.rules.source.Tiers, func(tier CatalogTier) bool {
			_, own := tier.Prices[name]
			return own
		})
		if !shared {
			*price = nil
			continue
		}
		scaled := **price * factor
		*price = &scaled
	}
	return card.publicRates()
}

// PlazaPriceRules is what a customer sees of the rules. Amounts are per token
// like every other price in the plaza.
type PlazaPriceRules struct {
	Timezone string `json:"timezone"`
	// Base holds the prices of a request that no tier matches.
	Base        map[string]float64     `json:"base"`
	Combine     string                 `json:"combine,omitempty"`
	Tiers       []PlazaPriceTier       `json:"tiers,omitempty"`
	Adjustments []PlazaPriceAdjustment `json:"adjustments,omitempty"`
	MinCharge   *float64               `json:"min_charge,omitempty"`
}

type PlazaPriceTier struct {
	Name   string             `json:"name"`
	When   []CatalogCondition `json:"when"`
	Prices map[string]float64 `json:"prices"`
}

type PlazaPriceAdjustment struct {
	Name       string             `json:"name"`
	When       []CatalogCondition `json:"when,omitempty"`
	Multiplier *float64           `json:"multiplier,omitempty"`
	Fee        *float64           `json:"fee,omitempty"`
	// Active says whether a rule about the clock applies right now.
	Active *bool `json:"active,omitempty"`
	// Included marks a rule that the listed prices already contain.
	Included bool `json:"included,omitempty"`
}

func (r *catalogRule) publicRules(p *ModelPricing, at time.Time) *PlazaPriceRules {
	if r == nil || r.err != nil || r.rules == nil {
		return nil
	}
	source := r.rules.source
	// Name the four general prices and every price that is set separately.
	listed := func(tier map[string]float64) map[string]float64 {
		units, prices, extra := r.tariff.unitPrices(p, tier), make(map[string]float64), r.tariff.optionalPrices()
		for _, rate := range catalogRates {
			_, own := tier[rate.price]
			if rate.general == "" || own || extra[rate.price] != nil {
				prices[rate.price] = roundContextPrice(units[rate.usage])
			}
		}
		if price, own := tier["per_request"]; own {
			prices["per_request"] = price
		} else if r.tariff.PerRequest != nil {
			prices["per_request"] = *r.tariff.PerRequest
		}
		return prices
	}
	out := &PlazaPriceRules{Timezone: r.tariff.Timezone, Base: listed(nil), Combine: source.Combine, MinCharge: source.MinCharge}
	for _, tier := range source.Tiers {
		out.Tiers = append(out.Tiers, PlazaPriceTier{Name: tier.Name, When: publicConditions(tier.When), Prices: listed(tier.Prices)})
	}
	scope := &catalogScope{numbers: catalogVariables{}}
	scope.setClock(at, r.location)
	for i, rule := range source.Adjustments {
		item := PlazaPriceAdjustment{Name: rule.Name, When: publicConditions(rule.When), Multiplier: rule.Multiplier, Fee: rule.Fee}
		item.Included = len(rule.When) == 0 && rule.Multiplier != nil
		if len(rule.When) > 0 && !slices.ContainsFunc(rule.When, func(c CatalogCondition) bool { return !clockRule([]CatalogCondition{c}) }) {
			active := r.rules.adjustments[i].evaluate(scope) != 0
			item.Active = &active
		}
		out.Adjustments = append(out.Adjustments, item)
	}
	return out
}

// publicConditions keeps the name and value of a header private. They can
// identify a partner or an internal client.
func publicConditions(when []CatalogCondition) []CatalogCondition {
	out := slices.Clone(when)
	for i := range out {
		if out[i].Field == "header" {
			out[i] = CatalogCondition{Field: "header"}
		}
	}
	return out
}
