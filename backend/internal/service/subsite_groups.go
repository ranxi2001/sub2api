package service

import (
	"context"
	"maps"
	"regexp"
	"strings"
	"unicode"
)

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
	offers, err := s.activeSubsiteGroups(ctx, site.ID)
	return site, offers, err
}

func (s *APIKeyService) activeSubsiteGroups(ctx context.Context, siteID int64) (map[int64]SubsiteGroup, error) {
	groups, err := s.subsites.repo.Groups(ctx, siteID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]SubsiteGroup, len(groups))
	for _, group := range groups {
		if group.canSell() {
			out[group.GroupID] = group
		}
	}
	return out, nil
}

var subsiteNameMultiplier = regexp.MustCompile(`[- ]*[0-9]+(\.[0-9]+)?x`)

// Apply the same alias in every locale, or hide cost markers independently.
// Clone translations before editing names so shared cache entries stay intact.
func (offer SubsiteGroup) displayName(name string, translations GroupI18n) (string, GroupI18n) {
	alias := strings.TrimSpace(offer.DisplayName)
	publicName := func(original string) string {
		if alias != "" {
			return alias
		}
		clean := subsiteNameMultiplier.ReplaceAllString(original, "")
		if clean == original {
			return original
		}
		clean = strings.TrimRightFunc(clean, func(r rune) bool { return r == '-' || unicode.IsSpace(r) })
		for _, r := range clean {
			if !unicode.IsPunct(r) && !unicode.IsSpace(r) {
				return clean
			}
		}
		return original
	}
	local := maps.Clone(translations)
	for locale, text := range local {
		text.Name = publicName(text.Name)
		local[locale] = text
	}
	return publicName(name), local
}

// SubsitePlaza returns nil rates only for a main-site viewer. An empty subsite
// catalog is authoritative, including when the viewer hasn't signed in yet.
func (s *APIKeyService) SubsitePlaza(ctx context.Context, userID int64, groups []PlazaGroup) ([]PlazaGroup, map[int64]float64, error) {
	site, tenant := SubsiteTenantFromContext(ctx)
	if !tenant && (userID == 0 || s == nil || s.subsites == nil) {
		return groups, nil, nil
	}
	if s == nil || s.subsites == nil {
		return nil, nil, ErrSubsiteUnavailable
	}
	var user *User
	var offers map[int64]SubsiteGroup
	var err error
	if userID != 0 {
		user, err = s.userRepo.GetByID(ctx, userID)
		if err != nil {
			return nil, nil, err
		}
		if user == nil || user.SubsiteID == nil {
			if err := CheckSubsiteUser(ctx, user); err != nil {
				return nil, nil, err
			}
			return groups, nil, nil
		}
		site, offers, err = s.subsiteGroupsForUser(ctx, user)
	} else {
		// Resolve already validated the host, site status and feature flag.
		if !site.IsActive() {
			return nil, nil, ErrSubsiteUnavailable
		}
		offers, err = s.activeSubsiteGroups(ctx, site.ID)
	}
	if err != nil {
		return nil, nil, err
	}
	visible := make([]PlazaGroup, 0, len(offers))
	rates := make(map[int64]float64, len(offers))
	reader, _ := s.subsites.repo.(SubsiteUserGroupRateReader)
	for _, group := range groups {
		offer, ok := offers[group.ID]
		if !ok || group.SubscriptionType != SubscriptionTypeStandard {
			continue
		}
		if (user == nil && group.IsExclusive) || (user != nil && !user.CanBindGroup(group.ID, group.IsExclusive)) {
			continue
		}
		group.Name, group.I18n = offer.displayName(group.Name, group.I18n)
		_, group.RateMultiplier, _, err = ResolveSubsiteRates(ctx, site, offer, 0, nil)
		if err != nil {
			return nil, nil, err
		}
		rate := group.RateMultiplier
		if user != nil {
			_, rate, _, err = ResolveSubsiteRates(ctx, site, offer, userID, reader)
			if err != nil {
				return nil, nil, err
			}
		}
		rates[group.ID] = rate
		visible = append(visible, group)
	}
	return visible, rates, nil
}
