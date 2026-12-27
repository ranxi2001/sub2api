package service

import (
	"math"

	"github.com/tidwall/gjson"
)

// Keep the last iteration-bearing snapshot separate from the ordinary usage
// merge. In a compaction stream message_start can report the pre-compaction
// prompt, while the final delta reports zero or omits some top-level counters.
// Client-facing adapters must continue to use the ordinary, unaugmented usage.
type anthropicCompactionUsage struct {
	top         UsageTokens
	compactions []UsageTokens
	messages    []UsageTokens // Only when these exactly account for the top-level usage.
}

// observeCompactionUsage replaces a cumulative snapshot, never adding a delta
// to a previous snapshot. A delta without iterations leaves the snapshot alone.
// Return whether this is an authoritative snapshot and whether its counters are valid.
func (u *ClaudeUsage) observeCompactionUsage(node gjson.Result) (snapshot, valid bool) {
	iterations := node.Get("iterations")
	if !iterations.IsArray() {
		return false, true
	}
	prior := u.compaction != nil
	hasCompaction := iterations.Get(`#(type=="compaction")`).Exists()
	if !hasCompaction && !prior {
		return false, true
	}

	top, ok := readAnthropicIterationTokens(node)
	if !ok {
		return true, false
	}
	parsed := &anthropicCompactionUsage{top: top}
	if !hasCompaction {
		// If a newer iteration list supersedes a compaction snapshot, it also
		// supersedes the previous top-level counters (including explicit zeros).
		u.compaction = parsed
		u.compactionTopPending = true
		return true, true
	}
	total := top
	var messageTotal UsageTokens
	valid = true
	allMessages := true
	iterations.ForEach(func(_, entry gjson.Result) bool {
		switch entry.Get("type").String() {
		case "compaction":
			tokens, ok := readAnthropicIterationTokens(entry)
			if !ok || !addAnthropicIterationTokens(&total, tokens) {
				valid = false
				return false
			}
			parsed.compactions = append(parsed.compactions, tokens)
		case "message":
			tokens, ok := readAnthropicIterationTokens(entry)
			if !ok || !addAnthropicIterationTokens(&messageTotal, tokens) {
				allMessages = false
			} else {
				parsed.messages = append(parsed.messages, tokens)
			}
		default:
			allMessages = false
		}
		return true
	})
	if !valid {
		return true, false
	}
	// Official SSE deltas may omit the top-level cache breakdown while the
	// message iterations retain it. Recover only from a matching aggregate,
	// never from message_start (which can describe a different step).
	if allMessages && len(parsed.messages) > 0 {
		parsed.top = restoreAnthropicMessageCacheBreakdown(node, top, messageTotal)
	}
	if !allMessages || messageTotal != parsed.top || len(parsed.messages) < 2 {
		parsed.messages = nil
	}
	u.compaction = parsed
	u.compactionTopPending = true
	return true, true
}

func restoreAnthropicMessageCacheBreakdown(node gjson.Result, top, messages UsageTokens) UsageTokens {
	if top.InputTokens != messages.InputTokens || top.OutputTokens != messages.OutputTokens ||
		top.CacheReadTokens != messages.CacheReadTokens || top.CacheCreationTokens != messages.CacheCreationTokens {
		return top
	}
	a, b := node.Get("cache_creation.ephemeral_5m_input_tokens"), node.Get("cache_creation.ephemeral_1h_input_tokens")
	// An explicit top-level bucket always wins. Only borrow a split when it
	// accounts for all writes and agrees with every explicit bucket.
	if messages.CacheCreation5mTokens+messages.CacheCreation1hTokens != top.CacheCreationTokens ||
		(a.Exists() && a.Type != gjson.Null && top.CacheCreation5mTokens != messages.CacheCreation5mTokens) ||
		(b.Exists() && b.Type != gjson.Null && top.CacheCreation1hTokens != messages.CacheCreation1hTokens) {
		return top
	}
	return messages
}

func readAnthropicIterationTokens(node gjson.Result) (UsageTokens, bool) {
	var tokens UsageTokens
	for _, field := range [...]struct {
		path string
		dst  *int
	}{
		{"input_tokens", &tokens.InputTokens},
		{"output_tokens", &tokens.OutputTokens},
		{"cache_read_input_tokens", &tokens.CacheReadTokens},
		{"cache_creation_input_tokens", &tokens.CacheCreationTokens},
		{"cache_creation.ephemeral_5m_input_tokens", &tokens.CacheCreation5mTokens},
		{"cache_creation.ephemeral_1h_input_tokens", &tokens.CacheCreation1hTokens},
	} {
		value := node.Get(field.path)
		if value.Exists() && value.Type != gjson.Null {
			n, ok := nativeAnthropicCounter(value)
			if !ok {
				return UsageTokens{}, false
			}
			*field.dst = n
		}
	}
	if tokens.CacheCreation5mTokens > math.MaxInt-tokens.CacheCreation1hTokens {
		return UsageTokens{}, false
	}
	details := tokens.CacheCreation5mTokens + tokens.CacheCreation1hTokens
	if aggregate := node.Get("cache_creation_input_tokens"); !aggregate.Exists() || aggregate.Type == gjson.Null {
		tokens.CacheCreationTokens = details
	}
	return tokens, validAnthropicIterationTotals(tokens) && details <= tokens.CacheCreationTokens
}

