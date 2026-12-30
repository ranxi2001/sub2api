package taskprice

import "fmt"

const maxTaskCategoryCases = 64

// ValidateExpression checks the whole expression and evaluates representative
// task facts. Actual facts are always checked again when the price is applied.
func ValidateExpression(expression string, fields []Field) error {
	root, err := compileExpression(expression, fields)
	if err != nil {
		return err
	}
	return smokeExpression(root, fields)
}

type taskCategorySamples struct {
	field Field
	count int
}

func (category taskCategorySamples) at(index int) any {
	if category.field.Type == string(taskBool) {
		return index == 1
	}
	return category.field.Values[index]
}

func smokeExpression(root *expressionNode, fields []Field) error {
	defaults := make(map[string]any, len(fields))
	zero := make(map[string]any, len(fields))
	one := make(map[string]any, len(fields))
	high := make(map[string]any, len(fields))
	var categories []taskCategorySamples
	for _, field := range fields {
		var value any
		switch expressionType(field.Type) {
		case taskNumber:
			zero[field.Key], one[field.Key], high[field.Key] = 0.0, 1.0, taskSmokeHigh(field)
			value = 1.0
		case taskBool:
			categories = append(categories, taskCategorySamples{field: field, count: 2})
			value = false
		case taskEnum:
			if len(field.Values) == 0 {
				return fmt.Errorf("usage field %q needs enum values", field.Key)
			}
			categories = append(categories, taskCategorySamples{field: field, count: len(field.Values)})
			value = field.Values[0]
		}
		if field.Default != nil {
			var err error
			value, err = normalizeValue(field, field.Default, 1)
			if err != nil {
				return fmt.Errorf("usage field %q default: %w", field.Key, err)
			}
		}
		defaults[field.Key] = value
	}
	numericCases := []map[string]any{zero, one, high}
	check := func(values map[string]any) error {
		if _, _, err := evaluateExpression(root, values); err != nil {
			return fmt.Errorf("price expression smoke test: %w", err)
		}
		return nil
	}
	if err := check(defaults); err != nil {
		return err
	}
	// Vary each number alone as well as together to catch interactions such as
	// subtraction between counters with very different values.
	for _, field := range fields {
		if field.Type != string(taskNumber) {
			continue
		}
		baseline := defaults[field.Key]
		for _, values := range numericCases {
			defaults[field.Key] = values[field.Key]
			if err := check(defaults); err != nil {
				return fmt.Errorf("usage field %q: %w", field.Key, err)
			}
		}
		defaults[field.Key] = baseline
	}
	return smokeCategories(append(numericCases, defaults), categories, check)
}

func taskSmokeHigh(field Field) float64 {
	if limit := taskNumericLimit(field); limit > 0 {
		return float64(limit)
	}
	return taskCountLimit
}

func smokeCategories(vectors []map[string]any, categories []taskCategorySamples, check func(map[string]any) error) error {
	cases := 1
	useEndpoints := false
	for _, category := range categories {
		if cases > maxTaskCategoryCases/category.count {
			cases, useEndpoints = maxTaskCategoryCases, true
			break
		}
		cases *= category.count
	}
	for scenario := range cases {
		for _, vector := range vectors {
			choice := scenario
			for i, category := range categories {
				index := choice % category.count
				if useEndpoints {
					// Spread the six varying bits across all categories so that
					// each is still exercised at both endpoints within the cap.
					index = ((scenario >> (i % 6)) & 1) * (category.count - 1)
				}
				vector[category.field.Key] = category.at(index)
				choice /= category.count
			}
			if err := check(vector); err != nil {
				return err
			}
		}
	}
	return nil
}
