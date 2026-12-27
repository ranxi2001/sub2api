package service

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	maxExpressionBytes = 8192
	maxExpressionNodes = 2048
	maxExpressionDepth = 64
	maxExpressionText  = 256
)

// The Go parser is only a syntax reader. The evaluator has no reflection,
// selectors, I/O, loops, or arbitrary function calls. Only this small set of
// operators can be compiled into a tariff.
type catalogVariables map[string]float64

// catalogScope is everything that one settlement can look at. Amounts and the
// clock are numbers, request details are text.
type catalogScope struct {
	numbers catalogVariables
	tier    string // The service tier that is billed. Empty for standard.
	effort  string // The reasoning effort that was forwarded.
	request *PricingRequest
	matched []string // Names of the rules that this evaluation used.
	explain bool
	steps   []CatalogQuoteStep
}

type catalogNumber func(*catalogScope) float64

// catalogText returns no value for a missing field and several for a path
// that covers a list.
type catalogText func(*catalogScope) []string

type catalogValue struct {
	number   catalogNumber
	text     catalogText
	literal  *string  // A quoted text.
	constant *float64 // A plain number.
}

// catalogProgram is a compiled expression with what it needs from a request.
type catalogProgram struct {
	evaluate    catalogNumber
	params      []string
	headers     []string
	readsTier   bool
	breakpoints []int // Context sizes where the price can change.
}

var (
	catalogClockNames = []string{"hour", "minute", "weekday", "month", "day"}
	catalogNumberName = func() map[string]bool {
		names := map[string]bool{"base": true, "ctx": true, "out": true}
		for _, key := range slices.Concat(catalogUsageKeys, catalogClockNames) {
			names[key] = true
		}
		return names
	}()
)

// expressionError tells the editor what is wrong and where. Position counts
// characters from zero.
func expressionError(kind, message, name string, position int) error {
	return infraerrors.New(http.StatusBadRequest, "INVALID_PRICE_EXPRESSION", message).WithMetadata(map[string]string{
		"kind": kind, "name": name, "position": strconv.Itoa(position),
	})
}

type catalogCompiler struct {
	source  string
	nodes   int
	err     error
	program *catalogProgram
}

func compileCatalogExpression(raw string) (*catalogProgram, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, expressionError("empty", "Enter a price expression.", "", 0)
	}
	if len(raw) > maxExpressionBytes || !utf8.ValidString(raw) {
		return nil, expressionError("too_long", "The price expression is too long.", "", 0)
	}
	// Go ends a statement at a line break. Spaces keep every position.
	source := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw)
	c := &catalogCompiler{source: source, program: &catalogProgram{}}
	if at := commentPosition(source); at >= 0 {
		return nil, c.fail("syntax", "Comments are not supported in a price expression.", "", at)
	}
	root, err := parser.ParseExpr(source)
	if err != nil {
		at := len(source)
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 {
			at = list[0].Pos.Offset
		}
		return nil, c.fail("syntax", "The price expression is incomplete or has a misplaced symbol.", "", at)
	}
	value := c.walk(root, 0)
	if c.err != nil {
		return nil, c.err
	}
	c.program.evaluate = c.asNumber(value, root)
	if c.err != nil {
		return nil, c.err
	}
	slices.Sort(c.program.breakpoints)
	c.program.breakpoints = slices.Compact(c.program.breakpoints)
	return c.program, nil
}

// commentPosition finds // or /* outside quoted text.
func commentPosition(source string) int {
	quoted := false
	for i := 0; i < len(source)-1; i++ {
		switch {
		case quoted && source[i] == '\\':
			i++
		case source[i] == '"':
			quoted = !quoted
		case !quoted && source[i] == '/' && (source[i+1] == '/' || source[i+1] == '*'):
			return i
		}
	}
	return -1
}

func (c *catalogCompiler) fail(kind, message, name string, offset int) error {
	if c.err == nil {
		offset = min(max(offset, 0), len(c.source))
		c.err = expressionError(kind, message, name, utf8.RuneCountInString(c.source[:offset]))
	}
	return c.err
}

func (c *catalogCompiler) failAt(node ast.Node, kind, message, name string) catalogValue {
	_ = c.fail(kind, message, name, int(node.Pos())-1)
	return catalogValue{}
}