func validAnthropicIterationTotals(tokens UsageTokens) bool {
	// usage_logs persists these buckets as PostgreSQL INTEGERs, and some
	// downstream queries sum them as INTEGER before casting.
	total := 0
	for _, n := range [...]int{tokens.InputTokens, tokens.OutputTokens, tokens.CacheReadTokens, tokens.CacheCreationTokens} {
		if n < 0 || n > math.MaxInt32-total {
			return false
		}
		total += n
	}
	return true
}

func addAnthropicIterationTokens(total *UsageTokens, step UsageTokens) bool {
	next := *total
	for _, field := range [...]struct {
		dst *int
		n   int
	}{
		{&next.InputTokens, step.InputTokens},
		{&next.OutputTokens, step.OutputTokens},
		{&next.CacheReadTokens, step.CacheReadTokens},
		{&next.CacheCreationTokens, step.CacheCreationTokens},
		{&next.CacheCreation5mTokens, step.CacheCreation5mTokens},
		{&next.CacheCreation1hTokens, step.CacheCreation1hTokens},
	} {
		if field.n < 0 || *field.dst < 0 || field.n > math.MaxInt-*field.dst {
			return false
		}
		*field.dst += field.n
	}
	if !validAnthropicIterationTotals(next) {
		return false
	}
	*total = next
	return true
}

func (u *ClaudeUsage) isCompactionOnly() bool {
	return u.compaction != nil && len(u.compaction.compactions) > 0 && u.compaction.top == (UsageTokens{})
}

func (u *ClaudeUsage) useCompactionBillingTop() {
	if !u.compactionTopPending {
		return
	}
	u.compactionTopPending = false
	u.setBillingTokenBuckets(u.compaction.top)
}

func (u *ClaudeUsage) applyCompactionCacheTTLPolicy(apply func(*ClaudeUsage) bool) bool {
	if u.compaction == nil || len(u.compaction.compactions) == 0 {
		return false
	}
	adjusted := *u.compaction
	adjusted.compactions = append([]UsageTokens(nil), adjusted.compactions...)
	changed := false
	for i, step := range adjusted.compactions {
		var buckets ClaudeUsage
		buckets.setBillingTokenBuckets(step)
		changed = apply(&buckets) || changed
		adjusted.compactions[i] = buckets.billingUsageTokens()
	}
	u.compaction = &adjusted
	return changed
}

func (u *ClaudeUsage) setBillingTokenBuckets(tokens UsageTokens) {
	u.InputTokens = tokens.InputTokens
	u.OutputTokens = tokens.OutputTokens
	u.CacheReadInputTokens = tokens.CacheReadTokens
	u.CacheCreationInputTokens = tokens.CacheCreationTokens
	u.CacheCreation5mTokens = tokens.CacheCreation5mTokens
	u.CacheCreation1hTokens = tokens.CacheCreation1hTokens
}

func (u ClaudeUsage) compactionBillingSteps() []UsageTokens {
	if u.compaction == nil || len(u.compaction.compactions) == 0 {
		return nil
	}
	u.useCompactionBillingTop()
	top := u.billingUsageTokens()
	steps := make([]UsageTokens, 0, max(1, len(u.compaction.messages))+len(u.compaction.compactions))
	// If a billing policy changed the top-level buckets, keep those adjustments
	// together. Do not guess how to allocate them among message iterations.
	if top == u.compaction.top && len(u.compaction.messages) > 0 {
		steps = append(steps, u.compaction.messages...)
	} else {
		steps = append(steps, top)
	}
	return append(steps, u.compaction.compactions...)
}

func (u ClaudeUsage) compactionBillingTotals() UsageTokens {
	u.useCompactionBillingTop()
	total := u.billingUsageTokens()
	if u.compaction != nil {
		for _, step := range u.compaction.compactions {
			// Bounds were checked for the original snapshot. Billing adjustments
			// may move or deduct tokens, but never increase their sum.
			addAnthropicIterationTokens(&total, step)
		}
	}
	return total
}

// Use the existing token price policy per step. Flat per-request cards still
// charge once, using the non-compaction top-level usage for any context tier.
func (s *BillingService) calculateAnthropicStepCosts(req TokenCostRequest, usage ClaudeUsage) (*CostBreakdown, error) {
	steps := usage.compactionBillingSteps()
	if len(steps) == 0 || (req.Resolved != nil && req.Resolved.Mode != "" && req.Resolved.Mode != BillingModeToken) {
		return s.CalculateTokenCostForRequest(req)
	}
	var cost CostBreakdown
	for i, step := range steps {
		req.Tokens = step
		if i == 1 {
			req.Ctx = withPricingFollowUp(req.Ctx)
		}
		part, err := s.CalculateTokenCostForRequest(req)
		if err != nil {
			return nil, err
		}
		cost.BillingMode = part.BillingMode
		cost.InputCost += part.InputCost
		cost.OutputCost += part.OutputCost
		cost.ImageInputCost += part.ImageInputCost
		cost.ImageOutputCost += part.ImageOutputCost
		cost.CacheCreationCost += part.CacheCreationCost
		cost.CacheReadCost += part.CacheReadCost
		cost.TotalCost += part.TotalCost
		cost.ActualCost += part.ActualCost
		cost.addPricingStep(part)
		cost.LongContextBillingApplied = cost.LongContextBillingApplied || part.LongContextBillingApplied
		cost.customerCacheCosts = append(cost.customerCacheCosts, part.customerCacheCosts...)
	}
	return &cost, nil
}
