package service

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func sampleCatalogRules() *CatalogRules {
	return &CatalogRules{
		Tiers: []CatalogTier{
			{Name: "超长上下文", When: []CatalogCondition{{Field: "context", Op: "gt", Value: catalogUSD(200_000)}}, Prices: map[string]float64{"input": 2, "output": 3, "read": 0.2, "write": 6}},
			{Name: "思考模式", When: []CatalogCondition{{Field: "param", Key: "thinking.type", Op: "is", Values: []string{"enabled", "adaptive"}}}, Prices: map[string]float64{"output": 5}},
		},
		Adjustments: []CatalogAdjustment{
			{Name: "夜间优惠", When: []CatalogCondition{{Field: "time", From: "23:00", To: "08:00"}}, Multiplier: catalogUSD(0.5)},
			{Name: "周末优惠", When: []CatalogCondition{{Field: "weekday", Values: []string{"0", "6"}}}, Multiplier: catalogUSD(0.8)},
			{Name: "联网搜索", When: []CatalogCondition{{Field: "param", Key: "tools.*.type", Op: "contains", Values: []string{"web_search"}}}, Fee: catalogUSD(0.01)},
		},
	}
}

func rulesEdit(rules *CatalogRules) CatalogEdit {
	return testCatalogEdit(&CatalogTariff{Mode: "rules", Timezone: "Asia/Shanghai", Rules: rules})
}

func TestCatalogRulesQuote(t *testing.T) {
	workday := time.Date(2026, 1, 7, 4, 0, 0, 0, time.UTC) // Wednesday noon in Shanghai.
	night := time.Date(2026, 1, 7, 16, 0, 0, 0, time.UTC)  // Midnight, so the range has crossed it.
	saturdayNight := time.Date(2026, 1, 9, 16, 30, 0, 0, time.UTC)
	thinking := `{"thinking":{"type":"adaptive"}}`
	search := `{"tools":[{"type":"function"},{"type":"web_search_20260209"}]}`
	for _, tt := range []struct {
		name    string
		usage   map[string]int64
		at      time.Time
		request string
		combine string
		floor   *float64
		want    float64
		matched []string
	}{
		{name: "base", usage: map[string]int64{"p": 200_000, "c": 1000}, at: workday, want: 0.202},
		{name: "cache counts as context", usage: map[string]int64{"p": 1, "cr": 200_000, "c": 1000}, at: workday, want: 0.000002 + 0.04 + 0.003, matched: []string{"超长上下文"}},
		{name: "first tier wins", usage: map[string]int64{"p": 300_000, "c": 1000}, at: workday, request: thinking, want: 0.603, matched: []string{"超长上下文"}},
		{name: "tier inherits", usage: map[string]int64{"p": 1000, "c": 1000}, at: workday, request: thinking, want: 0.006, matched: []string{"思考模式"}},
		{name: "night", usage: map[string]int64{"p": 1000}, at: night, want: 0.0005, matched: []string{"夜间优惠"}},
		{name: "stacked", usage: map[string]int64{"p": 1000}, at: saturdayNight, want: 0.0004, matched: []string{"夜间优惠", "周末优惠"}},
		{name: "first only", usage: map[string]int64{"p": 1000}, at: saturdayNight, combine: "first", want: 0.0005, matched: []string{"夜间优惠"}},
		{name: "fee is not discounted", usage: map[string]int64{"p": 1000}, at: night, request: search, want: 0.0105, matched: []string{"夜间优惠", "联网搜索"}},
		{name: "minimum", usage: map[string]int64{"p": 1000}, at: night, floor: catalogUSD(0.002), want: 0.002, matched: []string{"夜间优惠"}},
		{name: "no usage, no fee", usage: map[string]int64{"requests": 1}, at: workday, request: search, floor: catalogUSD(1), want: 0, matched: []string{"联网搜索"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rules := sampleCatalogRules()
			rules.Combine, rules.MinCharge = tt.combine, tt.floor
			quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: rulesEdit(rules), Usage: tt.usage, At: tt.at, Request: json.RawMessage(tt.request)})
			require.NoError(t, err)
			require.InDelta(t, tt.want, quote.Amount, 1e-12)
			require.Equal(t, tt.matched, quote.Matched)
			require.NotEmpty(t, quote.Steps)
			require.InDelta(t, quote.Amount, quote.Steps[len(quote.Steps)-1].Amount, 1e-12)
		})
	}
}

