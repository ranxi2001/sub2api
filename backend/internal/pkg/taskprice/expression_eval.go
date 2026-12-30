package taskprice

import (
	"fmt"
	"math"
)

type expressionValue struct {
	number  float64
	boolean bool
	text    string
}

type expressionEvaluation struct {
	facts map[string]any
	read  map[string]expressionValue
	tier  string
}

// Evaluate uses the task's normalized facts and returns its dollar cost and
// optional matched tier label. Only the selected branches read runtime facts.
func Evaluate(expression string, fields []Field, facts map[string]any) (amount float64, tier string, err error) {
	root, err := compileExpression(expression, fields)
	if err != nil {
		return 0, "", err
	}
	return evaluateExpression(root, facts)
}

func evaluateExpression(root *expressionNode, facts map[string]any) (float64, string, error) {
	e := expressionEvaluation{facts: facts}
	value, err := e.eval(root)
	if err != nil {
		return 0, "", err
	}
	if value.number < 0 {
		return 0, "", fmt.Errorf("price must be non-negative")
	}
	return value.number, e.tier, nil
}

func (e *expressionEvaluation) eval(node *expressionNode) (expressionValue, error) {
	switch node.op {
	case "literal":
		return node.value, nil
	case "u":
		return e.fact(node.field)
	}
	left, err := e.eval(node.children[0])
	if err != nil {
		return expressionValue{}, err
	}
	switch node.op {
	case "tier":
		e.tier = node.value.text
		return left, nil
	case "?":
		if left.boolean {
			return e.eval(node.children[1])
		}
		return e.eval(node.children[2])
	case "&&", "||":
		if (node.op == "&&" && !left.boolean) || (node.op == "||" && left.boolean) {
			return left, nil
		}
		return e.eval(node.children[1])
	case "unary!":
		return expressionValue{boolean: !left.boolean}, nil
	case "unary+":
		return left, nil
	case "unary-":
		return expressionValue{number: -left.number}, nil
	case "abs":
		return expressionValue{number: math.Abs(left.number)}, nil
	case "ceil":
		return expressionValue{number: math.Ceil(left.number)}, nil
	case "floor":
		return expressionValue{number: math.Floor(left.number)}, nil
	case "round":
		return expressionValue{number: math.Round(left.number)}, nil
	}
	right, err := e.eval(node.children[1])
	if err != nil {
		return expressionValue{}, err
	}
	switch node.op {
	case "==":
		return expressionValue{boolean: left == right}, nil
	case "!=":
		return expressionValue{boolean: left != right}, nil
	case "<":
		return expressionValue{boolean: left.number < right.number}, nil
	case "<=":
		return expressionValue{boolean: left.number <= right.number}, nil
	case ">":
		return expressionValue{boolean: left.number > right.number}, nil
	case ">=":
		return expressionValue{boolean: left.number >= right.number}, nil
	default:
		return evalMath(node, left.number, right.number)
	}
}

func evalMath(node *expressionNode, left, right float64) (expressionValue, error) {
	if (node.op == "/" || node.op == "%") && right == 0 {
		return expressionValue{}, expressionErrorAt(node.at, "%s by zero", node.op)
	}
	var result float64
	switch node.op {
	case "+":
		result = left + right
	case "-":
		result = left - right
	case "*":
		result = left * right
	case "/":
		result = left / right
	case "%":
		result = math.Mod(left, right)
	case "min":
		result = math.Min(left, right)
	case "max":
		result = math.Max(left, right)
	default:
		return expressionValue{}, expressionErrorAt(node.at, "unknown operation %q", node.op)
	}
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return expressionValue{}, expressionErrorAt(node.at, "result must be finite")
	}
	return expressionValue{number: result}, nil
}

func (e *expressionEvaluation) fact(field *Field) (expressionValue, error) {
	if value, ok := e.read[field.Key]; ok {
		return value, nil
	}
	raw, ok := e.facts[field.Key]
	if !ok {
		return expressionValue{}, fmt.Errorf("missing usage field %q", field.Key)
	}
	normalized, err := normalizeValue(*field, raw, 1)
	if err != nil {
		return expressionValue{}, fmt.Errorf("usage field %q: %w", field.Key, err)
	}
	var value expressionValue
	switch typed := normalized.(type) {
	case float64:
		value.number = typed
	case bool:
		value.boolean = typed
	case string:
		value.text = typed
	}
	if e.read == nil {
		e.read = make(map[string]expressionValue)
	}
	e.read[field.Key] = value
	return value, nil
}
