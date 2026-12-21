package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"strconv"
	"strings"
)

// The Go parser is only a syntax reader. The evaluator has no reflection,
// selectors, strings, I/O, loops, or arbitrary function calls. Only this
// small set of operators can be compiled into a tariff.
type catalogVariables map[string]float64
type catalogNumber func(catalogVariables) float64

func compileCatalogExpression(raw string) (catalogNumber, error) {
	raw = strings.TrimSpace(raw)
	invalid := invalidCatalog("Invalid price expression. Use the documented variables, arithmetic, comparisons, choose, min and max. Division requires a positive numeric literal.")
	if len(raw) == 0 || len(raw) > 1024 || strings.ContainsAny(raw, "\r\n") || strings.Contains(raw, "//") || strings.Contains(raw, "/*") {
		return nil, invalid
	}
	root, err := parser.ParseExpr(raw)
	if err != nil {
		return nil, invalid
	}
	names := catalogVariables{"base": 0, "hour": 0, "minute": 0, "weekday": 0}
	for _, k := range catalogUsageKeys {
		names[k] = 0
	}
	n := 0
	var walk func(ast.Expr, int) catalogNumber
	walk = func(node ast.Expr, depth int) catalogNumber {
		n++
		if n > 128 || depth > 24 {
			return nil
		}
		sub := func(e ast.Expr) catalogNumber { return walk(e, depth+1) }
		switch e := node.(type) {
		case *ast.ParenExpr:
			return sub(e.X)
		case *ast.Ident:
			key := e.Name
			if _, ok := names[key]; !ok {
				return nil
			}
			return func(v catalogVariables) float64 { return v[key] }
		case *ast.BasicLit:
			if e.Kind != token.INT && e.Kind != token.FLOAT {
				return nil
			}
			x, err := strconv.ParseFloat(e.Value, 64)
			if err != nil || x > 1e12 || math.IsInf(x, 0) || math.IsNaN(x) || strings.ContainsAny(e.Value, "xX_") {
				return nil
			}
			return func(catalogVariables) float64 { return x }
		case *ast.UnaryExpr:
			a := sub(e.X)
			if a == nil {
				return nil
			}
			switch e.Op {
			case token.ADD:
				return a
			case token.SUB:
				return func(v catalogVariables) float64 { return -a(v) }
			}
		case *ast.BinaryExpr:
			a, b := sub(e.X), sub(e.Y)
			if a == nil || b == nil {
				return nil
			}
			op := e.Op
			switch op {
			case token.QUO:
				if _, ok := e.Y.(*ast.BasicLit); !ok || b(nil) < 1e-12 {
					return nil
				}
			case token.ADD, token.SUB, token.MUL, token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ, token.LAND, token.LOR:
			default:
				return nil
			}
			return func(v catalogVariables) float64 {
				x, y := a(v), b(v)
				if math.IsInf(x, 0) || math.IsInf(y, 0) || math.IsNaN(x) || math.IsNaN(y) {
					return math.NaN()
				}
				switch op {
				case token.ADD:
					return x + y
				case token.SUB:
					return x - y
				case token.MUL:
					return x * y
				case token.QUO:
					return x / y
				case token.LSS:
					return tariffTruth(x < y)
				case token.LEQ:
					return tariffTruth(x <= y)
				case token.GTR:
					return tariffTruth(x > y)
				case token.GEQ:
					return tariffTruth(x >= y)
				case token.EQL:
					return tariffTruth(x == y)
				case token.NEQ:
					return tariffTruth(x != y)
				case token.LAND:
					return tariffTruth(x != 0 && y != 0)
				case token.LOR:
					return tariffTruth(x != 0 || y != 0)
				}
				return math.NaN()
			}
		case *ast.CallExpr:
			f, ok := e.Fun.(*ast.Ident)
			if !ok || e.Ellipsis.IsValid() || len(e.Args) < 2 {
				return nil
			}
			a, b := sub(e.Args[0]), sub(e.Args[1])
			if a == nil || b == nil {
				return nil
			}
			if f.Name == "choose" && len(e.Args) == 3 {
				c := sub(e.Args[2])
				if c == nil {
					return nil
				}
				return func(v catalogVariables) float64 {
					cond := a(v)
					if math.IsNaN(cond) || math.IsInf(cond, 0) {
						return math.NaN()
					}
					if cond != 0 {
						return b(v)
					}
					return c(v)
				}
			}
			if len(e.Args) != 2 {
				return nil
			}
			switch f.Name {
			case "min":
				return func(v catalogVariables) float64 { return math.Min(a(v), b(v)) }
			case "max":
				return func(v catalogVariables) float64 { return math.Max(a(v), b(v)) }
			}
		}
		return nil
	}
	eval := walk(root, 0)
	if eval == nil {
		return nil, invalid
	}
	return eval, nil
}

func tariffTruth(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}
