package service

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // consistent IANA rules on minimal gateway images
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Profile is public metadata. It never authorizes a model, adds an endpoint
// to a router, or loads third-party assets in a customer's browser.
type CatalogProfile struct {
	Provider    string   `json:"provider,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Endpoints   []string `json:"endpoints,omitempty"`
	Status      string   `json:"status,omitempty"`
	Description string   `json:"description,omitempty"`
	// Specifications replace the automatic ones. Empty keeps the automatic value.
	ContextTokens   int      `json:"context_tokens,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
	Input           []string `json:"input,omitempty"`
	Output          []string `json:"output,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
}

var catalogIconID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,39}$`)

func normalizeCatalogProfile(p *CatalogProfile) error {
	p.Provider = strings.TrimSpace(p.Provider)
	if len(p.Provider) > 128 || strings.IndexFunc(p.Provider, unicode.IsControl) >= 0 {
		return invalidCatalog("Invalid display provider.")
	}
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	p.Description = strings.TrimSpace(p.Description)
	p.Icon = strings.TrimSpace(p.Icon)
	if len(p.DisplayName) > 256 || len(p.Description) > 4096 || (p.Icon != "" && !catalogIconID.MatchString(p.Icon)) || strings.IndexFunc(p.DisplayName, unicode.IsControl) >= 0 {
		return invalidCatalog("Invalid profile. Use a short title, a built-in icon ID or initials and plain text.")
	}
	switch p.Status {
	case "", "active", "preview", "hidden":
	default:
		return invalidCatalog("Unknown catalog display status.")
	}
	if p.ContextTokens < 0 || p.ContextTokens > 1e9 || p.MaxOutputTokens < 0 || p.MaxOutputTokens > 1e9 {
		return invalidCatalog("Token limits must be between 0 and 1000000000.")
	}
	for _, field := range []struct {
		values *[]string
		known  []string
	}{{&p.Input, modelModalities}, {&p.Output, modelModalities}, {&p.Capabilities, modelCapabilities}} {
		cleaned := pickKnown(field.known, *field.values)
		for _, value := range *field.values {
			if !slices.Contains(cleaned, value) {
				return invalidCatalog("Unknown modality or capability.")
			}
		}
		*field.values = cleaned
	}
	for _, list := range []*[]string{&p.Tags, &p.Endpoints} {
		if len(*list) > 32 {
			return invalidCatalog("Use at most 32 tags and 32 endpoint labels.")
		}
		seen := make(map[string]bool)
		cleaned := make([]string, 0, len(*list))
		for _, x := range *list {
			x = strings.TrimSpace(x)
			if x == "" || len(x) > 128 || strings.IndexFunc(x, unicode.IsControl) >= 0 {
				return invalidCatalog("Invalid tag or endpoint label.")
			}
			if !seen[x] {
				cleaned = append(cleaned, x)
				seen[x] = true
			}
		}
		*list = cleaned
	}
	return nil
}

