package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
)

// A Gateway view's synthesized transport flag is not administrator opt-in.
func (a *Account) IsAnthropicPayloadPassthroughEnabled() bool {
	if !a.IsAnthropicAPIKeyPassthroughEnabled() {
		return false
	}
	if a.gatewayProtocolSource != nil {
		enabled, _ := a.gatewayProtocolSource.Extra["anthropic_passthrough"].(bool)
		return enabled
	}
	return true
}

// ResolveAnthropicMessagesPassthrough checks the authorized routing view only
// for explicitly opted-in Gateway sources. Unflagged gateways retain their
// existing model mapping, warmup and final protocol-admission behavior.
func (s *GatewayService) ResolveAnthropicMessagesPassthrough(ctx context.Context, account *Account, model string) (bool, error) {
	if account == nil {
		return false, nil
	}
	if !account.gatewayProtocolsPending() {
		return account.IsAnthropicPayloadPassthroughEnabled(), nil
	}
	enabled, _ := account.Extra["anthropic_passthrough"].(bool)
	if !enabled {
		return false, nil
	}
	view, err := s.gatewayProtocolAccount(ctx, account, "anthropic", model)
	if err != nil {
		return false, err
	}
	return view.IsAnthropicPayloadPassthroughEnabled(), nil
}

// MessagesAdmissionWithoutPings is deliberately conservative. Only an entirely
// opted-in candidate set can suppress preselection pings. Mixed/unknown sets
// retain the legacy live timing. Final selection/admission still runs normally.
func (s *GatewayService) MessagesAdmissionWithoutPings(ctx context.Context, groupID *int64, model string) bool {
	group, _ := ctx.Value(ctxkey.Group).(*Group)
	if s == nil || (s.schedulerSnapshot == nil && s.accountRepo == nil) || group == nil || groupID == nil || group.ID != *groupID {
		return false
	}
	platform := group.Platform
	if resolved, ok := ResolvedTargetPlatformFromContext(ctx); ok {
		platform = resolved
	}
	forced, _ := ctx.Value(ctxkey.ForcePlatform).(string)
	if forced != "" {
		platform = forced
	}
	if platform != PlatformAnthropic {
		return false
	}
	// Normal listing deliberately ignores Gateway candidate-read failures. That
	// behavior is unsuitable as proof that no compatibility account can be picked.
	reader, _ := s.accountRepo.(GatewayRequestCandidateReader)
	if s.schedulerSnapshot != nil && s.schedulerSnapshot.localSnapshotReader != nil {
		reader, _ = s.schedulerSnapshot.localSnapshotReader.(GatewayRequestCandidateReader)
	}
	if reader != nil {
		candidates, liveGroup, err := reader.ListGatewayRequestCandidates(ctx, *groupID, platform)
		if err != nil || liveGroup == nil || !liveGroup.IsActive() {
			return false
		}
		for i := range candidates {
			enabled, err := s.ResolveAnthropicMessagesPassthrough(ctx, &candidates[i], model)
			if err != nil || !enabled {
				return false
			}
		}
	}
	accounts, _, err := s.listSchedulableAccounts(ctx, groupID, platform, forced != "")
	if err != nil || len(accounts) == 0 {
		return false
	}
	for i := range accounts {
		enabled, err := s.ResolveAnthropicMessagesPassthrough(ctx, &accounts[i], model)
		if err != nil || !enabled {
			return false
		}
	}
	return true
}
