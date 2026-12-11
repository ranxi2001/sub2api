package service

import "context"

// The main site's public groups do not implicitly become a subsite's catalog.
func (s *APIKeyService) subsiteGroupsForUser(ctx context.Context, user *User) (map[int64]SubsiteGroup, error) {
	if user == nil || user.SubsiteID == nil {
		return nil, nil
	}
	if s.subsites == nil {
		return nil, ErrServiceUnavailable
	}
	if err := CheckSubsiteUser(ctx, user); err != nil {
		return nil, err
	}
	enabled, err := s.subsites.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrSubsiteUnavailable
	}
	site, err := s.subsites.repo.Get(ctx, *user.SubsiteID)
	if err != nil {
		return nil, err
	}
	if !site.IsActive() {
		return nil, ErrSubsiteUnavailable
	}
	groups, err := s.subsites.repo.Groups(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]SubsiteGroup, len(groups))
	for _, group := range groups {
		if group.Enabled {
			out[group.GroupID] = group
		}
	}
	return out, nil
}
