//go:build unit

package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTeamWorkspaceActions(t *testing.T) {
	team := &Team{Status: TeamStatusActive}
	limit := 10.0
	owner := &TeamMember{UserID: 1, Role: TeamRoleOwner, Status: TeamMemberStatusActive}
	admin := &TeamMember{UserID: 2, Role: TeamRoleAdmin, Status: TeamMemberStatusActive, QuotaLimit: &limit}
	member := &TeamMember{UserID: 3, Role: TeamRoleMember, Status: TeamMemberStatusActive, QuotaLimit: &limit}
	require.Contains(t, workspaceActions(team, owner), "pause")
	require.Contains(t, workspaceActions(team, admin), "deposit")
	require.NotContains(t, workspaceActions(team, admin), "withdraw")
	require.Contains(t, workspaceActions(team, admin), "request_quota")
	require.Contains(t, workspaceActions(team, member), "request_key")
	require.NotContains(t, workspaceActions(team, member), "create_key")
	require.Empty(t, teamMemberActions(team, admin, admin))
	require.Empty(t, teamMemberActions(team, admin, owner))
	require.Empty(t, teamMemberActions(team, owner, owner))
	require.Contains(t, teamMemberActions(team, owner, admin), "edit_role")
	require.NotContains(t, teamMemberActions(team, admin, member), "edit_role")
	require.Empty(t, teamKeyActions(team, member, member.UserID, true))
	require.Equal(t, []string{"delete"}, teamKeyActions(team, admin, member.UserID, false))
	team.AllowMemberKeyCreation = true
	require.Contains(t, teamKeyActions(team, member, member.UserID, true), "rotate")
	require.Empty(t, teamKeyActions(team, member, owner.UserID, true))
	team.Status = TeamStatusDisabled
	require.NotContains(t, workspaceActions(team, owner), "resume")
	require.NotContains(t, workspaceActions(team, owner), "deposit")
	require.Empty(t, teamKeyActions(team, owner, member.UserID, true))
	team.Balance = -1
	team.PausedByOwner = true
	require.Contains(t, workspaceActions(team, owner), "resume")
	require.Contains(t, workspaceActions(team, owner), "deposit")
	require.NotContains(t, workspaceActions(team, admin), "deposit")
}
