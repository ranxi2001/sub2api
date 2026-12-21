package service

import (
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"strconv"
	"strings"
)

var UpstreamPoolManagedKeys = []string{"upstream_pool_id", "upstream_pool_concurrency", "upstream_cost_first", "upstream_model_costs", "upstream_capability_hold", "upstream_pool_quote", "upstream_model_routes", "upstream_pool_scheduling"}
var ErrUpstreamPoolConflict = infraerrors.Conflict("UPSTREAM_POOL_CONFLICT", "上游池或账号已变化，请刷新后重试")

// This gate is additive. It never clears account-level or manual holds.
func UpstreamCapabilityBlocked(a *Account, groupID *int64, model, endpoint, effort string) bool {
	if a == nil {
		return false
	}
	gate, ok := a.Extra["upstream_capability_hold"].(map[string]any)
	if !ok {
		return false
	}
	target, _ := gate["model"].(string)
	mapped := a.GetMappedModel(model)
	matches := strings.EqualFold(model, target) || strings.EqualFold(mapped, target)
	if !matches {
		canonical := NormalizeOpenAICompatRequestedModel(target)
		matches = canonical != "" && (strings.EqualFold(NormalizeOpenAICompatRequestedModel(model), canonical) || strings.EqualFold(NormalizeOpenAICompatRequestedModel(mapped), canonical))
	}
	if !matches && openai.GPT63ModelID(target) == "gpt-6.3-astra" {
		matches = openai.GPT63ModelID(model) == "gpt-6.3-astra" || openai.GPT63ModelID(mapped) == "gpt-6.3-astra"
	}
	if target == "" || !matches {
		return false
	}
	if groups, ok := gate["groups"].(map[string]any); ok && len(groups) > 0 {
		if groupID == nil || groups[strconv.FormatInt(*groupID, 10)] != true {
			return false
		}
	}
	if gate["mode"] == "model" {
		return true
	}
	return gate["mode"] == "persistent" && (strings.EqualFold(effort, "disabled") || strings.EqualFold(effort, "persistent"))
}