func (c *catalogCompiler) walk(node ast.Expr, depth int) catalogValue {
	if c.err != nil {
		return catalogValue{}
	}
	c.nodes++
	if c.nodes > maxExpressionNodes || depth > maxExpressionDepth {
		return c.failAt(node, "too_complex", "The price expression is too complex.", "")
	}
	switch e := node.(type) {
	case *ast.ParenExpr:
		return c.walk(e.X, depth+1)
	case *ast.Ident:
		return c.identifier(e)
	case *ast.BasicLit:
		return c.constant(e)
	case *ast.UnaryExpr:
		return c.unary(e, depth)
	case *ast.BinaryExpr:
		return c.binary(e, depth)
	case *ast.CallExpr:
		return c.call(e, depth)
	}
	return c.failAt(node, "syntax", "Use names, numbers, quoted text, operators and the listed functions.", "")
}

func (c *catalogCompiler) identifier(e *ast.Ident) catalogValue {
	switch name := e.Name; {
	case name == "service_tier":
		c.program.readsTier = true
		return catalogValue{text: func(s *catalogScope) []string { return []string{s.tier} }}
	case name == "effort":
		return catalogValue{text: func(s *catalogScope) []string { return []string{s.effort} }}
	case catalogNumberName[name]:
		return catalogValue{number: func(s *catalogScope) float64 { return s.numbers[name] }}
	}
	return c.failAt(e, "unknown_name", "Unknown name in the price expression: "+e.Name+".", e.Name)
}

func (c *catalogCompiler) constant(e *ast.BasicLit) catalogValue {
	switch e.Kind {
	case token.STRING:
		text, err := strconv.Unquote(e.Value)
		if err != nil || e.Value[0] != '"' || len(text) > maxExpressionText {
			return c.failAt(e, "text", "Write text in double quotes, with at most 256 bytes.", "")
		}
		return catalogValue{literal: &text, text: func(*catalogScope) []string { return []string{text} }}
	case token.INT, token.FLOAT:
		x, err := strconv.ParseFloat(e.Value, 64)
		if err == nil && x <= 1e12 && !strings.ContainsAny(e.Value, "xX_") {
			return catalogValue{constant: &x, number: func(*catalogScope) float64 { return x }}
		}
	}
	return c.failAt(e, "number", "Use a decimal number up to 1000000000000.", e.Value)
}

// asNumber converts request text. A missing or non-numeric field counts as
// zero, so a customer cannot turn the amount into an invalid number.
func (c *catalogCompiler) asNumber(v catalogValue, node ast.Node) catalogNumber {
	if c.err != nil {
		return nil
	}
	if v.literal != nil {
		c.failAt(node, "text", "Text can only be compared or passed to a function.", *v.literal)
		return nil
	}
	if v.number != nil {
		return v.number
	}
	read := v.text
	return func(s *catalogScope) float64 {
		x, _ := firstNumber(read(s))
		return x
	}
}

func firstNumber(values []string) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	if values[0] == "true" {
		return 1, true
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(values[0]), 64)
	if err != nil || math.IsNaN(x) || math.Abs(x) > 1e12 {
		return 0, false
	}
	return x, true
}

func (c *catalogCompiler) unary(e *ast.UnaryExpr, depth int) catalogValue {
	a := c.asNumber(c.walk(e.X, depth+1), e.X)
	if c.err != nil {
		return catalogValue{}
	}
	switch e.Op {
	case token.ADD:
		return catalogValue{number: a}
	case token.SUB:
		return catalogValue{number: func(s *catalogScope) float64 { return -a(s) }}
	case token.NOT:
		return catalogValue{number: func(s *catalogScope) float64 {
			x := a(s)
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return math.NaN()
			}
			return tariffTruth(x == 0)
		}}
	}
	return c.failAt(e, "operator", "This operator is not supported in a price expression.", e.Op.String())
}

func (c *catalogCompiler) binary(e *ast.BinaryExpr, depth int) catalogValue {
	left, right := c.walk(e.X, depth+1), c.walk(e.Y, depth+1)
	if c.err != nil {
		return catalogValue{}
	}
	compares := slices.Contains([]token.Token{token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ}, e.Op)
	if compares && (left.text != nil || right.text != nil) {
		return c.compareText(e, left, right)
	}
	if compares {
		c.noteBreakpoint(e, right)
	}
	a, b := c.asNumber(left, e.X), c.asNumber(right, e.Y)
	if c.err != nil {
		return catalogValue{}
	}
	switch e.Op {
	case token.QUO:
		if right.constant == nil || *right.constant < 1e-12 {
			_ = c.fail("divisor", "Divide only by a positive number.", "", int(e.Y.Pos())-1)
			return catalogValue{}
		}
	case token.ADD, token.SUB, token.MUL, token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ, token.LAND, token.LOR:
	default:
		_ = c.fail("operator", "This operator is not supported in a price expression.", e.Op.String(), int(e.OpPos)-1)
		return catalogValue{}
	}
	op := e.Op
	return catalogValue{number: func(s *catalogScope) float64 { return calculate(op, a(s), b(s)) }}
}

