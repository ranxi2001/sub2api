package service

import (
	"context"
	"math"
)

// OpenAIPoolWeightExtraKey sets an account's relative share of new selections
// among healthy, same-priority OpenAI accounts in the default scheduler.
const OpenAIPoolWeightExtraKey = "openai_pool_weight"

// openAIPoolWeightDrawKey scopes deterministic draws to an in-process test request.
// Requests without this private context value keep the production random source.
type openAIPoolWeightDrawKey struct{}

// OpenAIPoolWeight returns a bounded share in [1, 10]. Omitted or invalid weights use one
// share, so accounts can opt in without configuring every peer.
func (a *Account) OpenAIPoolWeight() int {
	weight := parseExtraFloat64(a.Extra[OpenAIPoolWeightExtraKey])
	if math.IsNaN(weight) || math.IsInf(weight, 0) || weight < 1 || math.Trunc(weight) != weight {
		return 1
	}
	return int(min(weight, 10))
}

// preferWeightedOpenAIAccount moves one eligible peer to the front. The rest of
// the existing order remains available for slot races and failed admission.
func preferWeightedOpenAIAccount(ctx context.Context, candidates []accountWithLoad, penalties map[int64]float64, draw func(int) int) {
	if len(candidates) < 2 {
		return
	}
	weight := func(candidate accountWithLoad) int {
		account := candidate.account
		if account.Platform != PlatformOpenAI || account.Priority != candidates[0].account.Priority ||
			penalties[account.ID] > 0 || openAIRPMEffectiveLoad(ctx, account, candidate.loadInfo.LoadRate) >= 80 {
			return 0
		}
		return account.OpenAIPoolWeight()
	}
	peers, total := 0, 0
	for _, candidate := range candidates {
		if shares := weight(candidate); shares > 0 {
			peers++
			total += shares
		}
	}
	if peers < 2 || total == peers {
		return
	}
	pick := draw(total)
	for i, candidate := range candidates {
		pick -= weight(candidate)
		if pick < 0 {
			// The promotion cannot disturb priority, health, or load order among peers tried after it.
			copy(candidates[1:i+1], candidates[:i])
			candidates[0] = candidate
			return
		}
	}
}
