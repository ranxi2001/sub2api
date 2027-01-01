package service

import (
	"context"
	"math"
	"sort"
	"time"
)

// UpstreamCostDecision records the inputs used at selection time. The unit distinguishes
// absolute procurement estimates from legacy price multipliers.
type UpstreamCostDecision struct {
	CostUnit              string   `json:"cost_unit,omitempty"`
	UpstreamProtocol      string   `json:"upstream_protocol"`
	EstimatedInputTokens  int      `json:"estimated_input_tokens,omitempty"`
	EstimatedOutputTokens int      `json:"estimated_output_tokens,omitempty"`
	AccountID             int64    `json:"account_id"`
	Reason                string   `json:"reason"`
	Model                 string   `json:"model"`
	Endpoint              string   `json:"endpoint"`
	Effort                string   `json:"effort"`
	Cost                  *float64 `json:"cost,omitempty"`
	CostSource            string   `json:"cost_source"`
	Samples               int64    `json:"samples"`
	Successes             int64    `json:"successes"`
	Failures              int64    `json:"failures"`
	MeanTTFTMs            *float64 `json:"mean_ttft_ms,omitempty"`
	TTFTSamples           int64    `json:"ttft_samples"`
	MeanTPS               *float64 `json:"mean_tps,omitempty"`
	TPSSamples            int64    `json:"tps_samples"`
	QualityReady          bool     `json:"quality_ready"`
	Degraded              bool     `json:"degraded"`
}

func upstreamModelCost(a *Account, model string, now time.Time) (float64, string, bool) {
	if a == nil {
		return 0, "unknown", false
	}
	mapped := a.GetMappedModel(model)
	if costs, ok := a.Extra["upstream_model_costs"].(map[string]any); ok {
		if v, ok := resolveAccountExtraNumber(costs, mapped); ok && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v, "model_override", true
		}
	}
	if costs, ok := a.Extra["upstream_model_costs"].(map[string]float64); ok {
		if v, ok := costs[mapped]; ok && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v, "model_override", true
		}
	}
	if quote, optIn := a.Extra["upstream_pool_quote"].(map[string]any); optIn {
		rate, valid := resolveAccountExtraNumber(quote, "rate")
		at, dated := resolveAccountExtraNumber(quote, "at")
		source, _ := quote["source"].(string)
		if valid && dated && rate > 0 && rate <= 1e6 && source != "" {
			age := now.Sub(time.Unix(int64(at), 0))
			if age >= 0 && age <= time.Duration(poolSchedulingFor(a).QuoteTTLMinutes)*time.Minute {
				return rate, source, true
			}
		}
		return 0, "unknown", false
	}
	if v, ok := openAIFreshUpstreamBillingRate(a, now); ok && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
		return v, "fresh_billing_rate", true
	}
	return 0, "unknown", false
}

func upstreamCostEvidence(stats *openAIAccountRuntimeStats, ctx context.Context, a *Account, group *int64, model, endpoint string, now time.Time) UpstreamCostDecision {
	out := UpstreamCostDecision{AccountID: a.ID, Model: a.GetMappedModel(model), Endpoint: endpoint, CostSource: "unknown"}
	out.Effort, _ = ctx.Value(upstreamEffectiveEffortKey{}).(string)
	settings := poolSchedulingFor(a)
	poolRouteCost(ctx, a, model, now, settings, &out)
	if stats == nil {
		return out
	}
	key := priorityAttemptKey{poolProtocol: upstreamRouteSampleProtocol(a, model), accountID: a.ID, model: out.Model, endpoint: endpoint, effort: out.Effort}
	if group != nil {
		key.groupID, key.hasGroup = *group, true
	}
	e := stats.upstreamAttempts.snapshot(key, now, settings.WindowMinutes, settings.MinSamples)
	out.Samples, out.Successes, out.Failures = e.Successes+e.Failures, e.Successes, e.Failures
	out.TTFTSamples = e.LatencySamples
	out.TPSSamples = e.TPSSamples
	if e.TPSSamples > 0 {
		mean := e.TPSTotal / float64(e.TPSSamples)
		out.MeanTPS = &mean
	}
	if e.LatencySamples > 0 {
		mean := e.LatencyTotalMS / float64(e.LatencySamples)
		out.MeanTTFTMs = &mean
	}
	enough := out.Samples >= int64(settings.MinSamples)
	hasLatency := out.TTFTSamples >= int64(settings.MinSamples) && out.MeanTTFTMs != nil
	out.Degraded = enough && (float64(out.Successes)*100 < float64(out.Samples)*settings.MinSuccessPercent ||
		settings.MaxTTFTMs > 0 && hasLatency && *out.MeanTTFTMs > float64(settings.MaxTTFTMs))
	out.QualityReady = enough && !out.Degraded && (settings.MaxTTFTMs == 0 || hasLatency)
	return out
}

