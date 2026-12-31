package service

import (
	"context"
	"errors"
	"time"
)

// WebChatSessionActive never refreshes a session or exposes refresh data.
// Family set membership alone is insufficient after a single-device logout.
func (s *AuthService) WebChatSessionActive(ctx context.Context, id int64, family string) (bool, error) {
	if family == "" || id <= 0 || s.refreshTokenCache == nil {
		return false, nil
	}
	if fast, ok := s.refreshTokenCache.(interface {
		WebChatFamilyState(context.Context, int64, string) (bool, bool, error)
	}); ok {
		for attempt := 0; ; attempt++ {
			active, changing, err := fast.WebChatFamilyState(ctx, id, family)
			if err != nil || active || !changing || attempt >= 3 {
				return active, err
			}
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(15 * time.Millisecond):
			}
		}
	}
	hashes, err := s.refreshTokenCache.GetFamilyTokenHashes(ctx, family)
	if err != nil {
		return false, err
	}
	for _, hash := range hashes {
		record, err := s.refreshTokenCache.GetRefreshToken(ctx, hash)
		if errors.Is(err, ErrRefreshTokenNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if record != nil && record.UserID == id && record.FamilyID == family && record.ExpiresAt.After(time.Now()) {
			return true, nil
		}
	}
	return false, nil
}
