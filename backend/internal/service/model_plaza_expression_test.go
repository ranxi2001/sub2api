package service

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// The New API importer expands provider counters into disjoint billing
// quantities before saving a native catalog expression.
const plazaDeepSeekExpression = `choose(weekday >= 1 && weekday <= 5 && ((hour >= 1 && hour < 4) || (hour >= 6 && hour < 10)),
  label("peak", ((p + img + ai + cc + cc5m + cc30m + cc1h * 1.6 + cc12h * 2) * 2 + (cr + ic + ac) * 0.04 + out * 8) / 1000000),
  label("off_peak", ((p + img + ai + cc + cc5m + cc30m + cc1h * 1.6 + cc12h * 2) * 1 + (cr + ic + ac) * 0.02 + out * 4) / 1000000))`

func TestModelPlazaExpressionDeepSeekImport(t *testing.T) {
	rule := (&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: plazaDeepSeekExpression}).compile()
	if rule.err != nil {
		t.Fatal(rule.err)
	}
	for _, row := range []struct {
		name   string
		day    int
		hour   int
		minute int
		peak   bool
		quote  float64
	}{
		{"before the morning window", 30, 0, 59, false, 0.01004},
		{"start of the morning window", 30, 1, 0, true, 0.02008},
		{"end of the morning window", 30, 3, 59, true, 0.02008},
		{"between windows", 30, 4, 0, false, 0.01004},
		{"start of the next window", 30, 6, 0, true, 0.02008},
		{"end of the next window", 30, 9, 59, true, 0.02008},
		{"after both windows", 30, 10, 0, false, 0.01004},
		{"Friday", 27, 8, 0, true, 0.02008},
		{"Saturday", 28, 8, 0, false, 0.01004},
		{"Sunday", 29, 8, 0, false, 0.01004},
	} {
		t.Run(row.name, func(t *testing.T) {
			at := time.Date(2026, time.November, row.day, row.hour, row.minute, 0, 0, time.UTC)
			projected := rule.publicExpression(nil, at)
			if projected == nil || projected.Remaining || len(projected.Tiers) != 2 || !projected.ObservedAt.Equal(at) {
				t.Fatalf("unexpected expression pricing: %+v", projected)
			}
			peak, offPeak := projected.Tiers[0], projected.Tiers[1]
			if peak.Name != "peak" || offPeak.Name != "off_peak" ||
				peak.Active == nil || *peak.Active != row.peak || offPeak.Active == nil || *offPeak.Active == row.peak {
				t.Fatalf("unexpected tier status: %+v %+v", peak, offPeak)
			}
			assertPlazaExpressionRates(t, peak.Prices, map[string]float64{
				"input": 2e-6, "output": 8e-6, "read": 4e-8, "write": 2e-6, "write_5m": 2e-6,
				"write_30m": 2e-6, "write_1h": 3.2e-6, "write_12h": 4e-6, "image_input": 2e-6,
				"image_cached": 4e-8, "image_output": 8e-6, "audio_input": 2e-6, "audio_cached": 4e-8, "audio_output": 8e-6,
			})
			assertPlazaExpressionRates(t, offPeak.Prices, map[string]float64{
				"input": 1e-6, "output": 4e-6, "read": 2e-8, "write": 1e-6, "write_5m": 1e-6,
				"write_30m": 1e-6, "write_1h": 1.6e-6, "write_12h": 2e-6, "image_input": 1e-6,
				"image_cached": 2e-8, "image_output": 4e-6, "audio_input": 1e-6, "audio_cached": 2e-8, "audio_output": 4e-6,
			})
			scope := &catalogScope{numbers: catalogVariables{"p": 2000, "cr": 2000, "c": 2000}}
			cost, err := rule.cost(&ModelPricing{}, scope, at)
			if err != nil || math.Abs(cost.TotalCost-row.quote) > 1e-12 {
				t.Fatalf("expected settled quote %v, got %+v (%v)", row.quote, cost, err)
			}
			if len(offPeak.When) != 1 || offPeak.When[0].Not == nil {
				t.Fatalf("off-peak condition does not negate the complete peak condition: %+v", offPeak.When)
			}
			encoded, err := json.Marshal(projected)
			if err != nil || !strings.Contains(string(encoded), `"any":[`) || !strings.Contains(string(encoded), `"timezone":"UTC"`) {
				t.Fatalf("peak windows should retain their alternatives and timezone: %s (%v)", encoded, err)
			}
			if strings.Contains(string(encoded), "choose(") || strings.Contains(string(encoded), "1000000") {
				t.Fatalf("found expression source in the public projection: %s", encoded)
			}
		})
	}
}