func calculate(op token.Token, x, y float64) float64 {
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

// noteBreakpoint remembers "ctx > 200000" so a quote can show both sides.
func (c *catalogCompiler) noteBreakpoint(e *ast.BinaryExpr, right catalogValue) {
	name, ok := e.X.(*ast.Ident)
	if !ok || right.constant == nil || (name.Name != "ctx" && name.Name != "p") {
		return
	}
	size := int(*right.constant)
	if e.Op == token.LSS || e.Op == token.GEQ {
		size--
	}
	if size > 0 {
		c.program.breakpoints = append(c.program.breakpoints, size)
	}
}

// compareText compares request details. With quoted text on one side the
// values are compared as text, otherwise as numbers. A missing field equals
// nothing.
func (c *catalogCompiler) compareText(e *ast.BinaryExpr, left, right catalogValue) catalogValue {
	op := e.Op
	if left.literal != nil || right.literal != nil {
		if left.text == nil || right.text == nil || (op != token.EQL && op != token.NEQ) {
			_ = c.fail("text", "Compare text with == or != only.", "", int(e.OpPos)-1)
			return catalogValue{}
		}
		a, b := left.text, right.text
		return catalogValue{number: func(s *catalogScope) float64 {
			theirs := b(s)
			equal := slices.ContainsFunc(a(s), func(x string) bool {
				return slices.ContainsFunc(theirs, func(y string) bool { return strings.EqualFold(x, y) })
			})
			return tariffTruth(equal == (op == token.EQL))
		}}
	}
	numeric := func(v catalogValue) func(*catalogScope) (float64, bool) {
		if v.text != nil {
			return func(s *catalogScope) (float64, bool) { return firstNumber(v.text(s)) }
		}
		return func(s *catalogScope) (float64, bool) { return v.number(s), true }
	}
	a, b := numeric(left), numeric(right)
	return catalogValue{number: func(s *catalogScope) float64 {
		x, okX := a(s)
		y, okY := b(s)
		if !okX || !okY {
			return tariffTruth(op == token.NEQ)
		}
		return calculate(op, x, y)
	}}
}

func (c *catalogCompiler) call(e *ast.CallExpr, depth int) catalogValue {
	f, ok := e.Fun.(*ast.Ident)
	if !ok || e.Ellipsis.IsValid() {
		return c.failAt(e, "syntax", "Use names, numbers, quoted text, operators and the listed functions.", "")
	}
	name := f.Name
	limits, known := map[string][2]int{
		"choose": {3, 3}, "label": {2, 2}, "min": {2, 8}, "max": {2, 8},
		"abs": {1, 1}, "floor": {1, 1}, "ceil": {1, 1}, "round": {1, 1},
		"param": {1, 1}, "header": {1, 1}, "has": {2, 2}, "exists": {1, 1},
		"time_between": {2, 2}, "date_between": {2, 2},
	}[name]
	if !known {
		return c.failAt(e, "unknown_function", "Unknown function in the price expression: "+name+".", name)
	}
	if len(e.Args) < limits[0] || len(e.Args) > limits[1] {
		return c.failAt(e, "arguments", "Wrong number of values for "+name+".", name)
	}
	args := make([]catalogValue, len(e.Args))
	for i, arg := range e.Args {
		args[i] = c.walk(arg, depth+1)
	}
	if c.err != nil {
		return catalogValue{}
	}
	quoted := func(i int) string {
		if args[i].literal == nil {
			c.failAt(e.Args[i], "text", "Write this value of "+name+" in double quotes.", name)
			return ""
		}
		return *args[i].literal
	}
	switch name {
	case "param", "header":
		return c.requestField(e, name, quoted(0))
	case "has":
		read, part := c.textOf(args[0], e.Args[0]), strings.ToLower(quoted(1))
		return catalogValue{number: func(s *catalogScope) float64 {
			return tariffTruth(slices.ContainsFunc(read(s), func(x string) bool { return strings.Contains(strings.ToLower(x), part) }))
		}}
	case "exists":
		read := c.textOf(args[0], e.Args[0])
		return catalogValue{number: func(s *catalogScope) float64 { return tariffTruth(len(read(s)) > 0) }}
	case "time_between":
		return c.timeRange(e, quoted(0), quoted(1))
	case "date_between":
		return c.dateRange(e, quoted(0), quoted(1))
	case "label":
		title, amount := quoted(0), c.asNumber(args[1], e.Args[1])
		if c.err == nil && !validRuleName(title) {
			return c.failAt(e.Args[0], "label", "A label needs 1 to 40 characters.", title)
		}
		return catalogValue{number: func(s *catalogScope) float64 {
			if !slices.Contains(s.matched, title) {
				s.matched = append(s.matched, title)
			}
			return amount(s)
		}}
	}
	return c.arithmetic(e, name, args)
}

func (c *catalogCompiler) textOf(v catalogValue, node ast.Node) catalogText {
	if v.text == nil && c.err == nil {
		c.failAt(node, "text", "Pass a request field, such as param(\"thinking.type\").", "")
	}
	return v.text
}

func (c *catalogCompiler) requestField(e *ast.CallExpr, kind, key string) catalogValue {
	if c.err != nil {
		return catalogValue{}
	}
	if kind == "header" {
		key = strings.ToLower(key)
		if !validPricingHeader(key) {
			return c.failAt(e.Args[0], "header", "This header cannot be used in a price rule.", key)
		}
		if !slices.Contains(c.program.headers, key) {
			c.program.headers = append(c.program.headers, key)
		}
		return catalogValue{text: func(s *catalogScope) []string { return s.request.header(key) }}
	}
	if !validPricingParam(key) {
		return c.failAt(e.Args[0], "param", "Invalid request parameter path.", key)
	}
	if !slices.Contains(c.program.params, key) {
		c.program.params = append(c.program.params, key)
	}
	return catalogValue{text: func(s *catalogScope) []string { return s.request.param(key) }}
}

func (c *catalogCompiler) arithmetic(e *ast.CallExpr, name string, args []catalogValue) catalogValue {
	numbers := make([]catalogNumber, len(args))
	for i := range args {
		numbers[i] = c.asNumber(args[i], e.Args[i])
	}
	if c.err != nil {
		return catalogValue{}
	}
	switch name {
	case "choose":
		return catalogValue{number: func(s *catalogScope) float64 {
			condition := numbers[0](s)
			switch {
			case math.IsNaN(condition) || math.IsInf(condition, 0):
				return math.NaN()
			case condition != 0:
				return numbers[1](s)
			}
			return numbers[2](s)
		}}
	case "min", "max":
		pick := math.Min
		if name == "max" {
			pick = math.Max
		}
		return catalogValue{number: func(s *catalogScope) float64 {
			x := numbers[0](s)
			for _, next := range numbers[1:] {
				x = pick(x, next(s))
			}
			return x
		}}
	}
	apply := map[string]func(float64) float64{"abs": math.Abs, "floor": math.Floor, "ceil": math.Ceil, "round": math.Round}[name]
	return catalogValue{number: func(s *catalogScope) float64 { return apply(numbers[0](s)) }}
}

// timeRange covers [from, to) of each day and may cross midnight.
func (c *catalogCompiler) timeRange(e *ast.CallExpr, from, to string) catalogValue {
	if c.err != nil {
		return catalogValue{}
	}
	start, okStart := clockMinutes(from)
	end, okEnd := clockMinutes(to)
	if !okStart || !okEnd || start == end {
		return c.failAt(e, "time", "Use two different times, such as \"23:00\" and \"08:00\".", "")
	}
	return catalogValue{number: func(s *catalogScope) float64 {
		now := s.numbers["hour"]*60 + s.numbers["minute"]
		if start < end {
			return tariffTruth(now >= start && now < end)
		}
		return tariffTruth(now >= start || now < end)
	}}
}

// clockMinutes accepts 24:00 as the end of a day.
func clockMinutes(value string) (float64, bool) {
	if value == "24:00" {
		return 24 * 60, true
	}
	at, err := time.Parse("15:04", value)
	if err != nil || len(value) != 5 {
		return 0, false
	}
	return float64(at.Hour()*60 + at.Minute()), true
}

// dateRange includes both days. An empty side is open.
func (c *catalogCompiler) dateRange(e *ast.CallExpr, from, to string) catalogValue {
	if c.err != nil {
		return catalogValue{}
	}
	start, okStart := calendarDay(from, 0)
	end, okEnd := calendarDay(to, 99991231)
	if !okStart || !okEnd || start > end || (from == "" && to == "") {
		return c.failAt(e, "date", "Use dates such as \"2026-01-01\", with the start first.", "")
	}
	return catalogValue{number: func(s *catalogScope) float64 {
		today := s.numbers["year"]*10000 + s.numbers["month"]*100 + s.numbers["day"]
		return tariffTruth(today >= start && today <= end)
	}}
}

func calendarDay(value string, open float64) (float64, bool) {
	if value == "" {
		return open, true
	}
	at, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return 0, false
	}
	return float64(at.Year()*10000 + int(at.Month())*100 + at.Day()), true
}

func tariffTruth(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}
