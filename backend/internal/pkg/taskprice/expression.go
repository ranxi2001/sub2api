package taskprice

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxTaskExpressionBytes  = 256 << 10
	maxTaskExpressionNodes  = 32768
	maxTaskExpressionDepth  = 128
	maxTaskExpressionFields = 32
	maxTaskTierBytes        = 256
)

type expressionType string

const (
	taskNumber expressionType = "number"
	taskBool   expressionType = "boolean"
	taskEnum   expressionType = "enum"
)

type expressionNode struct {
	op       string
	typ      expressionType
	height   int
	at       int
	value    expressionValue
	field    *Field
	children []*expressionNode
}

type expressionParser struct {
	lexer  expressionLexer
	next   expressionToken
	fields map[string]*Field
	nodes  int
	err    error
}

func compileExpression(source string, fields []Field) (*expressionNode, error) {
	if len(source) > maxTaskExpressionBytes {
		return nil, fmt.Errorf("price expression is too long (maximum %d bytes)", maxTaskExpressionBytes)
	}
	if !utf8.ValidString(source) {
		return nil, fmt.Errorf("price expression must use valid UTF-8")
	}
	if len(fields) > maxTaskExpressionFields {
		return nil, fmt.Errorf("price expression has too many usage fields")
	}
	declared := make(map[string]*Field, len(fields))
	for i := range fields {
		field := &fields[i]
		if _, duplicate := declared[field.Key]; duplicate || strings.TrimSpace(field.Key) == "" {
			return nil, fmt.Errorf("invalid or duplicate usage field %q", field.Key)
		}
		switch expressionType(field.Type) {
		case taskNumber, taskBool, taskEnum:
			declared[field.Key] = field
		default:
			return nil, fmt.Errorf("usage field %q has unknown type %q", field.Key, field.Type)
		}
	}
	trimmed := strings.TrimLeft(source, " \n\r\t")
	start := len(source) - len(trimmed)
	if prefix, _, ok := strings.Cut(trimmed, ":"); ok && len(prefix) > 1 && prefix[0] == 'v' && strings.Trim(prefix[1:], "0123456789") == "" {
		if prefix != "v1" {
			return nil, expressionErrorAt(start, "unsupported version %q", prefix)
		}
		start += len(prefix) + 1
	}
	p := expressionParser{lexer: expressionLexer{source: source, at: start}, fields: declared}
	p.advance()
	root := p.parse(1, 1)
	if p.err == nil && p.next.kind != expressionEOF {
		p.fail(p.next.at, "unexpected token")
	}
	if p.err == nil && root.typ != taskNumber {
		p.fail(root.at, "price must be a number, got %s", root.typ)
	}
	if p.err != nil {
		return nil, p.err
	}
	return root, nil
}

// Parsing and type-checking proceed together. Both ternary operands are checked
// even when the condition is a literal or can short-circuit at runtime.
func (p *expressionParser) parse(minPrecedence, depth int) *expressionNode {
	if p.err != nil {
		return nil
	}
	if depth > maxTaskExpressionDepth {
		p.fail(p.next.at, "expression is nested too deeply")
		return nil
	}
	left := p.primary(depth)
	for p.err == nil {
		op := p.next
		precedence := expressionPrecedence(op.kind)
		if precedence < minPrecedence {
			break
		}
		p.advance()
		if op.kind == "?" {
			left = p.conditional(op.at, depth, left)
			continue
		}
		right := p.parse(precedence+1, depth+1)
		if p.err == nil {
			left = p.binary(op, left, right)
		}
	}
	return left
}

func (p *expressionParser) primary(depth int) *expressionNode {
	token := p.next
	p.advance()
	switch token.kind {
	case expressionNumber:
		value, err := strconv.ParseFloat(token.text, 64)
		if err != nil {
			p.fail(token.at, "invalid number %q", token.text)
			return nil
		}
		node := p.node(token.at, "literal", taskNumber)
		node.value.number = value
		return node
	case expressionString:
		node := p.node(token.at, "literal", taskEnum)
		node.value.text = token.text
		return node
	case expressionName:
		if token.text == "true" || token.text == "false" {
			node := p.node(token.at, "literal", taskBool)
			node.value.boolean = token.text == "true"
			return node
		}
		return p.call(token, depth)
	case "(":
		value := p.parse(1, depth+1)
		p.expect(")")
		return value
	case "!", "+", "-":
		value := p.parse(8, depth+1)
		typ := taskNumber
		if token.kind == "!" {
			typ = taskBool
		}
		p.requireType(token.at, value, typ)
		return p.node(token.at, "unary"+token.kind, typ, value)
	default:
		p.fail(token.at, "expected a usage field, literal or subexpression")
		return nil
	}
}

