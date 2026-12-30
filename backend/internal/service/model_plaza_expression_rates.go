package service

import (
	"go/ast"
	"go/token"
)

// The compiled catalog already evaluates amounts in ledger currency. These
// coefficients are prices per token or request, with no further conversion.
type plazaExpressionLinear struct {
	fixed float64
	rates map[string]float64
}

func plazaExpressionPrices(node ast.Expr, base catalogVariables) (map[string]float64, float64, bool) {
	amount, ok := plazaExpressionRate(node, base)
	if !ok || !validCatalogAmount(amount.fixed) {
		return nil, 0, false
	}
	for _, rate := range amount.rates {
		if !validCatalogAmount(rate) {
			return nil, 0, false
		}
	}
	if amount.rates == nil {
		amount.rates = map[string]float64{}
	}
	return amount.rates, amount.fixed, true
}

func plazaExpressionRate(node ast.Expr, base catalogVariables) (plazaExpressionLinear, bool) {
	switch expr := ast.Unparen(node).(type) {
	case *ast.BasicLit:
		amount, ok := plazaExpressionLiteral(expr)
		return plazaExpressionLinear{fixed: amount}, ok
	case *ast.Ident:
		rates := plazaExpressionRateMetrics(expr.Name, base)
		return plazaExpressionLinear{rates: rates}, len(rates) > 0
	case *ast.UnaryExpr:
		if expr.Op == token.ADD {
			return plazaExpressionRate(expr.X, base)
		}
	case *ast.BinaryExpr:
		left, leftOK := plazaExpressionRate(expr.X, base)
		right, rightOK := plazaExpressionRate(expr.Y, base)
		if leftOK && rightOK {
			return plazaExpressionRateOperation(expr.Op, left, right)
		}
	}
	return plazaExpressionLinear{}, false
}

func plazaExpressionRateOperation(op token.Token, left, right plazaExpressionLinear) (plazaExpressionLinear, bool) {
	switch op {
	case token.ADD:
		if left.rates == nil && len(right.rates) > 0 {
			left.rates = make(map[string]float64, len(right.rates))
		}
		for key, rate := range right.rates {
			left.rates[key] = calculate(op, left.rates[key], rate)
		}
		left.fixed = calculate(op, left.fixed, right.fixed)
		return left, true
	case token.SUB:
		// Folding constant differences preserves runtime arithmetic. Cancelling
		// terms that contain usage can mask large floating-point losses.
		if len(left.rates) == 0 && len(right.rates) == 0 {
			difference := calculate(op, left.fixed, right.fixed)
			return plazaExpressionLinear{fixed: difference}, difference >= 0
		}
	case token.MUL:
		if len(right.rates) == 0 {
			return left.scale(op, right.fixed), true
		}
		if len(left.rates) == 0 {
			return right.scale(op, left.fixed), true
		}
	case token.QUO:
		if len(right.rates) == 0 && right.fixed > 0 {
			return left.scale(op, right.fixed), true
		}
	}
	return plazaExpressionLinear{}, false
}

func (f plazaExpressionLinear) scale(op token.Token, factor float64) plazaExpressionLinear {
	f.fixed = calculate(op, f.fixed, factor)
	for key, rate := range f.rates {
		f.rates[key] = calculate(op, rate, factor)
	}
	return f
}

func plazaExpressionTokenPrice(usage string) string {
	for _, rate := range catalogRates {
		if rate.usage == usage {
			return rate.price
		}
	}
	return ""
}

func plazaExpressionRateMetrics(usage string, base catalogVariables) map[string]float64 {
	if price := plazaExpressionTokenPrice(usage); price != "" {
		return map[string]float64{price: 1}
	}
	switch usage {
	case "requests":
		return map[string]float64{"per_request": 1}
	case "base":
		if base == nil {
			return nil
		}
		rates := make(map[string]float64, len(catalogRates))
		for _, rate := range catalogRates {
			price := base[rate.usage]
			if !validCatalogAmount(price) {
				return nil
			}
			rates[rate.price] = price
		}
		return rates
	case "ctx", "out":
		// Use the same partitioning as settlement for total input and output.
		rates := make(map[string]float64)
		for _, rate := range catalogRates {
			scope := &catalogScope{numbers: catalogVariables{rate.usage: 1}}
			scope.setTotals()
			if scope.numbers[usage] != 0 {
				rates[rate.price] = 1
			}
		}
		return rates
	}
	return nil
}
