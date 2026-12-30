package taskprice

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

type Field struct {
	Key           string   `json:"key"`
	Type          string   `json:"type"`
	Unit          string   `json:"unit,omitempty"`
	Values        []string `json:"values,omitempty"`
	RequestPath   string   `json:"request_path,omitempty"`
	ResponsePath  string   `json:"response_path,omitempty"`
	Default       any      `json:"default,omitempty"`
	Divide        float64  `json:"divide,omitempty"`
	RequestDivide float64  `json:"request_divide,omitempty"`
	MaxSeconds    int      `json:"max_seconds,omitempty"`
	UnitLabel     string   `json:"unit_label,omitempty"`
}
type Profile struct {
	Currency   string   `json:"currency,omitempty"`
	Models     []string `json:"models"`
	Expression string   `json:"expression"`
	Fields     []Field  `json:"fields"`
}
type Snapshot struct {
	SettlementRate float64        `json:"settlement_rate,omitempty"`
	Profile        Profile        `json:"profile"`
	Facts          map[string]any `json:"facts"`
	Amount         float64        `json:"amount"`
	Tier           string         `json:"tier"`
}

var fieldKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var pathPartPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Validate checks the settings and smoke-tests representative task facts.
func Validate(profiles []Profile) error {
	models := map[string]bool{}
	hasDefault := false
	for i, p := range profiles {
		program, err := compileProfile(p)
		if err != nil {
			return fmt.Errorf("profile %d: %w", i, err)
		}
		if len(p.Models) == 0 {
			if hasDefault {
				return fmt.Errorf("duplicate default profile")
			}
			hasDefault = true
		}
		for _, model := range p.Models {
			if models[model] {
				return fmt.Errorf("profile %d: duplicate model %q", i, model)
			}
			models[model] = true
		}
		if err := smokeExpression(program, p.Fields); err != nil {
			return fmt.Errorf("profile %d expression: %w", i, err)
		}
	}
	return nil
}

// compileProfile checks the definition and types. Settings validation also
// runs smoke vectors. Runtime callers evaluate the same program with their
// actual facts, including facts recovered from a persisted snapshot.
func compileProfile(p Profile) (*expressionNode, error) {
	if p.Currency != "" && p.Currency != "USD" && p.Currency != "CNY" {
		return nil, fmt.Errorf("invalid currency")
	}
	if len(p.Models) > 100 {
		return nil, fmt.Errorf("too many models")
	}
	models := make(map[string]bool, len(p.Models))
	for _, model := range p.Models {
		if model == "" || strings.TrimSpace(model) != model || models[model] {
			return nil, fmt.Errorf("invalid or duplicate model %q", model)
		}
		models[model] = true
	}
	if len(p.Fields) > maxTaskExpressionFields {
		return nil, fmt.Errorf("too many fields")
	}
	for _, f := range p.Fields {
		if !fieldKeyPattern.MatchString(f.Key) {
			return nil, fmt.Errorf("invalid field %q", f.Key)
		}
		if err := validateField(f); err != nil {
			return nil, fmt.Errorf("field %q: %w", f.Key, err)
		}
	}
	program, err := compileExpression(p.Expression, p.Fields)
	if err != nil {
		return nil, fmt.Errorf("expression: %w", err)
	}
	return program, nil
}

func validateField(f Field) error {
	if f.Type != "number" && f.Type != "boolean" && f.Type != "enum" {
		return fmt.Errorf("invalid type")
	}
	if f.Unit != "" && f.Unit != "second" && f.Unit != "count" && f.Unit != "token" && f.Unit != "credit" {
		return fmt.Errorf("invalid unit")
	}
	if f.Type != "number" && (f.Unit != "" || f.Divide != 0 || f.RequestDivide != 0 || f.MaxSeconds != 0) {
		return fmt.Errorf("numeric options on non-number")
	}
	if f.MaxSeconds < 0 || f.MaxSeconds > taskAggregateSecondsLimit || (f.MaxSeconds > 0 && f.Unit != "second") {
		return fmt.Errorf("invalid max_seconds")
	}
	for _, d := range []float64{f.Divide, f.RequestDivide} {
		if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 {
			return fmt.Errorf("invalid divisor")
		}
	}
	if f.Type == "enum" {
		if len(f.Values) == 0 {
			return fmt.Errorf("enum needs values")
		}
		seen := map[string]bool{}
		for _, v := range f.Values {
			if v == "" || seen[v] {
				return fmt.Errorf("invalid enum values")
			}
			seen[v] = true
		}
	} else if len(f.Values) != 0 {
		return fmt.Errorf("values on non-enum")
	}
	for _, path := range []string{f.RequestPath, f.ResponsePath} {
		if path != "" && !validPath(path) {
			return fmt.Errorf("invalid path %q", path)
		}
	}
	if f.RequestPath == "" && f.ResponsePath == "" && f.Default == nil {
		return fmt.Errorf("field has no source")
	}
	if f.Default != nil {
		if _, err := normalizeValue(f, f.Default, 1); err != nil {
			return fmt.Errorf("invalid default: %w", err)
		}
	}
	return nil
}

func validPath(path string) bool {
	parts := strings.Split(path, ".")
	for i, part := range parts {
		if part == "#" {
			if i < len(parts)-1 && parts[i+1] == "#" {
				return false
			}
			continue
		}
		if !pathPartPattern.MatchString(part) {
			return false
		}
	}
	return true
}

// Select prefers an exact match over the empty-model fallback.
func Select(profiles []Profile, model string) *Profile {
	var fallback *Profile
	for i := range profiles {
		if len(profiles[i].Models) == 0 {
			fallback = &profiles[i]
			continue
		}
		for _, m := range profiles[i].Models {
			if m == model {
				return &profiles[i]
			}
		}
	}
	return fallback
}