// An administrator can convert visual rules into an expression. Both must
// charge the same for every request.
func TestCatalogRulesMatchGeneratedExpression(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 11))
	pick := func(values ...string) string { return values[random.IntN(len(values))] }
	condition := func() CatalogCondition {
		switch random.IntN(9) {
		case 0:
			return CatalogCondition{Field: "context", Op: pick("gt", "gte", "lt", "lte"), Value: catalogUSD(float64(random.IntN(400) * 1000))}
		case 1:
			return CatalogCondition{Field: "output", Op: pick("gt", "lte"), Value: catalogUSD(float64(random.IntN(4000)))}
		case 2:
			return CatalogCondition{Field: "time", From: pick("23:00", "09:30", "00:00"), To: pick("08:00", "18:15", "24:00")}
		case 3:
			return CatalogCondition{Field: "weekday", Values: []string{pick("0", "1", "2"), pick("3", "4", "5", "6")}}
		case 4:
			return CatalogCondition{Field: "date", From: pick("", "2026-02-01"), To: pick("2026-06-30", "2026-12-31")}
		case 5:
			return CatalogCondition{Field: "service_tier", Values: []string{pick("standard", "priority", "flex")}}
		case 6:
			return CatalogCondition{Field: "effort", Values: []string{pick("low", "high"), "max"}}
		case 7:
			return CatalogCondition{Field: "param", Key: pick("a.b", "stream", "list.*.type"), Op: pick("is", "is_not", "contains", "exists", "missing"), Values: []string{pick("x", "true", `q"\`)}}
		}
		return CatalogCondition{Field: pick("param", "header"), Key: pick("n", "x-n"), Op: pick("gt", "lte"), Value: catalogUSD(float64(random.IntN(5)))}
	}
	conditions := func(least int) []CatalogCondition {
		out := make([]CatalogCondition, least+random.IntN(3))
		for i := range out {
			out[i] = condition()
		}
		return out
	}
	price := func() float64 { return float64(random.IntN(5000)) / 100 }
	charged := 0
	for range 3000 {
		rules := &CatalogRules{Combine: pick("", "all", "first")}
		for i := range random.IntN(4) {
			rules.Tiers = append(rules.Tiers, CatalogTier{Name: "tier " + string(rune('a'+i)), When: conditions(1), Prices: map[string]float64{pick("input", "output", "write"): price(), pick("read", "write_1h", "audio_input", "image_output"): price()}})
		}
		for i := range random.IntN(4) {
			rule := CatalogAdjustment{Name: "rule " + string(rune('a'+i)), When: conditions(0)}
			if kind := random.IntN(3); kind != 1 {
				rule.Multiplier = catalogUSD(float64(random.IntN(30)) / 10)
				if kind == 2 {
					rule.Fee = catalogUSD(price())
				}
			} else {
				rule.Fee = catalogUSD(price())
			}
			rules.Adjustments = append(rules.Adjustments, rule)
		}
		if random.IntN(3) == 0 || len(rules.Tiers)+len(rules.Adjustments) == 0 {
			rules.MinCharge = catalogUSD(price())
		}
		edit := rulesEdit(rules)
		edit.Tariff.AudioInput = catalogUSD(price())
		in := CatalogQuoteInput{CatalogEdit: edit,
			Usage:       map[string]int64{"p": int64(random.IntN(300_000)), "c": int64(random.IntN(5000)), "cr": int64(random.IntN(200_000)), "cc": int64(random.IntN(9000)), "cc1h": int64(random.IntN(9000)), "ai": int64(random.IntN(900)), "io": int64(random.IntN(900)), "requests": int64(random.IntN(4))},
			At:          time.Date(2026, time.Month(1+random.IntN(12)), 1+random.IntN(28), random.IntN(24), random.IntN(60), 0, 0, time.UTC),
			ServiceTier: pick("", "priority", "fast", "flex", "default"), Effort: pick("", "low", "high", "max"),
			Request: json.RawMessage(pick("", `{"a":{"b":"x"},"n":3}`, `{"stream":true,"list":[{"type":"y"},{"type":"x"}]}`, `{"a":{"b":"q\"\\"},"n":"text"}`)),
			Headers: map[string]string{"X-N": pick("1", "4", "none")},
		}
		if random.IntN(20) == 0 {
			in.Usage = map[string]int64{"requests": 1}
		}
		visual, err := QuoteCatalogPrice(in)
		require.NoError(t, err)
		in.Tariff = &CatalogTariff{Mode: "expression", Timezone: edit.Tariff.Timezone, AudioInput: edit.Tariff.AudioInput, Expression: visual.Expression}
		written, err := QuoteCatalogPrice(in)
		require.NoError(t, err, visual.Expression)
		require.InDelta(t, visual.Amount, written.Amount, 1e-9*(1+visual.Amount), visual.Expression)
		if visual.Amount > 0 {
			charged++
		}
	}
	require.Greater(t, charged, 2000)
}

func TestCatalogRulesValidation(t *testing.T) {
	when := []CatalogCondition{{Field: "context", Op: "gt", Value: catalogUSD(1)}}
	many := make([]CatalogTier, maxCatalogRules+1)
	for name, rules := range map[string]*CatalogRules{
		"missing":          nil,
		"empty":            {},
		"too many":         {Tiers: many},
		"unnamed":          {Tiers: []CatalogTier{{When: when, Prices: map[string]float64{"input": 1}}}},
		"no condition":     {Tiers: []CatalogTier{{Name: "a", Prices: map[string]float64{"input": 1}}}},
		"no price":         {Tiers: []CatalogTier{{Name: "a", When: when}}},
		"unknown price":    {Tiers: []CatalogTier{{Name: "a", When: when, Prices: map[string]float64{"storage": 1}}}},
		"negative price":   {Tiers: []CatalogTier{{Name: "a", When: when, Prices: map[string]float64{"input": -1}}}},
		"no effect":        {Adjustments: []CatalogAdjustment{{Name: "a"}}},
		"large multiplier": {Adjustments: []CatalogAdjustment{{Name: "a", Multiplier: catalogUSD(1001)}}},
		"negative fee":     {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(-1)}}},
		"combine":          {Combine: "last", MinCharge: catalogUSD(1)},
		"negative floor":   {MinCharge: catalogUSD(-1)},
		"field":            {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "user"}}}}},
		"fraction":         {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "context", Op: "gt", Value: catalogUSD(1.5)}}}}},
		"time":             {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "time", From: "8:00", To: "09:00"}}}}},
		"same time":        {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "time", From: "08:00", To: "08:00"}}}}},
		"date order":       {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "date", From: "2026-02-01", To: "2026-01-01"}}}}},
		"weekday":          {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "weekday", Values: []string{"7"}}}}}},
		"tier value":       {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "service_tier", Values: []string{"gold"}}}}}},
		"path":             {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "param", Key: "a..b", Op: "exists"}}}}},
		"secret header":    {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "header", Key: "X-Api-Key", Op: "exists"}}}}},
		"empty value":      {Adjustments: []CatalogAdjustment{{Name: "a", Fee: catalogUSD(1), When: []CatalogCondition{{Field: "param", Key: "a", Op: "is", Values: []string{""}}}}}},
	} {
		_, err := manualCatalogCard(catalogCard{}, rulesEdit(rules))
		require.Error(t, err, name)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err), name)
	}
	for _, tariff := range []*CatalogTariff{
		{Mode: "token", Rules: sampleCatalogRules()},
		{Mode: "token", Timezone: "UTC"},
		{Mode: "rules", Timezone: "UTC", Rules: sampleCatalogRules(), Expression: "base"},
		{Mode: "rules", Rules: sampleCatalogRules()},
	} {
		_, err := manualCatalogCard(catalogCard{}, testCatalogEdit(tariff))
		require.Error(t, err)
	}
	// The editor uses the index to mark the rule.
	rules := sampleCatalogRules()
	rules.Adjustments[1].Multiplier = nil
	_, err := manualCatalogCard(catalogCard{}, rulesEdit(rules))
	require.Equal(t, "INVALID_PRICE_RULE", infraerrors.Reason(err))
	require.Equal(t, map[string]string{"kind": "adjustment", "index": "1"}, infraerrors.FromError(err).Metadata)
}

func TestCatalogExpressionLanguage(t *testing.T) {
	at := time.Date(2026, 3, 5, 14, 30, 0, 0, time.UTC)
	for expression, want := range map[string]float64{
		"ctx + out":         1700,
		"month * 100 + day": 305,
		"choose(service_tier == \"priority\", 2, 1)":              2,
		"choose(effort == \"HIGH\", 2, 1)":                        2,
		"choose(param(\"stream\"), 3, 4)":                         3,
		"param(\"n\") * 2":                                        14,
		"param(\"missing\") + 1":                                  1,
		"param(\"n\") > 6":                                        1,
		"param(\"missing\") < 6":                                  0,
		"param(\"missing\") != \"x\"":                             1,
		"param(\"tools.*.type\") == \"web_search\"":               1,
		"has(param(\"tools.*.type\"), \"SEARCH\")":                1,
		"exists(param(\"tools.1\")) + exists(param(\"tools.2\"))": 1,
		"exists(header(\"X-Plan\"))":                              1,
		"time_between(\"14:30\", \"14:31\")":                      1,
		"time_between(\"14:31\", \"14:30\")":                      0,
		"time_between(\"12:00\", \"24:00\")":                      1,
		"date_between(\"2026-03-05\", \"\")":                      1,
		"date_between(\"\", \"2026-03-04\")":                      0,
		"min(5, 3, 4) + max(1, 2, 9)":                             12,
		"abs(-2) + floor(1.7) + ceil(1.2) + round(2.5)":           8,
		"label(\"a\", 1) +\n\tlabel(\"b\", 2)\r\n":                3,
		"\"https://example.invalid/*\" != param(\"n\")":           1,
	} {
		edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: expression})
		quote, err := QuoteCatalogPrice(CatalogQuoteInput{CatalogEdit: edit, At: at, ServiceTier: "fast", Effort: "high",
			Usage:   map[string]int64{"p": 1000, "cr": 500, "c": 200},
			Request: json.RawMessage(`{"stream":true,"n":7,"tools":[{"type":"function"},{"type":"web_search"}]}`),
			Headers: map[string]string{"x-plan": "gold"}})
		require.NoError(t, err, expression)
		require.InDelta(t, want, quote.Amount, 1e-12, expression)
	}
	for expression, want := range map[string]struct{ kind, name, position string }{
		"base * 价格":                {"unknown_name", "价格", "7"},
		"\"长\" == effort + foo(1)": {"unknown_function", "foo", "16"},
		"base *\n  (p +":           {"syntax", "", "13"},
		"max(1)":                   {"arguments", "max", "0"},
		"base / p":                 {"divisor", "", "7"},
		"base // half":             {"syntax", "", "5"},
		"1 + param(\"a b\")":       {"param", "a b", "10"},
		"choose(effort, \"x\", 1)": {"text", "x", "15"},
		"effort < \"high\"":        {"text", "", "7"},
		"base % 2":                 {"operator", "%", "5"},
		"label(\"a\\nb\", 1)":      {"label", "a\nb", "6"},
		"":                         {"empty", "", "0"},
	} {
		_, err := compileCatalogExpression(expression)
		require.Error(t, err, expression)
		require.Equal(t, "INVALID_PRICE_EXPRESSION", infraerrors.Reason(err))
		require.Equal(t, map[string]string{"kind": want.kind, "name": want.name, "position": want.position}, infraerrors.FromError(err).Metadata, expression)
	}
}

func TestCatalogQuoteCompare(t *testing.T) {
	in := CatalogQuoteInput{CatalogEdit: rulesEdit(sampleCatalogRules()), Compare: true, At: time.Date(2026, 1, 7, 4, 0, 0, 0, time.UTC), Usage: map[string]int64{"p": 10, "c": 2000}}
	quote, err := QuoteCatalogPrice(in)
	require.NoError(t, err)
	byContext := map[int]CatalogQuoteRow{}
	for _, row := range quote.Compare {
		byContext[row.Context] = row
	}
	require.InDelta(t, 0.204, byContext[200_000].Amount, 1e-12)
	require.Empty(t, byContext[200_000].Matched)
	require.InDelta(t, 0.400002+0.006, byContext[200_001].Amount, 1e-12)
	require.Equal(t, []string{"超长上下文"}, byContext[200_001].Matched)
	in.Tariff = &CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "choose(ctx >= 128000, 2, 1)"}
	quote, err = QuoteCatalogPrice(in)
	require.NoError(t, err)
	var sizes []int
	for _, row := range quote.Compare {
		sizes = append(sizes, row.Context)
	}
	require.Equal(t, []int{1_000, 32_000, 127_999, 128_000, 200_000, 1_000_000}, sizes)
}

func TestPricingRequestFields(t *testing.T) {
	fields := pricingRequestFields{
		params:  []string{"thinking.budget_tokens", "generationConfig.thinkingConfig.thinkingLevel", "tools.*.type", "messages", "gone", "text"},
		headers: []string{"x-plan"},
	}
	long := strings.Repeat("长", 200)
	header := http.Header{"X-Plan": {"gold"}, "Authorization": {"Bearer secret"}}
	body, err := json.Marshal(map[string]any{
		"thinking": map[string]any{"budget_tokens": 4096}, "generation_config": map[string]any{"thinking_config": map[string]any{"thinking_level": "HIGH"}},
		"tools": make([]map[string]string, 200), "messages": []string{"private"}, "gone": nil, "text": long,
	})
	require.NoError(t, err)
	got := fields.read(header, body)
	require.Equal(t, []string{"4096"}, got.param("thinking.budget_tokens"))
	require.Equal(t, []string{"HIGH"}, got.param("generationConfig.thinkingConfig.thinkingLevel"))
	require.Empty(t, got.param("tools.*.type"))
	require.Equal(t, []string{""}, got.param("messages"), "content is never copied")
	require.Empty(t, got.param("gone"))
	require.Len(t, got.param("text")[0], 255)
	require.Equal(t, map[string][]string{"x-plan": {"gold"}}, got.Headers)

	tools := `{"tools":[` + strings.TrimSuffix(strings.Repeat(`{"type":"a"},`, 200), ",") + `]}`
	require.Len(t, fields.read(nil, []byte(tools)).param("tools.*.type"), maxPricingFieldValues)
	last := pricingRequestFields{params: []string{"a"}}.read(nil, []byte(`{"a":"first","a":"last"}`))
	require.Equal(t, []string{"last"}, last.param("a"))
	require.Empty(t, fields.read(nil, []byte(`{"text":`)).Params)
	require.Nil(t, (*PricingRequest)(nil).param("a"))
	for path, valid := range map[string]bool{"a.*.b-c_d": true, "*": true, "": false, "a.": false, "a.#.b": false, "a|b": false, "a.b.c.d.e.f.g.h": true, "a.b.c.d.e.f.g.h.i": false} {
		require.Equal(t, valid, validPricingParam(path), path)
	}
}

func TestCatalogRulesRuntime(t *testing.T) {
	rules := sampleCatalogRules()
	rules.Adjustments = append(rules.Adjustments, CatalogAdjustment{Name: "Fast", When: []CatalogCondition{{Field: "service_tier", Values: []string{"priority"}}}, Multiplier: catalogUSD(3)})
	edit := rulesEdit(rules)
	_, s := catalogBilling(t, edit)
	noon := time.Date(2026, 1, 7, 4, 0, 0, 0, time.UTC)
	body := []byte(`{"thinking":{"type":"enabled"},"tools":[{"type":"web_search"}]}`)
	ctx := s.WithPricingRequest(context.Background(), nil, body)
	// Usage is recorded in another task, with its own context.
	ctx = CopyPricingRequest(ctx, context.Background())
	in := CostInput{Ctx: ctx, Model: edit.Model, Tokens: UsageTokens{InputTokens: 1000, OutputTokens: 1000}, RateMultiplier: 2, PricingAt: noon, ServiceTier: "priority", Resolver: NewModelPricingResolver(nil, s)}
	bd, err := s.CalculateCostUnified(in)
	require.NoError(t, err)
	// The rule owns the service tier, so there is no second multiplier.
	require.InDelta(t, 0.006*3+0.01, bd.TotalCost, 1e-12)
	require.InDelta(t, 2*bd.TotalCost, bd.ActualCost, 1e-12)
	require.InDelta(t, 0.015, bd.OutputCost, 1e-12)
	require.Equal(t, "思考模式 · 联网搜索 · Fast", *bd.billingTierLabel())

	// Without a rule about the tier, the automatic multiplier stays.
	plain, billing := sampleCatalogRules(), (*BillingService)(nil)
	_, billing = catalogBilling(t, rulesEdit(plain))
	in.Resolver = NewModelPricingResolver(nil, billing)
	automatic, err := billing.CalculateCostUnified(in)
	require.NoError(t, err)
	pricing, err := billing.GetModelPricing(edit.Model)
	require.NoError(t, err)
	require.InDelta(t, 0.016*configuredServiceTierMultiplier("priority", pricing), automatic.TotalCost, 1e-12)

	// Both paths that price a request agree, including one without a resolver.
	direct, err := s.CalculateTokenCostForRequest(TokenCostRequest{Ctx: ctx, Model: edit.Model, Tokens: in.Tokens, RateMultiplier: 2, PricingAt: noon, ServiceTier: "priority"})
	require.NoError(t, err)
	require.InDelta(t, bd.ActualCost, direct.ActualCost, 1e-12)
}

func TestCatalogRulesChargeOncePerRequest(t *testing.T) {
	edit := rulesEdit(&CatalogRules{
		Tiers:       []CatalogTier{{Name: "long", When: []CatalogCondition{{Field: "context", Op: "gt", Value: catalogUSD(1000)}}, Prices: map[string]float64{"input": 10}}},
		Adjustments: []CatalogAdjustment{{Name: "fee", Fee: catalogUSD(0.5)}},
	})
	steps := func(sizes ...int) ClaudeUsage {
		u := ClaudeUsage{InputTokens: sizes[0], compaction: &anthropicCompactionUsage{top: UsageTokens{InputTokens: sizes[0]}}}
		for _, size := range sizes[1:] {
			u.compaction.compactions = append(u.compaction.compactions, UsageTokens{InputTokens: size})
		}
		return u
	}
	_, s := catalogBilling(t, edit)
	req := TokenCostRequest{Ctx: context.Background(), Model: edit.Model, RateMultiplier: 2}
	bd, err := s.calculateAnthropicStepCosts(req, steps(1000, 2000, 500))
	require.NoError(t, err)
	require.InDelta(t, 0.001+0.02+0.0005+0.5, bd.TotalCost, 1e-12)
	require.InDelta(t, 2*bd.TotalCost, bd.ActualCost, 1e-12)
	require.Equal(t, "fee · long", bd.PricingRule)

	for _, tt := range []struct{ floor, want float64 }{{0.0025, 0.003}, {0.01, 0.01}, {0.0001, 0.003}} {
		_, s = catalogBilling(t, rulesEdit(&CatalogRules{MinCharge: &tt.floor}))
		bd, err = s.calculateAnthropicStepCosts(req, steps(1000, 1500, 500))
		require.NoError(t, err)
		require.InDelta(t, tt.want, bd.TotalCost, 1e-12)
		require.InDelta(t, 2*tt.want, bd.ActualCost, 1e-12)
	}

	fixed := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(3)})
	_, s = catalogBilling(t, fixed)
	bd, err = s.calculateAnthropicStepCosts(req, steps(1000, 1500))
	require.NoError(t, err)
	require.Equal(t, 6.0, bd.ActualCost)
}

// A video task is charged when a poll finds it complete, by the request that
// created it.
func TestCatalogRulesPricingTask(t *testing.T) {
	edit := rulesEdit(&CatalogRules{
		Tiers: []CatalogTier{{Name: "1080p", When: []CatalogCondition{{Field: "param", Key: "resolution", Op: "is", Values: []string{"1080p"}}}, Prices: map[string]float64{"output": 60}}},
		Adjustments: []CatalogAdjustment{
			{Name: "离线", When: []CatalogCondition{{Field: "param", Key: "service_tier", Op: "is", Values: []string{"flex"}}}, Multiplier: catalogUSD(0.5)},
			{Name: "夜间", When: []CatalogCondition{{Field: "time", From: "23:00", To: "08:00"}}, Multiplier: catalogUSD(0.8)},
			{Name: "金牌", When: []CatalogCondition{{Field: "header", Key: "x-plan", Op: "is", Values: []string{"gold"}}}, Multiplier: catalogUSD(0.1)},
		},
	})
	edit.Tariff.Timezone = "Asia/Shanghai"
	_, s := catalogBilling(t, edit)
	created := s.WithPricingRequest(context.Background(), http.Header{}, []byte(`{"resolution":"1080p","service_tier":"flex"}`))
	raw, err := json.Marshal(PricingRequestFrom(created))
	require.NoError(t, err)
	var stored *PricingRequest
	require.NoError(t, json.Unmarshal(raw, &stored))

	poll := s.WithPricingRequest(context.Background(), http.Header{"X-Plan": {"gold"}}, nil)
	noon := time.Date(2026, 1, 7, 4, 0, 0, 0, time.UTC)
	cost := func(ctx context.Context) *CostBreakdown {
		bd, err := s.CalculateCostUnified(CostInput{Ctx: CopyPricingRequest(ctx, context.Background()), Model: edit.Model, Tokens: UsageTokens{OutputTokens: 100_000}, RateMultiplier: 1, PricingAt: noon, Resolver: NewModelPricingResolver(nil, s)})
		require.NoError(t, err)
		return bd
	}
	bd := cost(WithPricingTask(poll, &PricingTask{Request: stored, CreatedAt: noon.Add(-12 * time.Hour)}))
	require.InDelta(t, 6*0.5*0.8, bd.TotalCost, 1e-12)
	require.Equal(t, "1080p · 离线 · 夜间", *bd.billingTierLabel())
	bd = cost(WithPricingTask(poll, &PricingTask{CreatedAt: noon}))
	require.Nil(t, bd.billingTierLabel(), "the headers of a poll do not count")
	require.Equal(t, poll, WithPricingTask(poll, nil))
}

func TestCatalogRulesPlaza(t *testing.T) {
	rules := sampleCatalogRules()
	rules.Adjustments = append(rules.Adjustments,
		CatalogAdjustment{Name: "内部", When: []CatalogCondition{{Field: "header", Key: "x-partner", Op: "is", Values: []string{"acme"}}}, Multiplier: catalogUSD(0.1)},
		CatalogAdjustment{Name: "限时", Multiplier: catalogUSD(0.9)})
	edit := rulesEdit(rules)
	edit.Tariff.AudioInput = catalogUSD(4)
	svc, billing := catalogBilling(t, edit)
	plaza := NewModelPlazaService(nil, nil, svc, billing, NewModelPricingResolver(nil, billing), nil)
	group := Group{ID: 9, Platform: PlatformOpenAI}
	key := plazaModelKey{platform: group.Platform, name: edit.Model}
	m, ok := plaza.plazaQuote(context.Background(), &group, nil, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.Equal(t, "rules", m.TariffMode)
	require.Equal(t, ContextPricingBasisWholeRequest, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 2)
	require.InDelta(t, 0.9e-6, *m.Pricing.InputPrice, 1e-15)
	require.InDelta(t, 1.8e-6, *m.Pricing.Intervals[1].InputPrice, 1e-15)
	require.Equal(t, 200_000, m.Pricing.Intervals[1].MinTokens)
	require.InDelta(t, 3.6e-6, *m.TokenRates.AudioInput, 1e-15)
	require.Len(t, m.PriceRules.Tiers, 2)
	require.Equal(t, 5e-6, m.PriceRules.Tiers[1].Prices["output"])
	require.Equal(t, 1e-6, m.PriceRules.Tiers[1].Prices["input"])
	require.NotNil(t, m.PriceRules.Adjustments[0].Active)
	require.Nil(t, m.PriceRules.Adjustments[2].Active)
	require.True(t, m.PriceRules.Adjustments[4].Included)
	raw, err := json.Marshal(m.PriceRules)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "acme")
	require.NotContains(t, string(raw), "x-partner")

	groups := []PlazaGroup{{ID: group.ID, Models: []PlazaModel{m}}}
	plaza.FillVisibleDefaultPricing(context.Background(), groups, nil)
	require.Equal(t, m.Pricing, groups[0].Models[0].DefaultPricing)
	require.Equal(t, m.TokenRates, groups[0].Models[0].DefaultTokenRates)

	// A price set for the group replaces the rules.
	group.ModelPricing = []ChannelModelPricing{{Models: []string{edit.Model}, InputPrice: catalogUSD(3e-6)}}
	m, ok = plaza.plazaQuote(context.Background(), &group, nil, key, key, plazaDefaultPrices{})
	require.True(t, ok)
	require.Empty(t, m.TariffMode)
	require.Nil(t, m.PriceRules)
}

func TestPricingRequestIsReadOnlyWhenNeeded(t *testing.T) {
	_, s := catalogBilling(t, rulesEdit(&CatalogRules{MinCharge: catalogUSD(1)}))
	ctx := context.Background()
	require.Equal(t, ctx, s.WithPricingRequest(ctx, nil, []byte(`{"a":1}`)))
	require.Equal(t, ctx, (*BillingService)(nil).WithPricingRequest(ctx, nil, nil))
	require.Equal(t, ctx, CopyPricingRequest(ctx, ctx))
	svc, s := catalogBilling(t, testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "choose(exists(param(\"a\")) && header(\"X-B\") == \"c\", 2, 1)"}))
	require.Equal(t, pricingRequestFields{params: []string{"a"}, headers: []string{"x-b"}}, svc.catalog.requestFields)
	require.NotEqual(t, ctx, s.WithPricingRequest(ctx, nil, nil))
	bd, err := s.CalculateCostUnified(CostInput{Ctx: s.WithPricingRequest(ctx, http.Header{"X-B": {"C"}}, []byte(`{"a":0}`)), Model: "sample-chat", Tokens: UsageTokens{InputTokens: 1}, RateMultiplier: 1})
	require.NoError(t, err)
	require.Equal(t, 2.0, bd.ActualCost)
}
