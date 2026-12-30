package taskprice

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	taskCountLimit            = 128
	taskDefaultSecondsLimit   = 3600
	taskAggregateSecondsLimit = 12 * 60 * 60 * taskCountLimit
)

func taskNumericLimit(field Field) int {
	switch field.Unit {
	case "second":
		if field.MaxSeconds > 0 {
			return min(field.MaxSeconds, taskAggregateSecondsLimit)
		}
		return taskDefaultSecondsLimit
	case "count":
		return taskCountLimit
	case "token", "credit":
		return math.MaxInt32
	default:
		return 0
	}
}

func normalizeValue(f Field, v any, divisor float64) (any, error) {
	switch f.Type {
	case "number":
		var n float64
		switch x := v.(type) {
		case json.Number:
			var err error
			n, err = x.Float64()
			if err != nil {
				return nil, fmt.Errorf("invalid number")
			}
		case float64:
			n = x
		case float32:
			n = float64(x)
		case int:
			n = float64(x)
		case int64:
			n = float64(x)
		default:
			return nil, fmt.Errorf("expected number")
		}
		n /= divisor
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return nil, fmt.Errorf("number out of range")
		}
		if limit := taskNumericLimit(f); limit > 0 && n > float64(limit) {
			return nil, fmt.Errorf("number exceeds %s limit of %d", f.Unit, limit)
		}
		return n, nil
	case "boolean":
		if x, ok := v.(bool); ok {
			return x, nil
		}
		return nil, fmt.Errorf("expected boolean")
	case "enum":
		if x, ok := v.(string); ok {
			for _, allowed := range f.Values {
				if x == allowed {
					return x, nil
				}
			}
		}
		return nil, fmt.Errorf("invalid enum value")
	default:
		return nil, fmt.Errorf("invalid field type")
	}
}

func decodePayload(data []byte) (any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var payload any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("trailing JSON")
	} else if err != io.EOF {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	switch payload.(type) {
	case map[string]any, []any:
		return payload, nil
	default:
		return nil, fmt.Errorf("JSON payload must be an object or array")
	}
}

// walkPath supports ordinary members, numeric array indexes, # count, and #.field sums.
func walkPath(value any, parts []string) (any, bool, error) {
	if len(parts) == 0 {
		if value == nil {
			return nil, true, fmt.Errorf("null value")
		}
		return value, true, nil
	}
	part := parts[0]
	if part == "#" {
		array, ok := value.([]any)
		if !ok {
			return nil, true, fmt.Errorf("expected array")
		}
		if len(parts) == 1 {
			return float64(len(array)), true, nil
		}
		sum := 0.0
		for _, item := range array {
			v, found, err := walkPath(item, parts[1:])
			if err != nil {
				return nil, true, err
			}
			if !found {
				return nil, true, fmt.Errorf("missing array item value")
			}
			n, err := normalizeValue(Field{Type: "number"}, v, 1)
			if err != nil {
				return nil, true, err
			}
			amount, ok := n.(float64)
			if !ok {
				return nil, true, fmt.Errorf("expected numeric array item")
			}
			sum += amount
			if math.IsInf(sum, 0) {
				return nil, true, fmt.Errorf("sum out of range")
			}
		}
		return sum, true, nil
	}
	switch x := value.(type) {
	case map[string]any:
		v, ok := x[part]
		if !ok {
			return nil, false, nil
		}
		return walkPath(v, parts[1:])
	case []any:
		i, err := strconv.Atoi(part)
		if err != nil || i < 0 {
			return nil, true, fmt.Errorf("expected array index")
		}
		if i >= len(x) {
			return nil, false, nil
		}
		return walkPath(x[i], parts[1:])
	default:
		return nil, true, fmt.Errorf("invalid path traversal")
	}
}

func extract(payload any, path string, field Field, divisor float64) (any, bool, error) {
	if payload == nil || path == "" {
		return nil, false, nil
	}
	v, found, err := walkPath(payload, strings.Split(path, "."))
	if err != nil || !found {
		return nil, found, err
	}
	if divisor == 0 {
		divisor = 1
	}
	v, err = normalizeValue(field, v, divisor)
	return v, true, err
}

func Estimate(profile Profile, request []byte) (*Snapshot, error) {
	program, err := compileProfile(profile)
	if err != nil {
		return nil, err
	}
	payload, err := decodePayload(request)
	if err != nil {
		return nil, err
	}
	facts := make(map[string]any, len(profile.Fields))
	for _, f := range profile.Fields {
		divisor := f.RequestDivide
		if divisor == 0 {
			divisor = f.Divide
		}
		v, found, err := extract(payload, f.RequestPath, f, divisor)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", f.Key, err)
		}
		if !found && f.Default != nil {
			v, err = normalizeValue(f, f.Default, 1)
			found = true
			if err != nil {
				return nil, err
			}
		}
		if !found {
			return nil, fmt.Errorf("field %q has no estimate source", f.Key)
		}
		facts[f.Key] = v
	}
	amount, tier, err := evaluateExpression(program, facts)
	if err != nil {
		return nil, err
	}
	return &Snapshot{Profile: cloneProfile(profile), Facts: facts, Amount: amount, Tier: tier}, nil
}

func cloneProfile(p Profile) Profile {
	p.Models = append([]string(nil), p.Models...)
	fields := make([]Field, len(p.Fields))
	copy(fields, p.Fields)
	for i := range fields {
		fields[i].Values = append([]string(nil), fields[i].Values...)
	}
	p.Fields = fields
	return p
}

func Complete(snapshot *Snapshot, response []byte) (*Snapshot, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("nil snapshot")
	}
	if math.IsNaN(snapshot.SettlementRate) || math.IsInf(snapshot.SettlementRate, 0) || snapshot.SettlementRate < 0 {
		return nil, fmt.Errorf("invalid settlement rate")
	}
	p := snapshot.Profile
	program, err := compileProfile(p)
	if err != nil {
		return nil, err
	}
	if len(snapshot.Facts) != len(p.Fields) {
		return nil, fmt.Errorf("invalid snapshot facts")
	}
	facts := make(map[string]any, len(p.Fields))
	for _, f := range p.Fields {
		v, ok := snapshot.Facts[f.Key]
		if !ok {
			return nil, fmt.Errorf("missing snapshot field %q", f.Key)
		}
		normalized, err := normalizeValue(f, v, 1)
		if err != nil {
			return nil, fmt.Errorf("snapshot field %q: %w", f.Key, err)
		}
		facts[f.Key] = normalized
	}
	amount, tier, err := evaluateExpression(program, facts)
	if err != nil || amount != snapshot.Amount || tier != snapshot.Tier {
		return nil, fmt.Errorf("invalid snapshot result")
	}
	payload, err := decodePayload(response)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, f := range p.Fields {
		v, found, err := extract(payload, f.ResponsePath, f, f.Divide)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", f.Key, err)
		}
		if found {
			changed = changed || facts[f.Key] != v
			facts[f.Key] = v
		}
	}
	if changed {
		amount, tier, err = evaluateExpression(program, facts)
		if err != nil {
			return nil, err
		}
	}
	return &Snapshot{Profile: cloneProfile(p), Facts: facts, Amount: amount, Tier: tier, SettlementRate: snapshot.SettlementRate}, nil
}
