package service

import "context"

// The main site's public groups do not implicitly become a subsite's catalog.
func (s *APIKeyService) subsiteGroupsForUser(ctx context.Context, user *User) (*Subsite, map[int64]SubsiteGroup, error) {
	if user == nil || user.SubsiteID == nil {
		return nil, nil, nil
	}
	if s.subsites == nil {
		return nil, nil, ErrServiceUnavailable
	}
	if err := CheckSubsiteUser(ctx, user); err != nil {
		return nil, nil, err
	}
	enabled, err := s.subsites.Enabled(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, nil, ErrSubsiteUnavailable
	}
	site, err := s.subsites.repo.Get(ctx, *user.SubsiteID)
	if err != nil {
		return nil, nil, err
	}
	if !site.IsActive() {
		return nil, nil, ErrSubsiteUnavailable
	}
	groups, err := s.subsites.repo.Groups(ctx, site.ID)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[int64]SubsiteGroup, len(groups))
	for _, group := range groups {
		if group.canSell() {
			out[group.GroupID] = group
		}
	}
	return site, out, nil
}
