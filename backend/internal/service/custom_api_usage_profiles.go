package service

import (
	"bytes"
	"encoding/json"
	"strings"
)

// CustomAPIUsageProfile selects a reading rule for exact billing model names.
type CustomAPIUsageProfile struct {
	Models []string       `json:"models"`
	Usage  CustomAPIUsage `json:"usage"`
}

func (a *CustomAPI) checkUsageProfiles() string {
	if len(a.UsageProfiles) > 100 {
		return "Use at most 100 usage profiles."
	}
	seen := make(map[string]bool)
	for i := range a.UsageProfiles {
		p := &a.UsageProfiles[i]
		if len(p.Models) == 0 || len(p.Models) > 100 {
			return "Enter one to 100 models per usage profile."
		}
		for j, model := range p.Models {
			model = strings.TrimSpace(model)
			if !validCatalogName(model) {
				return "Enter a valid model name in each usage profile."
			}
			if seen[model] {
				return "A model cannot belong to more than one usage profile."
			}
			seen[model] = true
			p.Models[j] = model
		}
		if message := p.Usage.check(); message != "" {
			return "Usage profile: " + message
		}
	}
	return ""
}

// UnmarshalJSON rejects misspelled profile and usage fields instead of silently
// accepting a rule that would charge according to an unintended default.
func (p *CustomAPIUsageProfile) UnmarshalJSON(data []byte) error {
	type profile CustomAPIUsageProfile
	var decoded profile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*p = CustomAPIUsageProfile(decoded)
	return nil
}

// UsageForModel chooses the model after API key mapping, before account mapping.
func (a *CustomAPIRoute) UsageForModel(model string) CustomAPIUsage {
	for _, profile := range a.UsageProfiles {
		for _, name := range profile.Models {
			if name == model {
				return profile.Usage
			}
		}
	}
	return a.Usage
}

// WithUsage keeps the compiled route immutable while selecting a reading rule.
func (a *CustomAPIRoute) WithUsage(usage CustomAPIUsage) *CustomAPIRoute {
	clone := *a
	clone.Usage = usage
	return &clone
}

// MeasureSnapshot preserves the rule in force at submission; older tasks fall
// back to the current default, as they did before snapshots existed.
func (a *CustomAPIRoute) MeasureSnapshot(usage *CustomAPIUsage, expected CustomAPIMeter, response []byte) CustomAPIMeter {
	if usage != nil {
		return a.WithUsage(*usage).Measure(expected, response)
	}
	return a.Measure(expected, response)
}
