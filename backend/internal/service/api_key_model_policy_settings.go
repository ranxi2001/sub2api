package service

import (
	"context"
	"slices"
	"strings"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// AdminUpdateAPIKeySettingsInput contains only administrator-managed settings.
// Nil means preserve; an empty list, map or effort explicitly clears the setting.
type AdminUpdateAPIKeySettingsInput struct {
	GroupID             *int64
	AllowedAccountIDs   *[]int64
	ModelMapping        *map[string]string
	ReasoningEffort     *string
	ContextTokenLimit   *int
	AllowLongContext    *bool
	ResetRateLimitUsage bool
	ResetDailyQuota     bool
}

// invalidateAdminAPIKeySettingsCaches runs only after the complete update commits.
func (s *adminServiceImpl) invalidateAdminAPIKeySettingsCaches(ctx context.Context, key *APIKey, resetRateLimit bool) {
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, key.Key)
	}
	if resetRateLimit && s.billingCacheService != nil {
		_ = s.billingCacheService.InvalidateAPIKeyRateLimit(ctx, key.ID)
	}
}

// Validate rejects ambiguous aliases before any group or quota mutations occur.
func (in AdminUpdateAPIKeySettingsInput) Validate() error {
	if in.AllowedAccountIDs != nil {
		ids := *in.AllowedAccountIDs
		if len(ids) > 200 {
			return infraerrors.BadRequest("INVALID_API_KEY_ACCOUNT_IDS", "allowed_account_ids supports at most 200 entries")
		}
		seen := make(map[int64]bool, len(ids))
		for _, id := range ids {
			if id <= 0 || seen[id] {
				return infraerrors.BadRequest("INVALID_API_KEY_ACCOUNT_IDS", "allowed_account_ids must contain distinct positive IDs")
			}
			seen[id] = true
		}
	}
	if in.ContextTokenLimit != nil && (*in.ContextTokenLimit < 0 || *in.ContextTokenLimit > 2_147_483_647) {
		return infraerrors.BadRequest("INVALID_API_KEY_CONTEXT_TOKEN_LIMIT", "context_token_limit must be an integer between 0 and 2147483647")
	}
	if in.GroupID != nil && *in.GroupID < 0 {
		return infraerrors.BadRequest("INVALID_GROUP_ID", "group_id must be non-negative")
	}
	if in.ModelMapping != nil {
		if len(*in.ModelMapping) > 100 {
			return infraerrors.BadRequest("INVALID_API_KEY_MODEL_MAPPING", "model_mapping supports at most 100 entries")
		}
		for source, target := range *in.ModelMapping {
			if !validAPIKeyModelID(source) || !validAPIKeyModelID(target) {
				return infraerrors.BadRequest("INVALID_API_KEY_MODEL_MAPPING", "model IDs must contain 1 to 200 bytes without whitespace or control characters")
			}
		}
	}
	if in.ReasoningEffort != nil {
		switch *in.ReasoningEffort {
		case "", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		default:
			return infraerrors.BadRequest("INVALID_API_KEY_REASONING_EFFORT", "reasoning_effort must be empty, none, minimal, low, medium, high, xhigh, max, or ultra")
		}
	}
	return nil
}

// A deleted account stays pinned until explicitly removed: pruning the last
// selected ID would accidentally enable unrestricted scheduling.
func (s *adminServiceImpl) validateNewAPIKeyAccounts(ctx context.Context, existing, selected []int64) error {
	var added []int64
	for _, id := range selected {
		if !slices.Contains(existing, id) {
			added = append(added, id)
		}
	}
	if len(added) == 0 {
		return nil
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, added)
	if err != nil {
		return err
	}
	if len(accounts) != len(added) {
		return infraerrors.BadRequest("INVALID_API_KEY_ACCOUNT_IDS", "one or more selected accounts do not exist")
	}
	return nil
}

func validAPIKeyModelID(model string) bool {
	return len(model) > 0 && len(model) <= 200 && strings.IndexFunc(model, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}
