package service

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestUpstreamCostOrderRequiresComparableQuality(t *testing.T) {
	now := time.Now()
	stats := newOpenAIAccountRuntimeStats()
	group := int64(7)
	a := &Account{ID: 1, Extra: map[string]any{"upstream_pool_id": 1, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"astra": 0.4}}}
	b := &Account{ID: 2, Extra: map[string]any{"upstream_pool_id": 1, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"astra": 0.2}}}
	accounts := []*Account{a, b}
	ctx := WithUpstreamEffectiveEffort(context.Background(), []byte(`{"reasoning":{"effort":"disabled"}}`))
	trace := &upstreamCostTrace{}
	ctx = context.WithValue(ctx, upstreamCostTraceKey{}, trace)
	record := func(model, effort string, acct int64, success bool) {
		stats.upstreamAttempts.report(priorityAttemptKey{accountID: acct, model: model, endpoint: "/v1/responses", effort: effort, groupID: group, hasGroup: true}, success, now, 1000, 20)
	}
	// Samples from another model or mode must not affect this decision.
	for i := 0; i < 5; i++ {
		record("luna", "persistent", 1, true)
		record("astra", "high", 2, true)
	}
	if order := upstreamCostOrder(stats, ctx, accounts, &group, "astra", "/v1/responses", now); order != nil {
		t.Fatal("cross-scope samples were used")
	}
	for i := 0; i < 5; i++ {
		record("astra", "persistent", 1, true)
		record("astra", "persistent", 2, true)
	}
	order := upstreamCostOrder(stats, ctx, accounts, &group, "astra", "/v1/responses", now)
	if len(order) != 2 || !trace.Applied || order[1].MeanTPS == nil || *order[1].MeanTPS != 20 {
		t.Fatalf("unexpected evidence: %#v", order)
	}
	candidates := []openAIAccountCandidateScore{{account: a}, {account: b}}
	sortUpstreamCostCandidates(candidates, order)
	if candidates[0].account.ID != 2 {
		t.Fatal("cheaper qualified account was not first")
	}
	delete(b.Extra, "upstream_model_costs")
	if upstreamCostOrder(stats, ctx, accounts, &group, "astra", "/v1/responses", now) != nil {
		t.Fatal("unknown cost was treated as comparable")
	}
	if trace.Applied || trace.Candidates[1].Reason != "price_unknown" {
		t.Fatalf("missing reason: %#v", trace)
	}
}

func TestUpstreamCostOrderRejectsBadAndStaleSamples(t *testing.T) {
	now := time.Now()
	stats := newOpenAIAccountRuntimeStats()
	accounts := []*Account{{ID: 1, Extra: map[string]any{"upstream_pool_id": 1, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"m": 0.1}}}, {ID: 2, Extra: map[string]any{"upstream_pool_id": 1, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"m": 0.2}}}}
	ctx := context.Background()
	for _, a := range accounts {
		for i := 0; i < 5; i++ {
			stats.upstreamAttempts.report(priorityAttemptKey{accountID: a.ID, model: "m", endpoint: "/v1/responses"}, true, now.Add(-20*time.Minute), 1000)
		}
	}
	if upstreamCostOrder(stats, ctx, accounts, nil, "m", "/v1/responses", now) != nil {
		t.Fatal("stale samples accepted")
	}
	for _, a := range accounts {
		for i := 0; i < 5; i++ {
			stats.upstreamAttempts.report(priorityAttemptKey{accountID: a.ID, model: "m", endpoint: "/v1/responses"}, a.ID == 1, now, 1000)
		}
	}
	order := upstreamCostOrder(stats, ctx, accounts, nil, "m", "/v1/responses", now)
	if order[2].Reason != "quality_degraded" || order[1].Reason != "qualified" {
		t.Fatalf("incorrect classification: %#v", order)
	}
	accounts[0], accounts[1] = accounts[1], accounts[0]
	reorderUpstreamCost(accounts, order, func(a *Account) int64 { return a.ID })
	if accounts[0].ID != 1 {
		t.Fatal("degraded account placed before healthy account")
	}
}

func TestUpstreamCostReordersOnlyQualifiedAndDegradedSlots(t *testing.T) {
	now := time.Now()
	stats := newOpenAIAccountRuntimeStats()
	makeAccount := func(id int64, price float64) *Account {
		return &Account{ID: id, Extra: map[string]any{"upstream_pool_id": 1, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"m": price}}}
	}
	a, b, c, d := makeAccount(1, .5), makeAccount(2, .2), makeAccount(3, .1), makeAccount(4, .05)
	// d is unmeasured, c has enough samples but failed. It must not prevent
	// the two measured healthy routes from competing on price.
	for i := 0; i < 5; i++ {
		for _, x := range []*Account{a, b, c} {
			stats.upstreamAttempts.report(priorityAttemptKey{accountID: x.ID, model: "m", endpoint: "/v1/responses"}, x.ID != 3, now, 1000)
		}
	}
	accounts := []*Account{c, d, a, b}
	evidence := upstreamCostOrder(stats, context.Background(), accounts, nil, "m", "/v1/responses", now)
	reorderUpstreamCost(accounts, evidence, func(a *Account) int64 { return a.ID })
	expected := []int64{2, 4, 1, 3}
	for i, a := range accounts {
		if a.ID != expected[i] {
			t.Fatalf("position %d: got %d want %d", i, a.ID, expected[i])
		}
	}
}

