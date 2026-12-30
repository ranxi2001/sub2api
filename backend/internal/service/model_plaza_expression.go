package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PlazaExpressionPricing is the public projection of an expression tariff.
// Remaining indicates that the tariff must be described as dynamic.
type PlazaExpressionPricing struct {
	ObservedAt time.Time             `json:"observed_at"`
	Tiers      []PlazaExpressionTier `json:"tiers,omitempty"`
	Remaining  bool                  `json:"remaining,omitempty"`
}

type PlazaExpressionTier struct {
	Name     string                     `json:"name,omitempty"`
	When     []PlazaExpressionCondition `json:"when,omitempty"`
	Prices   map[string]float64         `json:"prices"`
	FixedFee float64                    `json:"fixed_fee,omitempty"`
	Active   *bool                      `json:"active,omitempty"`
}

// PlazaExpressionCondition contains a Boolean group or a comparison of a
// public numeric metric. It cannot expose request headers, fields or values.
type PlazaExpressionCondition struct {
	All      []PlazaExpressionCondition `json:"all,omitempty"`
	Any      []PlazaExpressionCondition `json:"any,omitempty"`
	Not      *PlazaExpressionCondition  `json:"not,omitempty"`
	Kind     string                     `json:"kind,omitempty"`
	Metric   string                     `json:"metric,omitempty"`
	Timezone string                     `json:"timezone,omitempty"`
	Operator string                     `json:"operator,omitempty"`
	Value    *float64                   `json:"value,omitempty"`
}

