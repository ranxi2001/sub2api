package service

// Action lists are a snapshot for rendering the workspace. All writes still
// re-check current membership, role and resource state inside the transaction.
func workspaceActions(team *Team, actor *TeamMember) []string {
	actions := []string{}
	if team == nil || actor == nil || actor.Status != TeamMemberStatusActive {
		return actions
	}
	owner := actor.Role == TeamRoleOwner
	manager := owner || actor.Role == TeamRoleAdmin
	if team.IsActive() {
		if manager || team.AllowMemberKeyCreation {
			actions = append(actions, "create_key")
		} else {
			actions = append(actions, "request_key")
		}
		if !owner && actor.QuotaLimit != nil && *actor.QuotaLimit > 0 {
			actions = append(actions, "request_quota")
		}
		if manager {
			actions = append(actions, "invite")
		}
		if owner {
			actions = append(actions, "transfer", "pause")
		}
	} else if owner && team.PausedByOwner {
		actions = append(actions, "resume")
	}
	if manager {
		actions = append(actions, "view_ledger", "view_activity", "update_team")
		if team.IsActive() || (owner && team.Balance < 0) {
			actions = append(actions, "deposit")
		}
	}
	if owner {
		actions = append(actions, "withdraw", "dissolve")
	} else {
		actions = append(actions, "leave")
	}
	return actions
}

func teamMemberActions(team *Team, actor, target *TeamMember) []string {
	if !team.IsActive() || actor.Status != TeamMemberStatusActive || actor.UserID == target.UserID || target.Role == TeamRoleOwner || target.Status == TeamMemberStatusRemoved {
		return []string{}
	}
	if actor.Role == TeamRoleOwner {
		return []string{"edit", "edit_role", "reset_quota", "remove"}
	}
	if actor.Role == TeamRoleAdmin && target.Role == TeamRoleMember {
		return []string{"edit", "reset_quota", "remove"}
	}
	return []string{}
}

type ListedTeamKey struct {
	APIKey
	AllowedActions []string
}

func teamKeyActions(team *Team, actor *TeamMember, holder int64, active bool) []string {
	if !team.IsActive() || actor.Status != TeamMemberStatusActive {
		return []string{}
	}
	if actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin && (actor.UserID != holder || !team.AllowMemberKeyCreation) {
		return []string{}
	}
	if !active {
		return []string{"delete"}
	}
	return []string{"edit", "rotate", "delete"}
}