func (p *expressionParser) call(token expressionToken, depth int) *expressionNode {
	if token.text == "u" || token.text == "tier" {
		return p.namedCall(token, depth)
	}
	var arity int
	switch token.text {
	case "abs", "floor", "ceil", "round":
		arity = 1
	case "min", "max":
		arity = 2
	default:
		p.fail(token.at, "unknown name %q", token.text)
		return nil
	}
	p.expect("(")
	args := make([]*expressionNode, arity)
	for i := range args {
		if i > 0 {
			p.expect(",")
		}
		args[i] = p.parse(1, depth+1)
		p.requireType(token.at, args[i], taskNumber)
	}
	if p.err == nil && p.next.kind != ")" {
		p.fail(p.next.at, "%s requires %d number argument(s)", token.text, arity)
	}
	p.expect(")")
	return p.node(token.at, token.text, taskNumber, args...)
}

func (p *expressionParser) namedCall(token expressionToken, depth int) *expressionNode {
	p.expect("(")
	name := p.expect(expressionString)
	if p.err != nil {
		return nil
	}
	if token.text == "u" {
		p.expect(")")
		field, ok := p.fields[name.text]
		if !ok {
			p.fail(name.at, "unknown usage field %q", name.text)
			return nil
		}
		node := p.node(token.at, "u", expressionType(field.Type))
		node.field = field
		return node
	}
	if strings.TrimSpace(name.text) == "" || len(name.text) > maxTaskTierBytes {
		p.fail(name.at, "tier name must contain 1 to %d bytes", maxTaskTierBytes)
		return nil
	}
	p.expect(",")
	value := p.parse(1, depth+1)
	p.requireType(token.at, value, taskNumber)
	p.expect(")")
	node := p.node(token.at, "tier", taskNumber, value)
	node.value.text = name.text
	return node
}

func (p *expressionParser) conditional(at, depth int, condition *expressionNode) *expressionNode {
	p.requireType(at, condition, taskBool)
	yes := p.parse(1, depth+1)
	p.expect(":")
	no := p.parse(1, depth+1)
	if p.err != nil {
		return nil
	}
	if yes.typ != no.typ {
		p.fail(at, "ternary branches must have the same type, got %s and %s", yes.typ, no.typ)
	}
	return p.node(at, "?", yes.typ, condition, yes, no)
}

func (p *expressionParser) binary(op expressionToken, left, right *expressionNode) *expressionNode {
	result := taskBool
	switch op.kind {
	case "==", "!=":
		if left.typ != right.typ {
			p.fail(op.at, "comparison operands must have the same type, got %s and %s", left.typ, right.typ)
		}
	case "&&", "||":
		p.requireType(op.at, left, taskBool)
		p.requireType(op.at, right, taskBool)
	case "<", "<=", ">", ">=":
		p.requireType(op.at, left, taskNumber)
		p.requireType(op.at, right, taskNumber)
	default:
		result = taskNumber
		p.requireType(op.at, left, taskNumber)
		p.requireType(op.at, right, taskNumber)
	}
	return p.node(op.at, op.kind, result, left, right)
}

func (p *expressionParser) node(at int, op string, typ expressionType, children ...*expressionNode) *expressionNode {
	height := 1
	for _, child := range children {
		if child != nil {
			height = max(height, child.height+1)
		}
	}
	p.nodes++
	if p.nodes > maxTaskExpressionNodes {
		p.fail(at, "expression contains too many nodes")
	}
	if height > maxTaskExpressionDepth {
		p.fail(at, "expression is nested too deeply")
	}
	return &expressionNode{op: op, typ: typ, at: at, height: height, children: children}
}

func (p *expressionParser) requireType(at int, value *expressionNode, typ expressionType) {
	if p.err == nil && value.typ != typ {
		p.fail(at, "expected %s, got %s", typ, value.typ)
	}
}

func (p *expressionParser) expect(kind string) expressionToken {
	if p.err != nil {
		return expressionToken{}
	}
	if p.next.kind != kind {
		p.fail(p.next.at, "expected %s", kind)
		return expressionToken{}
	}
	token := p.next
	p.advance()
	return token
}

func (p *expressionParser) advance() {
	if p.err == nil {
		p.next, p.err = p.lexer.next()
	}
}

func (p *expressionParser) fail(at int, format string, args ...any) {
	if p.err == nil {
		p.err = expressionErrorAt(at, format, args...)
	}
}

func expressionPrecedence(op string) int {
	switch op {
	case "?":
		return 1
	case "||":
		return 2
	case "&&":
		return 3
	case "==", "!=":
		return 4
	case "<", "<=", ">", ">=":
		return 5
	case "+", "-":
		return 6
	case "*", "/", "%":
		return 7
	default:
		return 0
	}
}
