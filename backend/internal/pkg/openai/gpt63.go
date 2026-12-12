package openai

import "strings"

// GPT63ModelID recognizes the published Astra model and local effort, compact
// and date aliases. Disabled effort aliases stay recognizable for validation.
// Do not infer unpublished Sol/Pro models or inherit GPT-6.2 entitlements.
func GPT63ModelID(model string) string {
	const base = "gpt-6.3-astra"
	canonical := CanonicalizeOpenAIModelAliasSpelling(model)
	if canonical == base {
		return base
	}
	suffix, ok := strings.CutPrefix(canonical, base+"-")
	if !ok {
		return ""
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "openai-compact":
		return base
	}
	// Match the existing local billing date-alias contract (YYYY-MM-DD).
	if len(suffix) == 10 && suffix[4] == '-' && suffix[7] == '-' {
		for i, r := range suffix {
			if i != 4 && i != 7 && (r < '0' || r > '9') {
				return ""
			}
		}
		return base
	}
	return ""
}
