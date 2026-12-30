//go:build unit

package taskprice

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestTaskPriceExpressionReturnsDollarsAndTier(t *testing.T) {
	fields := []Field{
		{Key: "seconds", Type: "number", Unit: "second"},
		{Key: "tokens", Type: "number", Unit: "token"},
		{Key: "enabled", Type: "boolean"},
		{Key: "model", Type: "enum", Values: []string{"basic", "Pro"}},
	}
	facts := map[string]any{"seconds": 2.0, "tokens": 500_000.0, "enabled": true, "model": "Pro"}
	tests := []struct {
		name       string
		expression string
		amount     float64
		tier       string
	}{
		{"task terms", `v1: u("model") == "Pro" && u("enabled") == true
			? tier("pro", 0.1 + u("seconds") * 0.4 + u("tokens") * 9.8 / 1000000)
			: tier("basic", u("seconds") * 0.2)`, 5.8, "pro"},
		{"conditions and precedence", `!u("enabled") || (u("model") != "basic" && u("seconds") <= 2)
			? tier("match", 1 + 2 * 3 - 8 / 4) : 99`, 5, "match"},
		{"nested ternary", `u("model") == "basic" ? 99 : u("seconds") == 2 ? tier("actual", 0.25) : tier("other", 9)`, 0.25, "actual"},
		{"numeric math functions", `max(min(3, 7), floor(2.1)) + abs(-0.5) + ceil(1.1) + round(0.7) + 5.5 % 2`, 8, ""},
		{"typed condition branches", `(u("enabled") ? u("model") : "basic") == "Pro" ? 3e-1 : +.6`, 0.3, ""},
		{"zero", `tier("free", 0)`, 0, "free"},
		{"escaped tier name", `tier("\"普通\"", 0)`, 0, `"普通"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateExpression(test.expression, fields); err != nil {
				t.Fatalf("ValidateExpression() = %v", err)
			}
			amount, tier, err := Evaluate(test.expression, fields, facts)
			if err != nil || math.Abs(amount-test.amount) > 1e-12 || tier != test.tier {
				t.Errorf("Evaluate() = (%v, %q, %v), want (%v, %q, nil)", amount, tier, err, test.amount, test.tier)
			}
		})
	}
}

func TestTaskPriceExpressionRejectsInvalidSyntaxOrTypes(t *testing.T) {
	fields := []Field{
		{Key: "quantity", Type: "number", Unit: "count"},
		{Key: "paid", Type: "boolean"},
		{Key: "mode", Type: "enum", Values: []string{"fast", "slow"}},
	}
	tests := []struct{ name, expression, message string }{
		{"empty", ` `, "expression"},
		{"unknown version", `v2: 1`, "version"},
		{"chat input", `p * 2`, "p"},
		{"chat function", `param("model")`, "param"},
		{"fixed function", `tier("base", fixed(0.02))`, "fixed"},
		{"dynamic usage key", `u(true ? "quantity" : "mode")`, "literal"},
		{"unknown key in untaken branch", `true ? 0 : u("secret")`, "secret"},
		{"type error in untaken branch", `true ? 0 : u("paid") * 2`, "number"},
		{"boolean cost", `u("paid")`, "number"},
		{"numeric condition", `u("quantity") ? 1 : 0`, "boolean"},
		{"mismatched branches", `true ? 1 : u("mode")`, "type"},
		{"mismatched comparison", `u("quantity") == true ? 1 : 0`, "type"},
		{"ordered enum comparison", `u("mode") < "fast" ? 1 : 0`, "number"},
		{"invalid tier label", `tier("  ", 1)`, "tier"},
		{"dynamic tier label", `tier(u("mode"), 1)`, "literal"},
		{"wrong function arity", `max(1, 2, 3)`, "max"},
		{"literal overflow", `1e1000`, "number"},
		{"trailing expression", `1 2`, "unexpected"},
		{"statement syntax", `1; 0`, "unexpected"},
		{"selector", `u("mode").name`, "unexpected"},
		{"parser nesting limit", strings.Repeat("(", 150) + "1" + strings.Repeat(")", 150), "deep"},
		{"left recursive depth", strings.Repeat("1 + ", 150) + "1", "deep"},
		{"input length limit", strings.Repeat(" ", 262145) + "0", "long"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateExpression(test.expression, fields); err == nil || !strings.Contains(err.Error(), test.message) {
				t.Errorf("ValidateExpression() = %v, want error containing %q", err, test.message)
			}
		})
	}
}

func TestTaskPriceExpressionSmokeChecksUsageVectors(t *testing.T) {
	fields := []Field{
		{Key: "quantity", Type: "number", Unit: "count", Default: 10.0},
		{Key: "paid", Type: "boolean"},
		{Key: "mode", Type: "enum", Values: []string{"fast", "slow", "mixed"}},
	}
	tests := []struct{ expression, message string }{
		{`1 / u("quantity")`, "zero"},
		{`1 % u("quantity")`, "zero"},
		{`u("quantity") - 1`, "negative"},
		{`1e308 * u("quantity")`, "finite"},
		{`u("quantity") == 10 ? -1 : 1`, "negative"},
		{`u("mode") == "mixed" && u("paid") ? -1 : 1`, "negative"},
	}
	for _, test := range tests {
		t.Run(test.expression, func(t *testing.T) {
			if err := ValidateExpression(test.expression, fields); err == nil || !strings.Contains(err.Error(), test.message) {
				t.Errorf("ValidateExpression() = %v, want error containing %q", err, test.message)
			}
		})
	}
}

func TestTaskPriceExpressionChecksRuntimeFactsAndShortCircuits(t *testing.T) {
	fields := []Field{
		{Key: "quantity", Type: "number", Unit: "count"},
		{Key: "mode", Type: "enum", Values: []string{"fast", "slow"}},
	}
	expression := `u("quantity") == 0 || u("mode") == "fast" ? tier("free", 0) : tier("actual", 1 / u("quantity"))`
	if err := ValidateExpression(expression, fields); err != nil {
		t.Fatalf("ValidateExpression() = %v", err)
	}
	amount, tier, err := Evaluate(expression, fields, map[string]any{"quantity": 0.0})
	if amount != 0 || tier != "free" || err != nil {
		t.Fatalf("Evaluate() = (%v, %q, %v), want (0, free, nil)", amount, tier, err)
	}
	for _, facts := range []map[string]any{
		{},
		{"quantity": -1.0},
		{"quantity": math.Inf(1)},
		{"quantity": math.NaN()},
		{"quantity": "0"},
		{"quantity": 1.0, "mode": "unknown"},
		{"quantity": 1.0, "mode": true},
	} {
		if amount, tier, err := Evaluate(expression, fields, facts); err == nil || amount != 0 || tier != "" {
			t.Errorf("Evaluate(%v) = (%v, %q, %v), want error with no price or tier", facts, amount, tier, err)
		}
	}
	if _, _, err := Evaluate(`min(1e308 * u("quantity"), 1)`, fields, map[string]any{"quantity": 2.0}); err == nil {
		t.Error("Evaluate() accepted overflow hidden by min")
	}
	if _, _, err := Evaluate(`u("quantity") == 71 ? -1 : 0`, fields, map[string]any{"quantity": 71.0}); err == nil {
		t.Error("Evaluate() accepted a negative price outside the smoke vector")
	}
}

func TestTaskPriceExpressionHandlesFullTierMatrix(t *testing.T) {
	fields := []Field{{Key: "mode", Type: "enum"}}
	facts := map[string]any{"mode": "mode63"}
	var terms []string
	for i := range 31 {
		name := fmt.Sprintf("tokens_%02d", i)
		fields = append(fields, Field{Key: name, Type: "number", Unit: "token"})
		terms = append(terms, fmt.Sprintf(`u(%q) * 10 / 1000000`, name))
		facts[name] = 100_000.0
	}
	amountExpr := strings.Join(terms, " + ")
	var expression strings.Builder
	for i := range 63 {
		value := fmt.Sprintf("mode%02d", i)
		fields[0].Values = append(fields[0].Values, value)
		fmt.Fprintf(&expression, `u("mode") == %q ? tier(%q, %s) : `, value, value, amountExpr)
	}
	fields[0].Values = append(fields[0].Values, "mode63")
	fmt.Fprintf(&expression, `tier("fallback", %s)`, amountExpr)
	if err := ValidateExpression(expression.String(), fields); err != nil {
		t.Fatalf("ValidateExpression() failed for 64 tiers and 32 fields: %v", err)
	}
	if amount, tier, err := Evaluate(expression.String(), fields, facts); amount != 31 || tier != "fallback" || err != nil {
		t.Errorf("Evaluate() = (%v, %q, %v), want (31, fallback, nil)", amount, tier, err)
	}
}

func TestTaskPriceExpressionBoundsBalancedTree(t *testing.T) {
	expression := "1"
	for range 15 {
		expression = "(" + expression + "+" + expression + ")"
	}
	if err := ValidateExpression(expression, nil); err == nil || !strings.Contains(err.Error(), "too many nodes") {
		t.Errorf("ValidateExpression() = %v, want node limit error", err)
	}
}
