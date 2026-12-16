//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceAccessAndSingleClaim(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: "owner@access.invalid", PasswordHash: "hash"})
	admin := mustCreateUser(t, client, &service.User{Email: "admin@access.invalid", PasswordHash: "hash"})
	member := mustCreateUser(t, client, &service.User{Email: "peer@access.invalid", PasswordHash: "hash"})
	other := mustCreateUser(t, client, &service.User{Email: "other@access.invalid", PasswordHash: "hash"})
	group := mustCreateGroup(t, client, &service.Group{Name: "Team group"})
	teams := service.NewTeamService(NewTeamRepository(db), nil, nil, nil)
	keys := service.NewAPIKeyService(NewAPIKeyRepository(client, db), NewUserRepository(client, db), NewGroupRepository(client, db), nil, nil, nil, &config.Config{})
	keys.SetCollaboration(teams, nil)
	disabled := false
	team, err := teams.CreateTeam(ctx, owner.ID, service.CreateTeamRequest{Name: "Scoped", AllowMemberKeyCreation: &disabled})
	require.NoError(t, err)
	second, err := teams.CreateTeam(ctx, owner.ID, service.CreateTeamRequest{Name: "Different"})
	require.NoError(t, err)
	join := func(u *service.User, role string) {
		q, err := teams.CreateInvitation(ctx, team.ID, owner.ID, service.CreateTeamInvitationRequest{
			InviteType: "direct", Role: role, InviteeEmail: u.Email, QuotaLimit: 10, QuotaPeriod: "monthly", AllowedGroupIDs: []int64{group.ID},
		})
		require.NoError(t, err)
		_, err = teams.AcceptInvitationByToken(ctx, q.Token, u.ID)
		require.NoError(t, err)
	}
	join(admin, "admin")
	join(member, "member")
	join(other, "member")
	quota := service.TeamAccessInput{Kind: "quota", Reason: "longer runs", RequestedQuota: 25}
	ref, err := teams.CreateAccess(ctx, team.ID, member.ID, quota)
	require.NoError(t, err)
	_, err = teams.CreateAccess(ctx, team.ID, member.ID, quota)
	require.ErrorIs(t, err, service.ErrTeamAccessConflict)
	adminRef, err := teams.CreateAccess(ctx, team.ID, admin.ID, quota)
	require.NoError(t, err)
	require.ErrorIs(t, teams.DecideAccess(ctx, team.ID, admin.ID, adminRef, "approve", ""), service.ErrTeamForbidden)
	require.ErrorIs(t, teams.DecideAccess(ctx, team.ID, member.ID, ref, "approve", ""), service.ErrTeamForbidden)
	require.Error(t, teams.DecideAccess(ctx, second.ID, owner.ID, ref, "approve", ""))
	list := func(id int64) *service.TeamAccessPage {
		page, err := teams.ListAccess(ctx, team.ID, id, pagination.DefaultPagination())
		require.NoError(t, err)
		return page
	}
	require.Zero(t, list(other.ID).Total)
	require.EqualValues(t, 2, list(owner.ID).PendingReview)
	require.EqualValues(t, 1, list(admin.ID).PendingReview)
	require.EqualValues(t, 1, list(admin.ID).MyPending)
	require.NoError(t, teams.DecideAccess(ctx, team.ID, admin.ID, ref, "approve", "approved"))
	require.Error(t, teams.DecideAccess(ctx, team.ID, owner.ID, ref, "approve", ""))
	view, err := teams.GetTeamDetail(ctx, team.ID, member.ID)
	require.NoError(t, err)
	require.Equal(t, 25.0, view.MyQuotaLimit)
	require.Equal(t, "monthly", view.MyQuotaPeriod)
	require.Error(t, teams.DecideAccess(ctx, team.ID, owner.ID, adminRef, "reject", ""))
	require.NoError(t, teams.DecideAccess(ctx, team.ID, owner.ID, adminRef, "reject", "hold"))
	require.Equal(t, "hold", list(admin.ID).Items[0].ReviewNote)
	stale, err := teams.CreateAccess(ctx, team.ID, other.ID, quota)
	require.NoError(t, err)
	revised := 15.0
	_, err = teams.UpdateMember(ctx, team.ID, owner.ID, other.ID, service.UpdateTeamMemberRequest{QuotaLimit: &revised})
	require.NoError(t, err)
	require.Error(t, teams.DecideAccess(ctx, team.ID, owner.ID, stale, "approve", ""))
	require.Equal(t, "cancelled", list(other.ID).Items[0].Status)
	_, err = keys.CreateTeamKey(ctx, team.ID, member.ID, service.CreateAPIKeyRequest{Name: "direct", GroupID: &group.ID})
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	create := func(who int64) int64 {
		id, err := teams.CreateAccess(ctx, team.ID, who, service.TeamAccessInput{Kind: "key", GroupID: &group.ID, KeyName: "build", Reason: "ci"})
		require.NoError(t, err)
		return id
	}
	expired := create(member.ID)
	_, err = db.Exec("UPDATE team_access_requests SET expires_at=now()-interval '1 second' WHERE id=$1", expired)
	require.NoError(t, err)
	require.Error(t, teams.DecideAccess(ctx, team.ID, admin.ID, expired, "approve", ""))
	require.Equal(t, "expired", list(member.ID).Items[0].Status)
	cancel := create(member.ID)
	require.NoError(t, teams.DecideAccess(ctx, team.ID, member.ID, cancel, "cancel", ""))
	grant := create(member.ID)
	require.NoError(t, teams.DecideAccess(ctx, team.ID, admin.ID, grant, "approve", ""))
	require.EqualValues(t, 1, list(member.ID).ReadyToClaim)
	_, err = keys.ClaimTeamKey(ctx, team.ID, admin.ID, grant)
	require.ErrorIs(t, err, service.ErrTeamAccessUnavailable)
	_, err = keys.ClaimTeamKey(ctx, team.ID, other.ID, grant)
	require.ErrorIs(t, err, service.ErrTeamAccessUnavailable)
	// Two independent submissions must leave one key, including when the loser
	// already resolved an approval before the winner's transaction committed.
	type result struct {
		key *service.APIKey
		err error
	}
	begin, results := make(chan struct{}), make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() { <-begin; k, e := keys.ClaimTeamKey(ctx, team.ID, member.ID, grant); results <- result{k, e} }()
	}
	close(begin)
	var success int
	var claimedID int64
	for i := 0; i < 2; i++ {
		out := <-results
		if out.err != nil {
			require.ErrorIs(t, out.err, service.ErrTeamAccessUnavailable)
			continue
		}
		success++
		claimedID = out.key.ID
		require.True(t, strings.HasPrefix(out.key.Key, "tk_"))
		require.Equal(t, member.ID, out.key.UserID)
		require.Equal(t, group.ID, *out.key.GroupID)
	}
	require.Equal(t, 1, success)
	var total int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM api_keys WHERE team_id=$1 AND user_id=$2 AND key LIKE 'tkh_%'", team.ID, member.ID).Scan(&total))
	require.Equal(t, 1, total)
	require.Zero(t, list(member.ID).ReadyToClaim)
	detail, err := teams.GetTeamDetail(ctx, team.ID, member.ID)
	require.NoError(t, err)
	require.Contains(t, detail.AllowedActions, "request_key")
	require.NotContains(t, detail.AllowedActions, "create_key")
	peerKeys, n, err := keys.ListTeamKeys(ctx, team.ID, member.ID, pagination.DefaultPagination(), service.APIKeyListFilters{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Empty(t, peerKeys[0].AllowedActions)
	require.Empty(t, peerKeys[0].Key)
	ownerKeys, _, err := keys.ListTeamKeys(ctx, team.ID, owner.ID, pagination.DefaultPagination(), service.APIKeyListFilters{})
	require.NoError(t, err)
	require.Contains(t, ownerKeys[0].AllowedActions, "rotate")
	roster, err := teams.ListMembers(ctx, team.ID, admin.ID)
	require.NoError(t, err)
	for _, m := range roster {
		if m.Role == service.TeamRoleMember {
			require.Contains(t, m.AllowedActions, "edit")
			require.NotContains(t, m.AllowedActions, "edit_role")
		} else {
			require.Empty(t, m.AllowedActions)
		}
	}
	newName := "renamed"
	_, err = keys.UpdateTeamKey(ctx, team.ID, owner.ID, claimedID, service.UpdateAPIKeyRequest{Name: &newName})
	require.NoError(t, err)
	rotated, err := keys.RotateTeamKey(ctx, team.ID, owner.ID, claimedID)
	require.NoError(t, err)
	require.NotEmpty(t, rotated.Key)
	require.NoError(t, keys.DeleteTeamKey(ctx, team.ID, owner.ID, claimedID))
	_, _, err = teams.ListActivity(ctx, team.ID, member.ID, pagination.DefaultPagination())
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	_, err = teams.Attention(ctx, team.ID, member.ID)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	inbox, err := teams.Attention(ctx, team.ID, admin.ID)
	require.NoError(t, err)
	require.Zero(t, inbox.PendingInvitations)
	events, eventCount, err := teams.ListActivity(ctx, team.ID, admin.ID, pagination.PaginationParams{Page: 1, PageSize: 100})
	require.NoError(t, err)
	require.Len(t, events, int(eventCount))
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Action]++
		switch event.Action {
		case "key_updated", "key_rotated", "key_deleted", "key_claimed":
			require.NotNil(t, event.TargetID)
			require.Equal(t, member.ID, *event.TargetID)
			require.NotNil(t, event.ObjectID)
			require.Equal(t, claimedID, *event.ObjectID)
			if event.Action == "key_claimed" {
				require.Equal(t, member.ID, event.ActorID)
			} else {
				require.Equal(t, owner.ID, event.ActorID)
			}
		}
	}
	for _, action := range []string{"key_claimed", "key_updated", "key_rotated", "key_deleted", "team_created"} {
		require.Equal(t, 1, counts[action], action)
	}
	require.Positive(t, counts["request_approved"])
	raw, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(raw), rotated.Key)
	require.NotContains(t, string(raw), "tkh_")
	require.NotContains(t, string(raw), "@access.invalid")
	drop := create(other.ID)
	require.NoError(t, teams.DecideAccess(ctx, team.ID, owner.ID, drop, "approve", ""))
	require.NoError(t, teams.LeaveTeam(ctx, team.ID, other.ID))
	join(other, "member")
	require.Zero(t, list(other.ID).Total)
	_, err = keys.ClaimTeamKey(ctx, team.ID, other.ID, drop)
	require.ErrorIs(t, err, service.ErrTeamAccessUnavailable)
}
