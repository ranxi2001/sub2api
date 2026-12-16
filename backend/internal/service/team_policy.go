package service

import "slices"

const (
	TeamQuotaLifetime = "lifetime"
	TeamQuotaMonthly  = "monthly"
)

func validTeamQuotaPeriod(p string) bool {
	return p == TeamQuotaLifetime || p == TeamQuotaMonthly
}

func validTeamGroups(ids []int64) bool {
	if len(ids) > 100 {
		return false
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// An empty allow-list inherits site eligibility. It never grants access to
// groups the user could not otherwise use. Check every binding of a multi-key.
func TeamGroupsAllowed(allowed, bound []int64) bool {
	if len(allowed) == 0 {
		return true
	}
	if len(bound) == 0 {
		return false
	}
	for _, id := range bound {
		if !slices.Contains(allowed, id) {
			return false
		}
	}
	return true
}