// Candidate traces preserve unknown evidence rather than treating it as free.
type upstreamCostTraceKey struct{}
type upstreamCostTrace struct {
	Applied    bool                   `json:"applied"`
	Candidates []UpstreamCostDecision `json:"candidates"`
}

func upstreamCostOrder(stats *openAIAccountRuntimeStats, ctx context.Context, accounts []*Account, group *int64, model, endpoint string, now time.Time) map[int64]UpstreamCostDecision {
	if len(accounts) < 2 || endpoint == "" {
		return nil
	}
	configured := false
	for _, a := range accounts {
		if IsUpstreamPoolAccount(a) && a.Extra["upstream_cost_first"] == true {
			configured = true
			break
		}
	}
	if !configured {
		return nil
	}
	result := make(map[int64]UpstreamCostDecision, len(accounts))
	qualified, degraded := map[poolCostKey]int{}, map[poolCostKey]int{}
	trace := &upstreamCostTrace{}
	for _, a := range accounts {
		if a == nil {
			continue
		}
		enabled := parseExtraInt(a.Extra["upstream_pool_id"]) > 0 && a.Extra["upstream_cost_first"] == true
		evidence := upstreamCostEvidence(stats, ctx, a, group, model, endpoint, now)
		switch {
		case !enabled:
			evidence.Reason = "not_enabled"
		case evidence.Degraded:
			evidence.Reason = "quality_degraded"
			degraded[evidence.comparisonKey()]++
		case !evidence.QualityReady:
			evidence.Reason = "quality_insufficient"
		case evidence.Cost == nil:
			evidence.Reason = "price_unknown"
		default:
			evidence.Reason = "qualified"
			qualified[evidence.comparisonKey()]++
		}
		result[a.ID] = evidence
		trace.Candidates = append(trace.Candidates, evidence)
	}
	for mapped, n := range qualified {
		if n >= 2 || n == 1 && degraded[mapped] > 0 {
			trace.Applied = true
			break
		}
	}
	if target, ok := ctx.Value(upstreamCostTraceKey{}).(*upstreamCostTrace); ok {
		*target = *trace
	}
	if !trace.Applied {
		return nil
	}
	return result
}

// Reorder only qualified and explicitly degraded slots; unknown and disabled
// candidates keep their positions, allowing normal exploration.
func reorderUpstreamCost[T any](items []T, evidence map[int64]UpstreamCostDecision, id func(T) int64) {
	if len(evidence) < 2 {
		return
	}
	// The same requested alias can resolve to different priced models.
	// Keep the slots of each actual model separate.
	byModel := make(map[poolCostKey][]int)
	for i, item := range items {
		e, ok := evidence[id(item)]
		if ok && (e.Reason == "qualified" || e.Reason == "quality_degraded") {
			byModel[e.comparisonKey()] = append(byModel[e.comparisonKey()], i)
		}
	}
	for _, slots := range byModel {
		if len(slots) < 2 {
			continue
		}
		selected := make([]T, len(slots))
		for i, slot := range slots {
			selected[i] = items[slot]
		}
		sort.SliceStable(selected, func(i, j int) bool {
			a, b := evidence[id(selected[i])], evidence[id(selected[j])]
			if a.Reason != b.Reason {
				return a.Reason == "qualified"
			}
			return a.Reason == "qualified" && *a.Cost < *b.Cost
		})
		for i, slot := range slots {
			items[slot] = selected[i]
		}
	}
}