// publicExpression projects only complete trees of linear prices under
// public conditions. Every path must be understood before showing any rates.
func (r *catalogRule) publicExpression(pricing *ModelPricing, at time.Time) *PlazaExpressionPricing {
	if r == nil || r.err != nil || r.program == nil || r.tariff.Mode != "expression" {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	out := &PlazaExpressionPricing{ObservedAt: at.UTC(), Remaining: true}
	source := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(r.tariff.Expression)
	root, err := parser.ParseExpr(source)
	if err != nil {
		return out
	}
	projection := plazaExpressionProjection{timezone: r.tariff.Timezone}
	if pricing != nil {
		projection.baseRates = r.tariff.unitPrices(pricing, nil)
	}
	if !projection.branch(root, nil, nil) {
		return out
	}

	scope := &catalogScope{numbers: catalogVariables{}}
	scope.setClock(at, r.location)
	clock := scope.numbers
	clock["minute_of_day"] = clock["hour"]*60 + clock["minute"]
	clock["date"] = clock["year"]*10000 + clock["month"]*100 + clock["day"]
	for i := range projection.tiers {
		tier := &projection.tiers[i]
		tier.Active = plazaExpressionGroupState(tier.When, clock, true)
	}
	out.Tiers, out.Remaining = projection.tiers, false
	return out
}

type plazaExpressionProjection struct {
	timezone  string
	tiers     []PlazaExpressionTier
	baseRates catalogVariables
}

func (p *plazaExpressionProjection) branch(node ast.Expr, path []PlazaExpressionCondition, names []string) bool {
	if len(p.tiers) >= maxCatalogRules {
		return false
	}
	switch name, args := plazaExpressionCall(node); name {
	case "choose":
		if len(args) != 3 {
			return false
		}
		condition, ok := plazaExpressionPredicate(args[0], p.timezone)
		return ok && p.branch(args[1], append(slices.Clone(path), condition), names) &&
			p.branch(args[2], append(slices.Clone(path), PlazaExpressionCondition{Not: &condition}), names)
	case "label":
		if len(args) != 2 {
			return false
		}
		label, ok := plazaExpressionText(args[0])
		if !ok {
			return false
		}
		if !slices.Contains(names, label) {
			names = append(slices.Clone(names), label)
		}
		return p.branch(args[1], path, names)
	}
	prices, fee, ok := plazaExpressionPrices(node, p.baseRates)
	if !ok {
		return false
	}
	p.tiers = append(p.tiers, PlazaExpressionTier{
		Name: strings.Join(names, " · "), When: path, Prices: prices, FixedFee: fee,
	})
	return true
}

func plazaExpressionCall(node ast.Expr) (string, []ast.Expr) {
	if call, ok := ast.Unparen(node).(*ast.CallExpr); ok {
		if name, ok := call.Fun.(*ast.Ident); ok {
			return name.Name, call.Args
		}
	}
	return "", nil
}

func plazaExpressionText(node ast.Expr) (string, bool) {
	if lit, ok := ast.Unparen(node).(*ast.BasicLit); ok && lit.Kind == token.STRING {
		text, err := strconv.Unquote(lit.Value)
		return text, err == nil
	}
	return "", false
}

func plazaExpressionLiteral(node ast.Expr) (float64, bool) {
	if lit, ok := ast.Unparen(node).(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
		value, err := strconv.ParseFloat(lit.Value, 64)
		return value, err == nil
	}
	return 0, false
}

var plazaExpressionReverse = map[token.Token]token.Token{
	token.EQL: token.EQL, token.NEQ: token.NEQ, token.LSS: token.GTR,
	token.LEQ: token.GEQ, token.GTR: token.LSS, token.GEQ: token.LEQ,
}

func plazaExpressionPredicate(node ast.Expr, zone string) (PlazaExpressionCondition, bool) {
	switch expr := ast.Unparen(node).(type) {
	case *ast.UnaryExpr:
		if expr.Op == token.NOT {
			inner, ok := plazaExpressionPredicate(expr.X, zone)
			return PlazaExpressionCondition{Not: &inner}, ok
		}
	case *ast.BinaryExpr:
		switch expr.Op {
		case token.LAND, token.LOR:
			left, leftOK := plazaExpressionPredicate(expr.X, zone)
			right, rightOK := plazaExpressionPredicate(expr.Y, zone)
			group := []PlazaExpressionCondition{left, right}
			if expr.Op == token.LAND {
				return PlazaExpressionCondition{All: group}, leftOK && rightOK
			}
			return PlazaExpressionCondition{Any: group}, leftOK && rightOK
		default:
			if reverse, ok := plazaExpressionReverse[expr.Op]; ok {
				if result, ok := plazaExpressionComparison(expr.X, expr.Y, expr.Op, zone); ok {
					return result, true
				}
				return plazaExpressionComparison(expr.Y, expr.X, reverse, zone)
			}
		}
	case *ast.CallExpr:
		return plazaExpressionClockRange(expr, zone)
	}
	return PlazaExpressionCondition{}, false
}

func plazaExpressionComparison(left, right ast.Expr, op token.Token, zone string) (PlazaExpressionCondition, bool) {
	name, nameOK := ast.Unparen(left).(*ast.Ident)
	value, valueOK := plazaExpressionLiteral(right)
	if !nameOK || !valueOK {
		return PlazaExpressionCondition{}, false
	}
	if slices.Contains(catalogClockNames, name.Name) {
		return plazaExpressionClockComparison(name.Name, op, value, zone), true
	}
	if name.Name == "ctx" || name.Name == "out" || plazaExpressionTokenPrice(name.Name) != "" {
		return PlazaExpressionCondition{Kind: "context", Metric: name.Name, Operator: op.String(), Value: &value}, true
	}
	return PlazaExpressionCondition{}, false
}

func plazaExpressionClockComparison(metric string, op token.Token, value float64, zone string) PlazaExpressionCondition {
	return PlazaExpressionCondition{Kind: "clock", Metric: metric, Timezone: zone, Operator: op.String(), Value: &value}
}

func plazaExpressionClockRange(node ast.Expr, zone string) (PlazaExpressionCondition, bool) {
	name, args := plazaExpressionCall(node)
	if len(args) != 2 || name != "time_between" && name != "date_between" {
		return PlazaExpressionCondition{}, false
	}
	from, fromOK := plazaExpressionText(args[0])
	to, toOK := plazaExpressionText(args[1])
	if !fromOK || !toOK {
		return PlazaExpressionCondition{}, false
	}
	if name == "time_between" {
		start, startOK := clockMinutes(from)
		end, endOK := clockMinutes(to)
		bounds := []PlazaExpressionCondition{
			plazaExpressionClockComparison("minute_of_day", token.GEQ, start, zone),
			plazaExpressionClockComparison("minute_of_day", token.LSS, end, zone),
		}
		if start > end {
			return PlazaExpressionCondition{Any: bounds}, startOK && endOK
		}
		return PlazaExpressionCondition{All: bounds}, startOK && endOK
	}
	bounds := make([]PlazaExpressionCondition, 0, 2)
	if from != "" {
		start, ok := calendarDay(from, 0)
		if !ok {
			return PlazaExpressionCondition{}, false
		}
		bounds = append(bounds, plazaExpressionClockComparison("date", token.GEQ, start, zone))
	}
	if to != "" {
		end, ok := calendarDay(to, 99991231)
		if !ok {
			return PlazaExpressionCondition{}, false
		}
		bounds = append(bounds, plazaExpressionClockComparison("date", token.LEQ, end, zone))
	}
	return PlazaExpressionCondition{All: bounds}, len(bounds) > 0
}

func (c PlazaExpressionCondition) state(clock catalogVariables) *bool {
	switch {
	case c.Not != nil:
		if inner := c.Not.state(clock); inner != nil {
			result := !*inner
			return &result
		}
	case len(c.All) > 0:
		return plazaExpressionGroupState(c.All, clock, true)
	case len(c.Any) > 0:
		return plazaExpressionGroupState(c.Any, clock, false)
	case c.Kind == "clock":
		for op := range plazaExpressionReverse {
			if op.String() == c.Operator {
				result := calculate(op, clock[c.Metric], *c.Value) != 0
				return &result
			}
		}
	}
	return nil
}

// A definitive clock result can settle a Boolean group even when some leaves
// still depend on the metered request.
func plazaExpressionGroupState(group []PlazaExpressionCondition, clock catalogVariables, all bool) *bool {
	unknown := false
	for _, condition := range group {
		result := condition.state(clock)
		if result == nil {
			unknown = true
		} else if *result != all {
			return result
		}
	}
	if unknown {
		return nil
	}
	return &all
}