func TestModelPlazaExpressionConditionsAndFixedCharges(t *testing.T) {
	expression := `choose(date_between("2026-11-30", "2026-11-30") && time_between("23:00", "04:00") && (64000 <= ctx || out > 1000),
	label("large", 0.3 * requests + 0.01 + p * 0.000001 + c * 0),
	label("ordinary", 0.07 * requests))`
	rule := (&CatalogTariff{Mode: "expression", Timezone: "Asia/Shanghai", Expression: expression}).compile()
	if rule.err != nil {
		t.Fatal(rule.err)
	}
	for _, row := range []struct {
		name, utc string
		uncertain bool
	}{
		{"during the overnight window", "2026-11-30T15:00:00Z", true},
		{"after the overnight window", "2026-11-29T20:00:00Z", false},
		{"outside the local date", "2026-11-30T16:00:00Z", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, row.utc)
			if err != nil {
				t.Fatal(err)
			}
			projected := rule.publicExpression(nil, at)
			if projected == nil || projected.Remaining || len(projected.Tiers) != 2 {
				t.Fatalf("unexpected expression pricing: %+v", projected)
			}
			large, ordinary := projected.Tiers[0], projected.Tiers[1]
			if large.FixedFee != 0.01 || ordinary.FixedFee != 0 {
				t.Fatalf("unexpected fixed charges: %g %g", large.FixedFee, ordinary.FixedFee)
			}
			assertPlazaExpressionRates(t, large.Prices, map[string]float64{"input": 1e-6, "output": 0, "per_request": 0.3})
			assertPlazaExpressionRates(t, ordinary.Prices, map[string]float64{"per_request": 0.07})
			if row.uncertain {
				if large.Active != nil || ordinary.Active != nil {
					t.Fatalf("request-dependent status must be absent: %+v %+v", large, ordinary)
				}
			} else if large.Active == nil || *large.Active || ordinary.Active == nil || !*ordinary.Active {
				t.Fatalf("clock should conclusively exclude the request-dependent tier: %+v %+v", large, ordinary)
			}
		})
	}
}

func TestModelPlazaExpressionOpaqueBranchesStayPrivate(t *testing.T) {
	for _, expression := range []string{
		`choose(header("x-partner") == "private-rule-value", label("private", p * 0.01), c * 0.02)`,
		`choose(param("internal_flag") > 0, p * 0.01, c * 0.02)`,
		`choose(ctx > 200000, p * c * 0.01, label("workable", c * 0.02))`,
		`choose(hour >= 6, max(p * 0.01, c * 0.02), label("workable", c * 0.02))`,
		`p * (10 - ctx)`,
		`base * base`,
		`p + 1e12 * 1e12 - 1e12 * 1e12`,
		`p + -(1e12 * 1e12) + 1e12 * 1e12`,
	} {
		rule := (&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: expression}).compile()
		if rule.err != nil {
			t.Fatal(rule.err)
		}
		projected := rule.publicExpression(&ModelPricing{}, time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC))
		if projected == nil || !projected.Remaining || len(projected.Tiers) != 0 {
			t.Fatalf("expected dynamic pricing indicator for %s, got %+v", expression, projected)
		}
		encoded, err := json.Marshal(projected)
		if err != nil || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "internal") {
			t.Fatalf("found private details in the public projection: %s (%v)", encoded, err)
		}
	}
}

func TestModelPlazaExpressionBaseRatesMatchCatalog(t *testing.T) {
	audioOutput, imageCached, cacheWrite1h := 12.0, 0.0, 6.0
	tariff := &CatalogTariff{Mode: "expression", Timezone: "UTC",
		Expression:  `choose(hour >= 12, label("later", base + c * 0.000001), label("early", base * 0.5))`,
		AudioOutput: &audioOutput, ImageCached: &imageCached, Write1h: &cacheWrite1h}
	rule := tariff.compile()
	if rule.err != nil {
		t.Fatal(rule.err)
	}
	card := &ModelPricing{InputPricePerToken: 2e-6, OutputPricePerToken: 4e-6,
		CacheReadPricePerToken: 1e-6, CacheCreationPricePerToken: 3e-6}
	at := time.Date(2026, time.November, 30, 8, 0, 0, 0, time.UTC)
	if projected := rule.publicExpression(nil, at); projected == nil || !projected.Remaining || len(projected.Tiers) != 0 {
		t.Fatalf("a missing card must leave base pricing dynamic: %+v", projected)
	}
	projected := rule.publicExpression(card, at)
	if projected == nil || projected.Remaining || len(projected.Tiers) != 2 {
		t.Fatalf("unexpected expression pricing: %+v", projected)
	}
	assertPlazaExpressionRates(t, projected.Tiers[0].Prices, map[string]float64{
		"input": 2e-6, "output": 5e-6, "read": 1e-6, "write": 3e-6, "write_5m": 3e-6,
		"write_30m": 3e-6, "write_1h": 6e-6, "write_12h": 3e-6, "image_input": 2e-6,
		"image_cached": 0, "image_output": 4e-6, "audio_input": 2e-6, "audio_cached": 1e-6, "audio_output": 12e-6,
	})
	assertPlazaExpressionRates(t, projected.Tiers[1].Prices, map[string]float64{
		"input": 1e-6, "output": 2e-6, "read": 0.5e-6, "write": 1.5e-6, "write_5m": 1.5e-6,
		"write_30m": 1.5e-6, "write_1h": 3e-6, "write_12h": 1.5e-6, "image_input": 1e-6,
		"image_cached": 0, "image_output": 2e-6, "audio_input": 1e-6, "audio_cached": 0.5e-6, "audio_output": 6e-6,
	})
}

func assertPlazaExpressionRates(t *testing.T, got, want map[string]float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("wrong price dimensions: got %v, want %v", got, want)
	}
	for key, price := range want {
		if amount, ok := got[key]; !ok || math.Abs(amount-price) > 1e-12 {
			t.Errorf("wrong %s price: got %g (present %t), want %g", key, amount, ok, price)
		}
	}
}