func TestUpstreamPrioritySignalIgnoresOtherModels(t *testing.T) {
	now := time.Now()
	stats := newOpenAIAccountRuntimeStats()
	a := &Account{ID: 1, Extra: map[string]any{"upstream_pool_id": 1}}
	key := priorityAttemptKey{accountID: 1, model: "luna", endpoint: "/v1/responses", effort: "persistent"}
	for i := 0; i < 5; i++ {
		stats.upstreamAttempts.report(key, true, now, 1000, 20)
	}
	other := 10.0
	source := PrioritySchedulingSignal{Performance: &AccountPerformance{AvgTTFTMs: &other, TTFTSamples: 99, AvgTPS: &other, TPSSamples: 99, DegradationPercent: &other, QualitySamples: 99}}
	req := OpenAIAccountScheduleRequest{RequestedModel: "astra", InboundEndpoint: "/v1/responses", UpstreamEffort: "persistent"}
	got := upstreamScopedPrioritySignal(stats, req, a, source, now)
	if got.Performance.TTFTSamples != 0 || got.Performance.TPSSamples != 0 || got.Performance.QualitySamples != 0 {
		t.Fatalf("borrowed cross-model evidence: %#v", got.Performance)
	}
	req.RequestedModel = "luna"
	got = upstreamScopedPrioritySignal(stats, req, a, source, now)
	if got.Performance.TTFTSamples != 5 || got.Performance.TPSSamples != 5 || got.Performance.QualitySamples != 0 {
		t.Fatalf("incorrect scoped evidence: %#v", got.Performance)
	}
}

func TestObserveUpstreamWSTurnScopedAndNoBridgeDoubleCount(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 11, Extra: map[string]any{"upstream_pool_id": 1}}
	group := int64(8)
	latency := 1000
	result := &OpenAIForwardResult{Model: "astra", UpstreamModel: "astra-upstream", UpstreamProtocol: "ws", UpstreamTerminalEvent: "response.completed", FirstTokenMs: &latency, Duration: 3 * time.Second, Usage: OpenAIUsage{OutputTokens: 40}}
	svc.ObserveUpstreamWSTurn(account, &group, result, nil, "persistent")
	key := priorityAttemptKey{accountID: 11, model: "astra-upstream", endpoint: "/v1/responses", effort: "persistent", groupID: group, hasGroup: true}
	evidence := svc.openaiAccountStats.upstreamAttempts.snapshot(key, time.Now(), 10, 5)
	if evidence.Successes != 1 || evidence.TPSSamples != 1 || evidence.TPSTotal != 20 {
		t.Fatalf("unexpected WS evidence: %#v", evidence)
	}
	result.UpstreamProtocol = "http"
	svc.ObserveUpstreamWSTurn(account, &group, result, nil, "persistent")
	if got := svc.openaiAccountStats.upstreamAttempts.snapshot(key, time.Now(), 10, 5).Successes; got != 1 {
		t.Fatalf("bridge was counted twice: %d", got)
	}
	key.effort = "high"
	if got := svc.openaiAccountStats.upstreamAttempts.snapshot(key, time.Now(), 10, 5).Successes; got != 0 {
		t.Fatalf("mode leaked: %d", got)
	}
}

func TestUpstreamAttemptBodyReportsOnlyToItsScope(t *testing.T) {
	stats := newOpenAIAccountRuntimeStats()
	public := priorityAttemptKey{accountID: 1, model: "public", endpoint: "/v1/responses"}
	upstream := priorityAttemptKey{accountID: 1, model: "astra", endpoint: "/v1/responses", effort: "persistent"}
	body := newPriorityAttemptBody(io.NopCloser(strings.NewReader(`{"status":"completed","output":[]}`)), stats, public, context.Background(), 200, false)
	body.upstreamKey, body.trackUpstream = upstream, true
	if _, err := io.ReadAll(body); err != nil {
		t.Fatal(err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if stats.upstreamAttempts.snapshot(upstream, now, 10, 5).Successes != 1 {
		t.Fatal("missing upstream sample")
	}
	upstream.model = "luna"
	if stats.upstreamAttempts.snapshot(upstream, now, 10, 5).Successes != 0 {
		t.Fatal("model evidence leaked")
	}
}

func TestUpstreamCostKeepsDifferentAliasTargetsSeparate(t *testing.T) {
	a, b, c := 0.45, 0.01, 0.13
	evidence := map[int64]UpstreamCostDecision{
		1: {Reason: "qualified", Model: "astra", Cost: &a},
		2: {Reason: "qualified", Model: "luna", Cost: &b},
		3: {Reason: "qualified", Model: "astra", Cost: &c},
	}
	order := []int64{1, 2, 3}
	reorderUpstreamCost(order, evidence, func(i int64) int64 { return i })
	if order[0] != 3 || order[1] != 2 || order[2] != 1 {
		t.Fatalf("different target models competed: %v", order)
	}
}
