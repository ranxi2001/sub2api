package service

import (
	"context"
	"strings"
)

func (s *OpenAIGatewayService) openAIAccountMatchesRequestGroup(ctx context.Context, account *Account, groupID *int64) bool {
	if primary, restricted := primaryOnlyGroupFromContext(ctx); restricted {
		return (groupID == nil || *groupID == primary) && accountAllowedByAPIKeyGroup(ctx, account)
	}
	return accountAllowedByAPIKeyGroup(ctx, account) && s.openAIAccountMatchesSchedulingGroup(account, groupID)
}

// Restricted keys must verify the previous response owner before any fallback.
func (s *OpenAIGatewayService) checkRestrictedPreviousResponseOwner(ctx context.Context, groupID *int64, responseID string) error {
	responseID = strings.TrimSpace(responseID)
	if responseID == "" || !apiKeyAccountScopeRestricted(ctx) {
		return nil
	}
	store := s.getOpenAIWSStateStore()
	if store == nil {
		return denyOpenAITurn("group_membership_changed")
	}
	id, err := store.GetResponseAccount(ctx, derefGroupID(groupID), responseID)
	if err != nil || id <= 0 {
		return denyOpenAITurn("group_membership_changed")
	}
	account, err := s.getSchedulableAccount(ctx, id)
	if err != nil || !s.openAIAccountMatchesRequestGroup(ctx, account, groupID) {
		return denyOpenAITurn("group_membership_changed")
	}
	return nil
}