func sortUpstreamCostCandidates(order []openAIAccountCandidateScore, evidence map[int64]UpstreamCostDecision) {
	reorderUpstreamCost(order, evidence, func(c openAIAccountCandidateScore) int64 { return c.account.ID })
}

// Replace account-wide performance with the exact model/endpoint/mode window.
// Completion rate is not an answer-quality score, so quality remains unknown.
func upstreamScopedPrioritySignal(stats *openAIAccountRuntimeStats, req OpenAIAccountScheduleRequest, account *Account, signal PrioritySchedulingSignal, now time.Time) PrioritySchedulingSignal {
	if account == nil || parseExtraInt(account.Extra["upstream_pool_id"]) <= 0 {
		return signal
	}
	ctx := context.WithValue(context.Background(), upstreamEffectiveEffortKey{}, req.UpstreamEffort)
	e := upstreamCostEvidence(stats, ctx, account, req.GroupID, req.RequestedModel, req.InboundEndpoint, now)
	signal.Performance = &AccountPerformance{AccountID: account.ID, AvgTTFTMs: e.MeanTTFTMs, TTFTSamples: int(e.TTFTSamples), AvgTPS: e.MeanTPS, TPSSamples: int(e.TPSSamples), WindowStart: now.Add(-time.Duration(poolSchedulingFor(account).WindowMinutes) * time.Minute), WindowEnd: now}
	signal.LatestBadLatencyAt, signal.LatestLatencyAt, signal.LatestQualityPassed = nil, nil, nil
	// Existing usage economics can span modes; do not import them into this scope.
	signal.Revenue, signal.BaseCost, signal.ProfitSamples = 0, 0, 0
	return signal
}

// UpstreamCapabilityBlockedForBody checks the actual per-attempt body after
// local and account-specific policy, without retaining request contents.
func UpstreamCapabilityBlockedForBody(a *Account, groupID *int64, model, endpoint string, body []byte) bool {
	if a == nil {
		return false
	}
	// Only a configured hold can block an attempt here. Keep the original
	// per-attempt evaluation for every present value, including malformed ones.
	if _, present := a.Extra["upstream_capability_hold"]; !present {
		return false
	}
	ctx := WithUpstreamEffectiveEffort(context.Background(), body)
	return upstreamSchedulingCapabilityBlocked(ctx, a, groupID, model, endpoint)
}

// ObserveUpstreamWSTurn records only completed native WS turns. HTTP-bridge
// turns are already captured by the passive HTTP observer.
func (s *OpenAIGatewayService) ObserveUpstreamWSTurn(account *Account, groupID *int64, result *OpenAIForwardResult, turnErr error, effort string) {
	if s == nil || account == nil || parseExtraInt(account.Extra["upstream_pool_id"]) <= 0 || result == nil || turnErr != nil || result.ClientDisconnect || result.UpstreamProtocol != "ws" || (result.UpstreamTerminalEvent != "response.completed" && result.UpstreamTerminalEvent != "response.done") {
		return
	}
	model := result.UpstreamModel
	if model == "" {
		model = account.GetMappedModel(result.Model)
	}

	key := priorityAttemptKey{poolProtocol: upstreamRouteSampleProtocol(account, model), accountID: account.ID, model: model, endpoint: "/v1/responses", effort: effort}
	if groupID != nil {
		key.groupID, key.hasGroup = *groupID, true
	}
	s.initOpenAIAccountScheduler()
	if result.FirstTokenMs != nil && *result.FirstTokenMs >= 0 {
		latency := float64(*result.FirstTokenMs)
		seconds := result.Duration.Seconds() - latency/1000
		tps := 0.0
		if seconds > 0 && result.Usage.OutputTokens > 0 {
			tps = float64(result.Usage.OutputTokens) / seconds
		}
		s.openaiAccountStats.upstreamAttempts.report(key, true, time.Now(), latency, tps)
	} else {
		s.openaiAccountStats.upstreamAttempts.report(key, true, time.Now())
	}
}

func IsUpstreamPoolAccount(account *Account) bool {
	return account != nil && parseExtraInt(account.Extra["upstream_pool_id"]) > 0
}
