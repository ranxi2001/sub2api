package service

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // consistent IANA rules on minimal gateway images
	"unicode"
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

// Prices use the model ledger per million tokens. PerRequest is per call and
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
	Timezone    string   `json:"timezone,omitempty"`
	Expression  string   `json:"expression,omitempty"`
}

type catalogRule struct {
	tariff   *CatalogTariff
	location *time.Location
	evaluate catalogNumber
	err      error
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
	switch t.Mode {
	case "per_request":
		if t.PerRequest == nil || *t.PerRequest <= 0 {
			r.err = invalidCatalog("A positive price per request is required.")
		}
	case "expression":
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
		r.evaluate, r.err = compileCatalogExpression(t.Expression)
	case "token":
	default:
		r.err = invalidCatalog("Unknown catalog pricing mode.")
	}
	if t.Mode != "expression" && (t.Expression != "" || t.Timezone != "") {
		r.err = invalidCatalog("Only expression pricing accepts an expression or time zone.")
	}
	return r
}

func manualCatalogCard(before catalogCard, edit CatalogEdit) (catalogCard, error) {
	c := before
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
		priced = priced || t.Mode != "token" || *edit.Write > 0 || *edit.Read > 0
		for _, p := range []*float64{t.ImageInput, t.ImageCached, t.ImageOutput, t.AudioInput, t.AudioCached, t.AudioOutput, t.Write5m, t.Write1h, t.Write30m, t.Write12h} {
			priced = priced || p != nil && *p > 0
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
var catalogUsageKeys = []string{"p", "c", "cr", "cc", "cc5m", "cc1h", "cc30m", "cc12h", "img", "ic", "io", "ai", "ac", "ao", "requests"}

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

func (r *catalogRule) cost(pricing *ModelPricing, v catalogVariables, at time.Time) (*CostBreakdown, error) {
	if r.err != nil {
		return nil, r.err
	}
	t := r.tariff
	unit := func(price *float64, base float64) float64 {
		if price != nil {
			return *price / 1e6
		}
		return base
	}
	in, out, read, write := pricing.InputPricePerToken, pricing.OutputPricePerToken, pricing.CacheReadPricePerToken, pricing.CacheCreationPricePerToken
	bd := &CostBreakdown{
		BillingMode:       string(BillingModeToken),
		InputCost:         v["p"]*in + v["ai"]*unit(t.AudioInput, in),
		ImageInputCost:    v["img"] * unit(t.ImageInput, in),
		OutputCost:        v["c"]*out + v["ao"]*unit(t.AudioOutput, out),
		ImageOutputCost:   v["io"] * unit(t.ImageOutput, out),
		CacheReadCost:     v["cr"]*read + v["ic"]*unit(t.ImageCached, read) + v["ac"]*unit(t.AudioCached, read),
		CacheCreationCost: v["cc"]*write + v["cc5m"]*unit(t.Write5m, write) + v["cc1h"]*unit(t.Write1h, write) + v["cc30m"]*unit(t.Write30m, write) + v["cc12h"]*unit(t.Write12h, write),
	}
	bd.TotalCost = bd.InputCost + bd.OutputCost + bd.ImageInputCost + bd.ImageOutputCost + bd.CacheReadCost + bd.CacheCreationCost
	v["base"] = bd.TotalCost
	switch t.Mode {
	case "per_request":
		bd = &CostBreakdown{BillingMode: string(BillingModePerRequest), TotalCost: v["requests"] * *t.PerRequest}
	case "expression":
		if at.IsZero() {
			at = time.Now()
		}
		local := at.In(r.location)
		v["hour"], v["minute"], v["weekday"] = float64(local.Hour()), float64(local.Minute()), float64(local.Weekday())
		amount := r.evaluate(v)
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
	if !validCatalogAmount(bd.TotalCost) {
		return nil, invalidCatalog("Price exceeds the supported range.")
	}
	bd.ActualCost = bd.TotalCost
	return bd, nil
}

type CatalogQuoteInput struct {
	CatalogEdit
	StorageTokenHours float64          `json:"storage_token_hours"`
	Usage             map[string]int64 `json:"usage"`
	At                time.Time        `json:"at"`
}
type CatalogQuote struct {
	Storage  float64 `json:"storage"`
	Amount   float64 `json:"amount"`
	Base     float64 `json:"base"`
	Currency string  `json:"currency"`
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
	p := &ModelPricing{InputPricePerToken: c.InputCostPerToken, OutputPricePerToken: c.OutputCostPerToken, CacheReadPricePerToken: c.CacheReadInputTokenCost, CacheCreationPricePerToken: c.CacheCreationInputTokenCost}
	bd, err := t.compile().cost(p, v, in.At)
	if err != nil {
		return out, err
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
	return CatalogQuote{Amount: bd.TotalCost + storage, Storage: storage, Base: v["base"], Currency: "USD"}, nil
}

// All billing entry points use the same evaluation as the administrator quote.
// Explicit tariffs own their cache split, media rates and context thresholds.
// Vendor presets remain the default for cards without an operator tariff.
func (s *BillingService) priceUsage(p *ModelPricing, in CostInput, longContext bool) (*CostBreakdown, error) {
	if p.operatorRule == nil {
		return s.computeTokenBreakdown(p, in.Tokens, in.RateMultiplier, in.ServiceTier, longContext), nil
	}
	bd, err := p.operatorRule.cost(p, catalogUsage(in.Tokens, in.RequestCount), in.PricingAt)
	if err != nil {
		return nil, err
	}
	if bd.BillingMode != string(BillingModePerRequest) {
		applyCostBreakdownMultiplier(bd, configuredServiceTierMultiplier(in.ServiceTier, p))
	}
	bd.ActualCost = bd.TotalCost * math.Max(0, in.RateMultiplier)
	return bd, nil
}

func (p *LiteLLMModelPricing) UsesDomesticLedger() bool {
	return p != nil && p.domesticLedgerModel != ""
}