// Prices use the model ledger per million tokens. PerRequest is per call, or
// per second, image and so on for a custom interface that measures them, and
// Storage is per million token-hours. Explicit zero is distinct from
// "not specified" on every optional dimension.
type CatalogTariff struct {
	Mode        string   `json:"mode"`
	PerRequest  *float64 `json:"per_request,omitempty"`
	Write5m     *float64 `json:"write_5m,omitempty"`
	Write1h     *float64 `json:"write_1h,omitempty"`
	Write30m    *float64 `json:"write_30m,omitempty"`
	Write12h    *float64 `json:"write_12h,omitempty"`
	ImageInput  *float64 `json:"image_input,omitempty"`
	ImageCached *float64 `json:"image_cached,omitempty"`
	ImageOutput *float64 `json:"image_output,omitempty"`
	AudioInput  *float64 `json:"audio_input,omitempty"`
	AudioCached *float64 `json:"audio_cached,omitempty"`
	AudioOutput *float64 `json:"audio_output,omitempty"`
	Storage     *float64 `json:"storage_per_hour,omitempty"`
	// Unit says what PerRequest pays for, when it is not one request. It is
	// shown next to the price and does not change the amount.
	Unit       string `json:"unit,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	Expression string `json:"expression,omitempty"`
	// TimePricing is an optional, reusable time-of-day multiplier. It applies
	// to every tariff mode, including token and per-request prices, and is kept
	// separate from Timezone used by expressions and visual rules.
	TimePricing *ChannelTimePricing `json:"time_pricing,omitempty"`
	// Rules belong to the "rules" mode.
	Rules *CatalogRules `json:"rules,omitempty"`
}

type catalogRule struct {
	tariff    *CatalogTariff
	location  *time.Location
	program   *catalogProgram
	rules     *compiledCatalogRules
	params    []string
	headers   []string
	readsTier bool
	err       error
}

// optionalPrices lists the prices that a card can add to its four base ones.
func (t *CatalogTariff) optionalPrices() map[string]*float64 {
	return map[string]*float64{
		"write_5m": t.Write5m, "write_30m": t.Write30m, "write_1h": t.Write1h, "write_12h": t.Write12h,
		"image_input": t.ImageInput, "image_cached": t.ImageCached, "image_output": t.ImageOutput,
		"audio_input": t.AudioInput, "audio_cached": t.AudioCached, "audio_output": t.AudioOutput,
	}
}

// unitPrices returns the price of one token for each separate quantity. The
// prices of a tier replace those of the card.
func (t *CatalogTariff) unitPrices(p *ModelPricing, tier map[string]float64) catalogVariables {
	prices := map[string]float64{
		"input": p.InputPricePerToken, "output": p.OutputPricePerToken,
		"read": p.CacheReadPricePerToken, "write": p.CacheCreationPricePerToken,
	}
	for name, price := range t.optionalPrices() {
		if price != nil {
			prices[name] = *price / 1e6
		}
	}
	for name, price := range tier {
		prices[name] = price / 1e6
	}
	units := make(catalogVariables, len(catalogRates))
	for _, rate := range catalogRates {
		unit, ok := prices[rate.price]
		if !ok {
			unit = prices[rate.general]
		}
		units[rate.usage] = unit
	}
	return units
}

func validCatalogAmount(v float64) bool { return v >= 0 && v <= 1e9 && !math.IsNaN(v) }
func (t *CatalogTariff) prices() []*float64 {
	return []*float64{t.ImageInput, t.ImageCached, t.ImageOutput, t.AudioInput, t.AudioCached, t.AudioOutput, t.Write5m, t.Write1h, t.Write30m, t.Write12h, t.Storage, t.PerRequest}
}
func (t *CatalogTariff) compile() *catalogRule {
	r := &catalogRule{tariff: t, location: time.UTC}
	for _, p := range t.prices() {
		if p != nil && !validCatalogAmount(*p) {
			r.err = invalidCatalog("Invalid extended price. Enter a non-negative amount up to 1000000000.")
			return r
		}
	}
	if err := validateCatalogTariffTimePricing(t); err != nil {
		r.err = invalidCatalog(err.Error())
		return r
	}
	switch t.Mode {
	case "per_request":
		if t.PerRequest == nil || *t.PerRequest <= 0 {
			r.err = invalidCatalog("A positive price per request is required.")
		}
	case "expression", "rules":
		if t.Timezone == "" || t.Timezone == "Local" || len(t.Timezone) > 80 {
			r.err = invalidCatalog("Choose a valid IANA time zone.")
			return r
		}
		loc, err := time.LoadLocation(t.Timezone)
		if err != nil {
			r.err = invalidCatalog("Choose a valid IANA time zone.")
			return r
		}
		r.location = loc
		programs := []*catalogProgram{}
		if t.Mode == "expression" {
			r.program, r.err = compileCatalogExpression(t.Expression)
			programs = append(programs, r.program)
		} else if r.rules, r.err = t.Rules.compile(); r.err == nil {
			programs = slices.Concat(r.rules.tiers, r.rules.adjustments)
		}
		if r.err != nil {
			return r
		}
		for _, program := range programs {
			r.params = append(r.params, program.params...)
			r.headers = append(r.headers, program.headers...)
			r.readsTier = r.readsTier || program.readsTier
		}
	case "token":
	default:
		r.err = invalidCatalog("Unknown catalog pricing mode.")
	}
	if t.Unit != "" && (t.Mode != "per_request" && t.Mode != "rules" || !slices.Contains(customAPIUnits, t.Unit)) {
		r.err = invalidCatalog("Unknown unit of the price.")
	}
	usesClock := t.Mode == "expression" || t.Mode == "rules"
	if t.Mode != "expression" && t.Expression != "" || t.Mode != "rules" && t.Rules != nil || !usesClock && t.Timezone != "" {
		r.err = invalidCatalog("The settings do not match the pricing mode.")
	}
	return r
}

func manualCatalogCard(before catalogCard, edit CatalogEdit) (catalogCard, error) {
	c := before
	if edit.Currency != "" {
		c.Currency = catalogCurrencyInput(edit.Currency)
		if c.Currency != "USD" && c.Currency != "CNY" {
			return c, invalidCatalog("Select USD or CNY as the original price currency.")
		}
	}
	if (edit.Profile != nil && edit.ClearProfile) || (edit.Tariff != nil && edit.ClearTariff) {
		return c, invalidCatalog("Cannot clear and replace the same setting.")
	}
	if edit.ClearProfile {
		c.Profile = nil
	}
	if edit.ClearTariff {
		c.Tariff = nil
	}
	if edit.Profile != nil {
		if err := normalizeCatalogProfile(edit.Profile); err != nil {
			return c, err
		}
		c.Profile = edit.Profile
	}
	if edit.Tariff != nil {
		c.Tariff = edit.Tariff
	}
	for _, v := range []*float64{edit.Input, edit.Output, edit.Read, edit.Write} {
		if v == nil || !validCatalogAmount(*v) {
			return c, invalidCatalog("Enter a non-negative price for each field (per million tokens).")
		}
	}
	priced := *edit.Input > 0 || *edit.Output > 0
	if t := c.Tariff; t != nil {
		rule := t.compile()
		if rule.err != nil {
			return c, rule.err
		}
		priced = priced || t.Mode == "expression" || t.Mode == "per_request" || t.PerRequest != nil && *t.PerRequest > 0 || *edit.Write > 0 || *edit.Read > 0
		for _, p := range []*float64{t.ImageInput, t.ImageCached, t.ImageOutput, t.AudioInput, t.AudioCached, t.AudioOutput, t.Write5m, t.Write1h, t.Write30m, t.Write12h} {
			priced = priced || p != nil && *p > 0
		}
		if t.Rules != nil {
			for _, tier := range t.Rules.Tiers {
				for _, price := range tier.Prices {
					priced = priced || price > 0
				}
			}
		}
	}
	if !priced {
		return c, invalidCatalog("At least one token rate must be positive.")
	}
	c.Source = "manual"
	c.Managed = true
	c.ImageOnly = false
	c.OverrideInput, c.OverrideOutput, c.OverrideRead, c.ExplicitWrite = true, true, true, true
	c.InputCostPerToken = *edit.Input / 1e6
	c.OutputCostPerToken = *edit.Output / 1e6
	c.CacheReadInputTokenCost = *edit.Read / 1e6
	c.CacheCreationInputTokenCost = *edit.Write / 1e6
	c.LiteLLMProvider = strings.TrimSpace(edit.Provider)
	if c.Mode == "" {
		c.Mode = "chat"
	}
	return c, nil
}

// Disjoint quantities. The quote endpoint accepts these same names, with
// no model-family guessing and no re-billing of cached or media subsets.
// "units" is what a custom interface measures, such as seconds of video.
var catalogUsageKeys = []string{"p", "c", "cr", "cc", "cc5m", "cc1h", "cc30m", "cc12h", "img", "ic", "io", "ai", "ac", "ao", "requests", "units"}

func catalogUsage(t UsageTokens, requests int) catalogVariables {
	split := func(total, image, audio int) (float64, float64, float64) {
		total = max(total, 0)
		image = min(total, max(image, 0))
		audio = min(total-image, max(audio, 0))
		return float64(total - image - audio), float64(image), float64(audio)
	}
	p, img, ai := split(t.InputTokens, t.ImageInputTokens, t.AudioInputTokens)
	c, io, ao := split(t.OutputTokens, t.ImageOutputTokens, t.AudioOutputTokens)
	cr, ic, ac := split(t.CacheReadTokens, t.ImageCacheReadTokens, t.AudioCacheReadTokens)
	v := catalogVariables{"p": p, "img": img, "ai": ai, "c": c, "io": io, "ao": ao, "cr": cr, "ic": ic, "ac": ac, "requests": float64(max(1, requests))}
	// Some providers supply only partitions, others supply an inclusive total.
	// A positive total is authoritative even for inconsistent upstream reports.
	remaining := max(0, t.CacheCreationTokens)
	take := func(n int) float64 {
		n = max(n, 0)
		if t.CacheCreationTokens > 0 {
			n = min(remaining, n)
			remaining -= n
		}
		return float64(n)
	}
	v["cc5m"] = take(t.CacheCreation5mTokens)
	v["cc1h"] = take(t.CacheCreation1hTokens)
	v["cc30m"] = take(t.CacheCreation30mTokens)
	v["cc12h"] = take(t.CacheCreation12hTokens)
	v["cc"] = float64(remaining)
	return v
}

// setClock fills in the local time of the settlement.
func (s *catalogScope) setClock(at time.Time, location *time.Location) {
	if at.IsZero() {
		at = time.Now()
	}
	local := at.In(location)
	for name, value := range map[string]int{
		"year": local.Year(), "month": int(local.Month()), "day": local.Day(),
		"hour": local.Hour(), "minute": local.Minute(), "weekday": int(local.Weekday()),
	} {
		s.numbers[name] = float64(value)
	}
}

func (s *catalogScope) setTotals() {
	v := s.numbers
	v["ctx"] = v["p"] + v["img"] + v["ai"] + v["cr"] + v["ic"] + v["ac"] + v["cc"] + v["cc5m"] + v["cc30m"] + v["cc1h"] + v["cc12h"]
	v["out"] = v["c"] + v["io"] + v["ao"]
}

// quantity is what a price per request multiplies: one per request, or the
// seconds, images and so on that a custom interface measured.
func (s *catalogScope) quantity() float64 {
	if units := s.numbers["units"]; units > 0 {
		return units
	}
	return s.numbers["requests"]
}

func (s *catalogScope) trace(kind, name string, value, amount float64) {
	if s.explain {
		s.steps = append(s.steps, CatalogQuoteStep{Kind: kind, Name: name, Value: value, Amount: amount})
	}
}

// subtotal prices the separate quantities without any rule about the request.
func subtotal(units, v catalogVariables) *CostBreakdown {
	cost := func(names ...string) (total float64) {
		for _, name := range names {
			total += v[name] * units[name]
		}
		return total
	}
	bd := &CostBreakdown{
		BillingMode:       string(BillingModeToken),
		InputCost:         cost("p", "ai"),
		ImageInputCost:    cost("img"),
		OutputCost:        cost("c", "ao"),
		ImageOutputCost:   cost("io"),
		CacheReadCost:     cost("cr", "ic", "ac"),
		CacheCreationCost: cost("cc", "cc5m", "cc1h", "cc30m", "cc12h"),
	}
	bd.TotalCost = bd.InputCost + bd.OutputCost + bd.ImageInputCost + bd.ImageOutputCost + bd.CacheReadCost + bd.CacheCreationCost
	return bd
}

func (r *catalogRule) cost(pricing *ModelPricing, s *catalogScope, at time.Time) (*CostBreakdown, error) {
	if r.err != nil {
		return nil, r.err
	}
	t := r.tariff
	s.setTotals()
	bd := subtotal(t.unitPrices(pricing, nil), s.numbers)
	s.numbers["base"] = bd.TotalCost
	switch t.Mode {
	case "per_request":
		bd = &CostBreakdown{BillingMode: string(BillingModePerRequest), TotalCost: s.quantity() * *t.PerRequest}
	case "rules":
		s.setClock(at, r.location)
		name, flat := "", t.PerRequest
		if tier := r.rules.tierAt(s); tier != nil {
			name = tier.Name
			s.matched = append(s.matched, name)
			bd = subtotal(t.unitPrices(pricing, tier.Prices), s.numbers)
			if price, ok := tier.Prices["per_request"]; ok {
				flat = &price
			}
		}
		if flat != nil {
			bd.TotalCost += s.quantity() * *flat
		}
		s.trace("tier", name, 0, bd.TotalCost)
		r.rules.adjust(s, bd)
	case "expression":
		s.setClock(at, r.location)
		amount := r.program.evaluate(s)
		if !validCatalogAmount(amount) {
			return nil, invalidCatalog("The price expression returned a negative, invalid or excessive amount.")
		}
		// Preserve the standard breakdown for proportions. A flat result with
		// no token base has no per-token allocation.
		if bd.TotalCost > 0 {
			applyCostBreakdownMultiplier(bd, amount/bd.TotalCost)
		}
		bd.TotalCost = amount
	}
	applyCatalogTariffTimePricing(t, bd, at)
	if !validCatalogAmount(bd.TotalCost) {
		return nil, invalidCatalog("Price exceeds the supported range.")
	}
	bd.PricingRule = strings.Join(s.matched, " · ")
	bd.ActualCost = bd.TotalCost
	return bd, nil
}

type CatalogQuoteInput struct {
	CatalogEdit
	StorageTokenHours float64          `json:"storage_token_hours"`
	Usage             map[string]int64 `json:"usage"`
	At                time.Time        `json:"at"`
	// The request that the usage belongs to. Request is a pasted body.
	ServiceTier string            `json:"service_tier"`
	Effort      string            `json:"effort"`
	Request     json.RawMessage   `json:"request"`
	Headers     map[string]string `json:"headers"`
	// Compare adds the same request at other context sizes.
	Compare bool `json:"compare"`
}
type CatalogQuote struct {
	Storage        float64 `json:"storage"`
	Amount         float64 `json:"amount"`
	Base           float64 `json:"base"`
	Currency       string  `json:"currency"`
	SourceAmount   float64 `json:"source_amount"`
	SourceCurrency string  `json:"source_currency"`
	// How the amount came about: the matching rules by name and, for visual
	// rules, each step.
	Matched []string           `json:"matched,omitempty"`
	Steps   []CatalogQuoteStep `json:"steps,omitempty"`
	Compare []CatalogQuoteRow  `json:"compare,omitempty"`
	// Expression is the draft's visual rules written as an expression.
	Expression string `json:"expression,omitempty"`
}
type CatalogQuoteStep struct {
	Kind   string  `json:"kind"`
	Name   string  `json:"name,omitempty"`
	Value  float64 `json:"value,omitempty"`
	Amount float64 `json:"amount"`
}
type CatalogQuoteRow struct {
	Context int      `json:"context"`
	Output  int      `json:"output"`
	Amount  float64  `json:"amount"`
	Matched []string `json:"matched,omitempty"`
}

// QuoteCatalogPrice does not save a card or fetch remote data. This quote is
// for the global standard tier, before account, channel and group multipliers.
func QuoteCatalogPrice(in CatalogQuoteInput) (CatalogQuote, error) {
	var out CatalogQuote
	if in.Reset || in.ProfileOnly || !validCatalogName(strings.TrimSpace(in.Model)) || len(in.Provider) > 128 {
		return out, invalidCatalog("Invalid model or provider.")
	}
	c, err := manualCatalogCard(catalogCard{}, in.CatalogEdit)
	if err != nil {
		return out, err
	}
	v := catalogVariables{}
	for _, key := range catalogUsageKeys {
		v[key] = 0
	}
	for key, count := range in.Usage {
		if _, ok := v[key]; !ok || count < 0 || count > 1e12 {
			return out, invalidCatalog("Invalid usage dimension or count.")
		}
		v[key] = float64(count)
	}
	v["requests"] = math.Max(1, v["requests"])
	t := c.Tariff
	if t == nil {
		t = &CatalogTariff{Mode: "token"}
	}
	p := c.basePricing()
	rule := t.compile()
	if rule.err != nil {
		return out, rule.err
	}
	header := make(http.Header, len(in.Headers))
	for name, value := range in.Headers {
		header.Set(name, value)
	}
	request := pricingRequestFields{rule.params, rule.headers}.read(header, in.Request)
	scope := func(v catalogVariables, explain bool) *catalogScope {
		return &catalogScope{numbers: v, tier: normalizeCatalogTier(in.ServiceTier), effort: strings.ToLower(strings.TrimSpace(in.Effort)), request: request, explain: explain}
	}
	main := scope(v, true)
	bd, err := rule.cost(p, main, in.At)
	if err != nil {
		return out, err
	}
	out.Matched, out.Steps = main.matched, main.steps
	if rule.rules != nil {
		out.Expression = rule.rules.expression(t, p)
	}
	if in.Compare {
		if out.Compare, err = rule.compareContexts(p, v, scope, in.At); err != nil {
			return out, err
		}
	}
	// Storage is billed separately from inference, after any expression. Do not
	// treat token-hours as input tokens or apply the expression a second time.
	if in.StorageTokenHours < 0 || in.StorageTokenHours > 1e12 || math.IsNaN(in.StorageTokenHours) {
		return out, invalidCatalog("Invalid storage token-hours.")
	}
	var storage float64
	if in.StorageTokenHours > 0 {
		if t.Storage == nil {
			return out, invalidCatalog("Set the draft storage rate to quote storage token-hours.")
		}
		storage = in.StorageTokenHours * (*t.Storage / 1e6)
		if !validCatalogAmount(bd.TotalCost + storage) {
			return out, invalidCatalog("Price exceeds the supported range.")
		}
	}
	out.Amount, out.Storage, out.Base = bd.TotalCost+storage, storage, v["base"]
	out.Currency = catalogOriginalCurrency(c.Currency, c.Domestic)
	out.SourceCurrency, out.SourceAmount = out.Currency, out.Amount
	return out, nil
}

// normalizeCatalogTier maps the names of the standard tier to an empty text.
func normalizeCatalogTier(tier string) string {
	switch tier = normalizeBillingServiceTier(tier); tier {
	case "standard", "default", "auto":
		return ""
	case "fast":
		return "priority"
	}
	return tier
}

// compareContexts quotes the same request at common context sizes and on both
// sides of each size where the price changes.
func (r *catalogRule) compareContexts(p *ModelPricing, usage catalogVariables, scope func(catalogVariables, bool) *catalogScope, at time.Time) ([]CatalogQuoteRow, error) {
	sizes := []int{1_000, 32_000, 128_000, 200_000, 1_000_000}
	for _, size := range r.breakpoints() {
		sizes = append(sizes, size, size+1)
	}
	slices.Sort(sizes)
	sizes = slices.Compact(sizes)
	output := usage["c"]
	if output <= 0 {
		output = 1_000
	}
	rows := make([]CatalogQuoteRow, 0, len(sizes))
	for _, size := range sizes {
		s := scope(catalogVariables{"p": float64(size), "c": output, "requests": 1}, false)
		bd, err := r.cost(p, s, at)
		if err != nil {
			return nil, err
		}
		rows = append(rows, CatalogQuoteRow{Context: size, Output: int(output), Amount: bd.TotalCost, Matched: s.matched})
	}
	return rows, nil
}

var errUnbillableCatalogTariff = infraerrors.InternalServer("CATALOG_TARIFF_UNBILLABLE", "The catalog tariff failed and no valid positive base charge is available.")

// All billing entry points use the same evaluation as the administrator quote.
// Explicit tariffs own their cache split, media rates and context thresholds.
// Vendor presets remain the default for cards without an operator tariff.
func (s *BillingService) priceUsage(p *ModelPricing, in CostInput, longContext bool) (*CostBreakdown, error) {
	settlement := settlementFactor(s.BillingSettlement(in.Ctx), p.sourceCurrency)
	rule := p.operatorRule
	if rule == nil {
		bd := s.computeTokenBreakdown(p, in.Tokens, in.RateMultiplier, in.ServiceTier, longContext)
		applyCostBreakdownMultiplier(bd, settlement)
		return bd, nil
	}
	scope := &catalogScope{
		numbers: catalogUsage(in.Tokens, in.RequestCount), tier: normalizeCatalogTier(in.ServiceTier),
		effort: strings.ToLower(strings.TrimSpace(in.ReasoningEffort)), request: pricingRequestFrom(in.Ctx),
	}
	if isPricingFollowUp(in.Ctx) {
		scope.numbers["requests"] = 0
	}
	if in.MeteredUnits > 0 {
		scope.numbers["units"] = in.MeteredUnits
	}
	at := in.PricingAt
	if scope.request != nil && !scope.request.at.IsZero() {
		at = scope.request.at
	}
	bd, err := rule.cost(p, scope, at)
	if err != nil {
		// A successful rule may intentionally charge zero. A failed rule needs
		// a positive fallback for this request's actual mix of usage.
		bd = subtotal(rule.tariff.unitPrices(p, nil), scope.numbers)
		if !validCatalogAmount(bd.TotalCost) || bd.TotalCost == 0 {
			return nil, errUnbillableCatalogTariff.WithCause(err)
		}
		logger.LegacyPrintf("service.pricing", "[Pricing] %s charged at its base prices: %v", in.Model, err)
	}
	// A rule about the service tier replaces the automatic multiplier.
	if bd.BillingMode != string(BillingModePerRequest) && !rule.readsTier {
		applyCostBreakdownMultiplier(bd, configuredServiceTierMultiplier(in.ServiceTier, p))
	}
	bd.ActualCost = bd.TotalCost * math.Max(0, in.RateMultiplier)
	applyCostBreakdownMultiplier(bd, settlement)
	return bd, nil
}

// addPricingRule collects the rules of every step of one request.
func (c *CostBreakdown) addPricingRule(rule string) {
	names := strings.Split(c.PricingRule, " · ")
	for _, name := range strings.Split(rule, " · ") {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	c.PricingRule = strings.TrimPrefix(strings.Join(names, " · "), " · ")
}

// addPricingStep combines the rules of the steps of one request. A minimum
// charge covers all steps together, so a later step first uses up what the
// minimum added to the first one.
func (c *CostBreakdown) addPricingStep(step *CostBreakdown) {
	c.addPricingRule(step.PricingRule)
	c.minChargeTopUp += step.minChargeTopUp
	if step.minChargeTopUp > 0 || step.TotalCost <= 0 {
		return
	}
	if covered := math.Min(c.minChargeTopUp, step.TotalCost); covered > 0 {
		c.minChargeTopUp -= covered
		c.TotalCost -= covered
		c.ActualCost -= covered * step.ActualCost / step.TotalCost
	}
}

// billingTierLabel fits the usage log column of 50 characters.
func (c *CostBreakdown) billingTierLabel() *string {
	if c.PricingRule == "" {
		return nil
	}
	label := []rune(c.PricingRule)
	if len(label) > 50 {
		label = append(label[:49], '…')
	}
	text := string(label)
	return &text
}

func (p *LiteLLMModelPricing) UsesDomesticLedger() bool {
	return p != nil && p.domesticLedgerModel != ""
}
