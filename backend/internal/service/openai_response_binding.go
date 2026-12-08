package service

import (
	"context"
	"strings"
)

func (s *OpenAIGatewayService) HasPreviousResponseBinding(ctx context.Context, groupID *int64, previousResponseID string) bool {
	responseID := strings.TrimSpace(previousResponseID)
	if s == nil || responseID == "" {
		return false
	}
	store := s.getOpenAIWSStateStore()
	if store == nil {
		return false
	}
	accountID, err := store.GetResponseAccount(ctx, derefGroupID(groupID), responseID)
	return err == nil && accountID > 0
}
