package claude

import (
	"strings"
	"unicode"
)

var (
	effortLowMediumHigh         = []string{"low", "medium", "high"}
	effortLowMediumHighMax      = []string{"low", "medium", "high", "max"}
	effortLowMediumHighXHighMax = []string{"low", "medium", "high", "xhigh", "max"}
)

var effortFamilies = []struct {
	family string
	levels []string
}{
	{family: "claude-mythos-preview", levels: effortLowMediumHighMax},
	{family: "claude-mythos-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-fable-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-sonnet-4-6", levels: effortLowMediumHighMax},
	{family: "claude-sonnet-5-6", levels: effortLowMediumHighXHighMax},
	{family: "claude-sonnet-5-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-sonnet-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-opus-4-8", levels: effortLowMediumHighXHighMax},
	{family: "claude-opus-4-7", levels: effortLowMediumHighXHighMax},
	{family: "claude-opus-4-6", levels: effortLowMediumHighMax},
	{family: "claude-opus-4-5", levels: effortLowMediumHigh},
	{family: "claude-opus-5-6", levels: effortLowMediumHighXHighMax},
	{family: "claude-opus-5-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-opus-5", levels: effortLowMediumHighXHighMax},
	{family: "claude-haiku-5-5", levels: effortLowMediumHighXHighMax},
}

// EffortLevelsForModel returns the output_config.effort values accepted by a
// Claude model, ordered from the lightest to the deepest reasoning level.
func EffortLevelsForModel(model string) []string {
	id := normalizeEffortModelID(model)
	for _, entry := range effortFamilies {
		if id == entry.family || strings.HasPrefix(id, entry.family+"-") {
			return append([]string(nil), entry.levels...)
		}
	}
	return nil
}

// SupportsAdaptiveThinking reports whether a model accepts thinking.type=adaptive.
// Every model in the effort catalog does except Claude Opus 4.5, which takes
// output_config.effort but still enables thinking with a token budget.
func SupportsAdaptiveThinking(model string) bool {
	id := normalizeEffortModelID(model)
	if id == "claude-opus-4-5" || strings.HasPrefix(id, "claude-opus-4-5-") {
		return false
	}
	return EffortLevelsForModel(model) != nil
}

// manualThinkingBudgetRemoved lists known families that reject
// thinking.type=enabled. Adaptive support alone is not sufficient here:
// Opus 4.6 and Sonnet 4.6 also allow a manual budget.
var manualThinkingBudgetRemoved = []string{
	"claude-mythos-5",
	"claude-fable-5",
	"claude-sonnet-5",
	"claude-opus-5",
	"claude-opus-4-8",
	"claude-opus-4-7",
	"claude-haiku-5-5",
}

// RejectsManualThinkingBudget reports whether a model returns a 400 for
// thinking.type=enabled with budget_tokens. Such a model takes
// thinking.type=adaptive with output_config.effort instead.
func RejectsManualThinkingBudget(model string) bool {
	id := normalizeEffortModelID(model)
	// Vertex turns a dated model's suffix into @YYYYMMDD. Keep this local
	// to the Messages conversion, without changing shared billing lookups.
	if base, date, ok := strings.Cut(id, "@"); ok && len(date) == 8 && strings.Trim(date, "0123456789") == "" {
		id = base
	}
	if id == "claude-opus-4.7" || id == "claude-opus-4.8" {
		return true
	}
	for _, family := range manualThinkingBudgetRemoved {
		if id == family || strings.HasPrefix(id, family+"-") {
			return true
		}
	}
	return false
}

// Claude56ModelID returns the exact 5.6 catalog ID, or an empty string for other models.
func Claude56ModelID(model string) string {
	id := normalizeEffortModelID(model)
	switch id {
	case "claude-opus-5-6", "claude-sonnet-5-6":
		return id
	}
	return ""
}

// PreservesThinkingSignatures identifies models whose signed thinking history
// must survive request filtering and protocol conversion.
func PreservesThinkingSignatures(model string) bool {
	switch normalizeEffortModelID(model) {
	case "claude-opus-5-6", "claude-sonnet-5-6", "claude-opus-5-5", "claude-sonnet-5-5",
		"claude-haiku-5-5", "claude-fable-5-2", "claude-mythos-5-2":
		return true
	}
	return false
}

// IsOpus55 identifies the fixed Opus 5.5 ID after provider/local suffix normalization.
func IsOpus55(model string) bool {
	return normalizeEffortModelID(model) == "claude-opus-5-5"
}

// IsSonnet55 identifies the fixed Sonnet 5.5 ID after provider/local suffix normalization.
func IsSonnet55(model string) bool {
	return normalizeEffortModelID(model) == "claude-sonnet-5-5"
}

// IsHaiku55 identifies the fixed Haiku 5.5 ID after provider/local suffix normalization.
func IsHaiku55(model string) bool {
	return normalizeEffortModelID(model) == "claude-haiku-5-5"
}

// IsFable52 identifies Fable 5.2 after provider/local suffix normalization.
func IsFable52(model string) bool {
	return normalizeEffortModelID(model) == "claude-fable-5-2"
}

// IsMythos52 identifies Mythos 5.2 after provider/local suffix normalization.
func IsMythos52(model string) bool {
	return normalizeEffortModelID(model) == "claude-mythos-5-2"
}

func normalizeEffortModelID(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	id = strings.TrimPrefix(id, "models/")
	if slash := strings.IndexByte(id, '/'); slash >= 0 {
		id = strings.TrimPrefix(strings.TrimSpace(id[slash+1:]), "models/")
	}
	for _, prefix := range []string{"us.", "eu.", "apac.", "jp.", "au.", "us-gov.", "global."} {
		id = strings.TrimPrefix(id, prefix)
	}
	id = strings.TrimPrefix(id, "anthropic.")
	id = strings.TrimSuffix(id, "-thinking")
	// OpenRouter uses dotted minor versions for some models. Normalize them
	// before effort, thinking, and billing family lookups.
	if id == "claude-opus-5.6" {
		id = "claude-opus-5-6"
	}
	if id == "claude-opus-5.5" {
		id = "claude-opus-5-5"
	}
	if id == "claude-sonnet-5.6" {
		id = "claude-sonnet-5-6"
	}
	if id == "claude-sonnet-5.5" {
		id = "claude-sonnet-5-5"
	}
	if id == "claude-haiku-5.5" {
		id = "claude-haiku-5-5"
	}
	if mapped, ok := ModelIDReverseOverrides[id]; ok {
		id = mapped
	}
	if len(id) >= 9 {
		suffix := id[len(id)-9:]
		if suffix[0] == '-' || suffix[0] == '@' {
			digits := true
			for _, r := range suffix[1:] {
				if !unicode.IsDigit(r) {
					digits = false
					break
				}
			}
			if digits {
				id = id[:len(id)-9]
			}
		}
	}
	return id
}
