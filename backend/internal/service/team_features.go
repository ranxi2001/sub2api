package service

import (
	"context"
	"errors"
)

const SettingKeyTeamsEnabled = "teams_enabled"

func (s *SettingService) collaborationEnabled(ctx context.Context, key string) (bool, error) {
	if s == nil || s.settingRepo == nil {
		return false, ErrServiceUnavailable
	}
	value, err := s.settingRepo.GetValue(ctx, key)
	if errors.Is(err, ErrSettingNotFound) {
		return false, nil
	}
	if err != nil {
		return false, ErrServiceUnavailable.WithCause(err)
	}
	return value == "true", nil
}
func (s *SettingService) IsTeamsEnabled(ctx context.Context) (bool, error) {
	return s.collaborationEnabled(ctx, "teams_enabled")
}
func (s *SettingService) IsSubsitesEnabled(ctx context.Context) (bool, error) {
	return s.collaborationEnabled(ctx, "subsites_enabled")
}
