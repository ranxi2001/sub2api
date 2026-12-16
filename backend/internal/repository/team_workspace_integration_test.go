//go:build integration

package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func newLegacyTeamDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db := newMigrationCheckDatabase(t)
	// Start with the embedded schema before team policies. Seed real rows so
	// the backfill and the defaults get exercised on upgrade and on restart.
	base := fstest.MapFS{}
	files, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, name := range files {
		if name >= "424" {
			continue
		}
		data, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		base[name] = &fstest.MapFile{Data: data}
	}
	require.NoError(t, applyMigrationsFS(t.Context(), db, base))
	return db
}

func TestTeamWorkspaceUpgradeRejectsSharedAdminInvitation(t *testing.T) {
	ctx := t.Context()
	db := newLegacyTeamDatabase(t)
	var owner, guest, team int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash)
		VALUES ('owner@invites.invalid','fixture') RETURNING id`).Scan(&owner))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash)
		VALUES ('guest@invites.invalid','fixture') RETURNING id`).Scan(&guest))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO teams(name,owner_user_id)
		VALUES ('Legacy invites',$1) RETURNING id`, owner).Scan(&team))
	_, err := db.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,role) VALUES ($1,$2,'owner')`, team, owner)
	require.NoError(t, err)
	link, direct := strings.Repeat("b", 64), strings.Repeat("c", 64)
	_, err = db.ExecContext(ctx, `INSERT INTO team_invitations(team_id,inviter_user_id,invite_type,role,
		token_hash,token_prefix,expires_at,invitee_user_id) VALUES
		($1,$2,'link','admin',$3,'old-link',now()+interval '1 day',NULL),
		($1,$2,'direct','admin',$4,'old-direct',now()+interval '1 day',$5)`, team, owner, link, direct, guest)
	require.NoError(t, err)
	require.NoError(t, ApplyMigrations(ctx, db))

	repo := NewTeamRepository(db)
	for _, viewer := range []int64{0, guest} {
		preview, err := repo.GetInvitationPreviewByTokenHash(ctx, link, viewer)
		require.NoError(t, err)
		require.False(t, preview.Valid, "shared admin invitation for viewer %d", viewer)
		require.Equal(t, "INVITATION_REVOKED", preview.InvalidReason)
	}
	_, err = repo.AcceptInvitationByTokenHashAtomic(ctx, link, guest)
	require.ErrorIs(t, err, service.ErrTeamInvitationInvalid)
	var used, members int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT used_count,
		(SELECT count(*) FROM team_members WHERE team_id=$1 AND user_id=$2)
		FROM team_invitations WHERE token_hash=$3`, team, guest, link).Scan(&used, &members))
	require.Zero(t, used)
	require.Zero(t, members)

	preview, err := repo.GetInvitationPreviewByTokenHash(ctx, direct, guest)
	require.NoError(t, err)
	require.True(t, preview.Valid)
	member, err := repo.AcceptInvitationByTokenHashAtomic(ctx, direct, guest)
	require.NoError(t, err)
	require.Equal(t, service.TeamRoleAdmin, member.Role)
}

func TestTeamWorkspaceUpgradePreservesLegacyData(t *testing.T) {
	ctx := t.Context()
	db := newLegacyTeamDatabase(t)
	var owner, peer, team int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash)
		VALUES ('owner@upgrade.invalid','fixture') RETURNING id`).Scan(&owner))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash)
		VALUES ('member@upgrade.invalid','fixture') RETURNING id`).Scan(&peer))
	_, leaseErr := db.ExecContext(ctx, "INSERT INTO personal_transfer_leases(id,user_id) VALUES('before-deposit-upgrade',$1)", peer)
	require.NoError(t, leaseErr)
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO teams(name,owner_user_id,status,balance,frozen_balance)
		VALUES ('Legacy',$1,'disabled',17.25,3.50) RETURNING id`, owner).Scan(&team))
	_, err := db.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,quota_limit,quota_used)
		VALUES ($1,$2,100,12.50)`, team, peer)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO team_invitations(team_id,inviter_user_id,invite_type,token_hash,
		token_prefix,used_count,status,expires_at,accepted_by,accepted_at)
		VALUES ($1,$2,'link',repeat('a',64),'test',1,'accepted',now()+interval '1 day',$3,now())`, team, owner, peer)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, ApplyMigrations(ctx, db))
		require.NoError(t, CheckMigrations(ctx, db))
		var preserved bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT funding_state='legacy' AND reserved_amount IS NULL
			FROM personal_transfer_leases WHERE id='before-deposit-upgrade' AND user_id=$1`, peer).Scan(&preserved))
		require.True(t, preserved, "unknown liabilities must survive migration and restart")
		require.NoError(t, db.QueryRowContext(ctx, `SELECT t.status='disabled' AND NOT t.paused_by_owner
			AND t.balance=17.25 AND t.frozen_balance=3.50 AND m.quota_limit=100 AND m.quota_used=12.50
			AND m.quota_period='lifetime' AND cardinality(m.allowed_group_ids)=0
			AND i.delivery_status='not_requested' AND i.used_count=1 AND a.accepted_at=i.accepted_at
			FROM teams t JOIN team_members m ON m.team_id=t.id
			JOIN team_invitations i ON i.team_id=t.id
			JOIN team_invitation_acceptances a ON a.invitation_id=i.id AND a.user_id=m.user_id
			WHERE t.id=$1 AND m.user_id=$2`, team, peer).Scan(&preserved))
		require.True(t, preserved)
	}
}

func TestTeamWorkspacePagesAndScopedHistory(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: "owner@example.invalid", Username: "Owner", PasswordHash: "hash"})
	peer := mustCreateUser(t, client, &service.User{Email: "member@example.invalid", Username: "Member", PasswordHash: "hash"})
	group := mustCreateGroup(t, client, &service.Group{Name: "Synthetic group"})
	account := mustCreateAccount(t, client, &service.Account{Name: "Synthetic account"})
	teams := NewTeamRepository(db)
	svc := service.NewTeamService(teams, nil, nil, nil)
	team, err := svc.CreateTeam(ctx, owner.ID, service.CreateTeamRequest{Name: "Test"})
	require.NoError(t, err)
	invite, err := svc.CreateInvitation(ctx, team.ID, owner.ID, service.CreateTeamInvitationRequest{InviteType: service.TeamInviteTypeDirect, InviteeEmail: peer.Email})
	require.NoError(t, err)
	_, err = svc.AcceptInvitationByToken(ctx, invite.Token, peer.ID)
	require.NoError(t, err)
	primary, err := client.APIKey.Create().SetUserID(owner.ID).SetTeamID(team.ID).SetGroupID(group.ID).
		SetKey("tkh_fictional_owner").SetName("Named service").SetIPWhitelist([]string{"192.0.2.1"}).Save(ctx)
	require.NoError(t, err)
	memberKey, err := client.APIKey.Create().SetUserID(peer.ID).SetTeamID(team.ID).SetKey("tkh_fictional_peer").SetName("Peer").Save(ctx)
	require.NoError(t, err)
	personal, err := client.APIKey.Create().SetUserID(peer.ID).SetKey("personal").SetName("Personal").Save(ctx)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO api_keys(user_id,team_id,name,key) SELECT $1,$2,'fixture '||i,'tkh_bulk_'||i FROM generate_series(1,499) AS i", owner.ID, team.ID)
	require.NoError(t, err)
	keys := NewAPIKeyRepository(client, db).(service.TeamKeyReader)
	got, n, err := keys.ListTeamKeyPage(ctx, team.ID, nil, pagination.PaginationParams{Page: 26, PageSize: 20}, service.APIKeyListFilters{})
	require.NoError(t, err)
	require.EqualValues(t, 501, n)
	require.Len(t, got, 1)
	require.Equal(t, primary.ID, got[0].ID)
	require.Equal(t, []string{"192.0.2.1"}, got[0].IPWhitelist)
	require.Empty(t, got[0].Key)
	require.NotNil(t, got[0].Group)
	require.Equal(t, group.Name, got[0].Group.Name)
	require.NotNil(t, got[0].User)
	require.Empty(t, got[0].User.Email)
	got, n, err = keys.ListTeamKeyPage(ctx, team.ID, nil, pagination.DefaultPagination(), service.APIKeyListFilters{GroupID: &group.ID, Search: "nAMed", Status: "active"})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, primary.ID, got[0].ID)
	got, n, err = keys.ListTeamKeyPage(ctx, team.ID, &peer.ID, pagination.DefaultPagination(), service.APIKeyListFilters{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, memberKey.ID, got[0].ID)

	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		key, uid       int64
		request, model string
		at             time.Time
	}{
		{primary.ID, owner.ID, "owner", "client-model", day},
		{memberKey.ID, peer.ID, "peer", "client-model", day.Add(time.Hour)},
		{memberKey.ID, peer.ID, "peer-2", "other", day.Add(2 * time.Hour)},
		{memberKey.ID, peer.ID, "tomorrow", "client-model", day.AddDate(0, 0, 1)},
		{personal.ID, peer.ID, "personal", "client-model", day},
	} {
		_, err = db.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,requested_model,input_tokens,output_tokens,cache_read_tokens,total_cost,actual_cost,created_at)
			VALUES($1,$2,$3,$4,$5,'internal',$6,10,5,4,5,2,$7)`, row.uid, row.key, account.ID, group.ID, row.request, row.model, row.at)
		require.NoError(t, err)
	}
	_, err = db.Exec("UPDATE api_keys SET deleted_at=now() WHERE id=$1", primary.ID)
	require.NoError(t, err)
	f := service.TeamUsageFilter{Start: day, End: day, Model: "CliEnt"}
	p := pagination.PaginationParams{Page: 2, PageSize: 1}
	report, err := svc.TeamUsage(ctx, team.ID, owner.ID, f, p)
	require.NoError(t, err)
	require.EqualValues(t, 2, report.Total)
	require.Equal(t, 10.0, report.Summary.TotalCost)
	require.Equal(t, 4.0, report.Summary.ActualCost)
	require.EqualValues(t, 8, report.Summary.CacheTokens)
	require.Len(t, report.Items, 1)
	require.Equal(t, primary.ID, report.Items[0].APIKeyID)
	require.Equal(t, "client-model", report.Items[0].Model)
	require.Equal(t, group.ID, report.Items[0].GroupID)
	var export bytes.Buffer
	f.GroupID = group.ID
	require.NoError(t, svc.ExportTeamUsage(ctx, team.ID, owner.ID, f, &export))
	records, err := csv.NewReader(&export).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 3)
	require.Equal(t, strconv.FormatInt(memberKey.ID, 10), records[1][4])
	require.Equal(t, strconv.FormatInt(primary.ID, 10), records[2][4])
	require.Equal(t, strconv.FormatInt(group.ID, 10), records[2][6])
	export.Reset()
	require.NoError(t, svc.ExportTeamUsage(ctx, team.ID, peer.ID, f, &export))
	records, err = csv.NewReader(&export).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, strconv.FormatInt(peer.ID, 10), records[1][2])
	export.Reset()
	f.GroupID = group.ID + 100
	require.NoError(t, svc.ExportTeamUsage(ctx, team.ID, owner.ID, f, &export))
	records, err = csv.NewReader(&export).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 1)
	f.GroupID = group.ID
	report, err = svc.TeamUsage(ctx, team.ID, peer.ID, f, pagination.DefaultPagination())
	require.NoError(t, err)
	require.EqualValues(t, 1, report.Total)
	require.Equal(t, peer.ID, report.Items[0].UserID)
	// A previously elevated filter must not survive a demotion, and an old
	// personal filter must not survive a revoked membership.
	reader := teams.(service.TeamUsageReader)
	_, err = reader.ReadTeamUsage(ctx, team.ID, peer.ID, f, p)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	visited := false
	visit := func(service.TeamUsageLog) error { visited = true; return nil }
	require.ErrorIs(t, reader.WalkTeamUsage(ctx, team.ID, peer.ID, f, visit), service.ErrTeamForbidden)
	require.False(t, visited)
	f.UserID = owner.ID
	export.Reset()
	require.ErrorIs(t, svc.ExportTeamUsage(ctx, team.ID, peer.ID, f, &export), service.ErrTeamForbidden)
	require.Empty(t, export.Bytes())
	_, err = svc.TeamUsage(ctx, team.ID, peer.ID, f, p)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	f.KeyID = memberKey.ID
	report, err = svc.TeamUsage(ctx, team.ID, owner.ID, f, p)
	require.NoError(t, err)
	require.Zero(t, report.Total)
	require.Empty(t, report.Items)
	require.NoError(t, svc.LeaveTeam(ctx, team.ID, peer.ID))
	f.UserID = peer.ID
	require.ErrorIs(t, reader.WalkTeamUsage(ctx, team.ID, peer.ID, f, visit), service.ErrTeamForbidden)
	require.False(t, visited)
}

func TestTeamWorkspacePreviewAndPause(t *testing.T) {
	ctx := context.Background()
	db, id, owner, key := teamBillingFixture(t)
	svc := service.NewTeamService(NewTeamRepository(db), nil, nil, nil)
	_, err := svc.WalletPreview(ctx, id, owner+1)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	// Fixture starts with 20 that did not originate from this owner.
	_, err = svc.DepositToTeam(ctx, id, owner, 10, "probe", "=2+2")
	require.NoError(t, err)
	var ledger bytes.Buffer
	require.ErrorIs(t, svc.ExportTeamLedger(ctx, id, owner+1, &ledger), service.ErrTeamForbidden)
	require.Empty(t, ledger.Bytes())
	require.NoError(t, svc.ExportTeamLedger(ctx, id, owner, &ledger))
	records, err := csv.NewReader(&ledger).ReadAll()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(records), 2)
	require.Len(t, records[0], 10)
	require.Equal(t, []string{"10", "30", "probe", "'=2+2"}, records[1][6:])
	require.NotContains(t, records[0], "user_balance_after")
	require.NotContains(t, records[0], "actor_email")
	preview, err := svc.WalletPreview(ctx, id, owner)
	require.NoError(t, err)
	require.Equal(t, 10.0, preview.Withdrawable)
	require.False(t, preview.CanDissolve)
	require.False(t, preview.CanTransfer)
	require.EqualValues(t, 1, preview.KeyCount)
	_, err = db.Exec("UPDATE teams SET balance=7, frozen_balance=2 WHERE id=$1", id)
	require.NoError(t, err)
	preview, err = svc.WalletPreview(ctx, id, owner)
	require.NoError(t, err)
	require.Equal(t, 7.0, preview.Withdrawable)
	require.False(t, preview.CanDissolve)
	_, err = db.Exec("INSERT INTO team_request_leases(id,team_id,user_id,api_key_id) VALUES ('pending',$1,$2,$3)", id, owner, key)
	require.NoError(t, err)
	preview, err = svc.WalletPreview(ctx, id, owner)
	require.NoError(t, err)
	require.True(t, preview.Pending)
	require.Zero(t, preview.Withdrawable)
	_, err = svc.WithdrawFromTeam(ctx, id, owner, 2, "locked", "")
	require.ErrorIs(t, err, service.ErrTeamInflightRequestsActive)
	_, err = db.Exec("DELETE FROM team_request_leases WHERE team_id=$1", id)
	require.NoError(t, err)
	_, err = db.Exec("UPDATE teams SET balance=0,frozen_balance=0 WHERE id=$1", id)
	require.NoError(t, err)
	preview, err = svc.WalletPreview(ctx, id, owner)
	require.NoError(t, err)
	require.True(t, preview.CanDissolve)
	require.True(t, preview.CanTransfer)
	active, paused := service.TeamStatusActive, service.TeamStatusDisabled
	team, err := svc.UpdateTeam(ctx, id, owner, service.UpdateTeamRequest{Status: &paused})
	require.NoError(t, err)
	require.True(t, team.PausedByOwner)
	team, err = svc.UpdateTeam(ctx, id, owner, service.UpdateTeamRequest{Status: &active})
	require.NoError(t, err)
	require.False(t, team.PausedByOwner)
	_, err = db.Exec("UPDATE teams SET status='disabled' WHERE id=$1", id)
	require.NoError(t, err)
	_, err = svc.UpdateTeam(ctx, id, owner, service.UpdateTeamRequest{Status: &active})
	require.ErrorIs(t, err, service.ErrTeamForbidden)
}

func TestTeamWorkspaceInvitationPolicyAndMonthBoundary(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: "owner@policy.invalid", PasswordHash: "hash", Balance: 100})
	peer := mustCreateUser(t, client, &service.User{Email: "peer@policy.invalid", PasswordHash: "hash"})
	other := mustCreateUser(t, client, &service.User{Email: "other@policy.invalid", PasswordHash: "hash"})
	primary := mustCreateGroup(t, client, &service.Group{Name: "Standard"})
	denied := mustCreateGroup(t, client, &service.Group{Name: "Outside"})
	repo := &teamRepository{db: db}
	svc := service.NewTeamService(repo, nil, nil, nil)
	team, err := svc.CreateTeam(ctx, owner.ID, service.CreateTeamRequest{Name: "Policy"})
	require.NoError(t, err)
	_, err = svc.DepositToTeam(ctx, team.ID, owner.ID, 50, "fund", "")
	require.NoError(t, err)
	maxUses := 3
	inv, err := svc.CreateInvitation(ctx, team.ID, owner.ID, service.CreateTeamInvitationRequest{InviteType: service.TeamInviteTypeLink, QuotaLimit: 8, QuotaPeriod: "monthly", AllowedGroupIDs: []int64{primary.ID}, MaxUses: &maxUses})
	require.NoError(t, err)
	preview, err := svc.GetInvitationPreview(ctx, inv.Token, 0)
	require.NoError(t, err)
	require.Zero(t, preview.TeamID)
	require.Nil(t, preview.QuotaLimit)
	require.Empty(t, preview.AllowedGroupIDs)
	preview, err = svc.GetInvitationPreview(ctx, inv.Token, peer.ID)
	require.NoError(t, err)
	require.Equal(t, 8.0, *preview.QuotaLimit)
	require.Equal(t, []int64{primary.ID}, preview.AllowedGroupIDs)
	me, err := svc.AcceptInvitationByToken(ctx, inv.Token, peer.ID)
	require.NoError(t, err)
	require.Equal(t, "monthly", me.QuotaPeriod)
	require.Equal(t, 8.0, *me.QuotaLimit)
	require.Equal(t, []int64{primary.ID}, me.AllowedGroupIDs)
	_, err = svc.AcceptInvitationByToken(ctx, inv.Token, other.ID)
	require.NoError(t, err)
	members, err := svc.ListMembers(ctx, team.ID, peer.ID)
	require.NoError(t, err)
	require.Len(t, members, 3)
	for _, m := range members {
		if m.UserID != peer.ID {
			require.Empty(t, m.AllowedGroupIDs)
			require.Empty(t, m.QuotaPeriod)
			require.Nil(t, m.QuotaLimit)
		}
	}
	page := pagination.PaginationParams{Page: 1, PageSize: 20}
	invites, _, err := svc.ListTeamInvitations(ctx, team.ID, owner.ID, page)
	require.NoError(t, err)
	require.Equal(t, 2, invites[0].UsedCount)
	require.Equal(t, 8.0, invites[0].QuotaLimit)
	err = svc.LeaveTeam(ctx, team.ID, other.ID)
	require.NoError(t, err)
	_, err = svc.AcceptInvitationByToken(ctx, inv.Token, other.ID)
	require.ErrorIs(t, err, service.ErrTeamInvitationInvalid)
	direct, err := svc.CreateInvitation(ctx, team.ID, owner.ID, service.CreateTeamInvitationRequest{InviteType: service.TeamInviteTypeDirect, InviteeEmail: other.Email, QuotaLimit: 11})
	require.NoError(t, err)
	pending, err := svc.ListMyInvitations(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, 11.0, pending[0].QuotaLimit)
	_, err = svc.AcceptInvitationByID(ctx, direct.Invitation.ID, other.ID)
	require.NoError(t, err)
	key, err := client.APIKey.Create().SetTeamID(team.ID).SetUserID(peer.ID).SetGroupID(primary.ID).SetName("primary").SetKey("tkh_policy_ok").Save(ctx)
	require.NoError(t, err)
	bad, err := client.APIKey.Create().SetTeamID(team.ID).SetUserID(peer.ID).SetGroupID(denied.ID).SetName("denied").SetKey("tkh_policy_no").Save(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, repo.BeginRequest(ctx, team.ID, peer.ID, bad.ID, "denied"), service.ErrTeamForbidden)
	_, err = db.Exec("UPDATE team_members SET quota_used=8,quota_month_start=team_current_month()-interval '1 month' WHERE team_id=$1", team.ID)
	require.NoError(t, err)
	detail, err := svc.GetTeamDetail(ctx, team.ID, peer.ID)
	require.NoError(t, err)
	require.Zero(t, detail.MyQuotaUsed)
	require.Equal(t, "monthly", detail.MyQuotaPeriod)
	teams, err := svc.ListMyTeams(ctx, peer.ID)
	require.NoError(t, err)
	require.Zero(t, teams[0].MyQuotaUsed)
	ownerView, err := svc.GetTeamDetail(ctx, team.ID, owner.ID)
	require.NoError(t, err)
	require.Equal(t, 8.0, ownerView.MyQuotaUsed)
	require.NoError(t, repo.BeginRequest(ctx, team.ID, peer.ID, key.ID, "policy"))
	require.NoError(t, repo.ReserveRequest(ctx, "policy", 3))
	amount := 3.0
	billing := NewUsageBillingRepository(nil, db)
	_, err = billing.Apply(ctx, &service.UsageBillingCommand{RequestID: "monthly-budget", APIKeyID: key.ID, UserID: peer.ID, TeamID: &team.ID, BalanceCost: amount, QuotedActualCost: &amount, FundingLeaseID: "policy"})
	require.NoError(t, err)
	updated, err := svc.GetTeamDetail(ctx, team.ID, peer.ID)
	require.NoError(t, err)
	require.Equal(t, 3.0, updated.MyQuotaUsed)
	period := "lifetime"
	unrestricted := []int64{}
	changed, err := svc.UpdateMember(ctx, team.ID, owner.ID, peer.ID, service.UpdateTeamMemberRequest{QuotaPeriod: &period, AllowedGroupIDs: &unrestricted})
	require.NoError(t, err)
	require.Equal(t, 3.0, *changed.QuotaUsed)
	require.Empty(t, changed.AllowedGroupIDs)
	require.NoError(t, repo.BeginRequest(ctx, team.ID, peer.ID, bad.ID, "now-allowed"))
	require.ErrorIs(t, repo.ReserveRequest(ctx, "now-allowed", 6), service.ErrAPIKeyQuotaExhausted)
	// Recheck policy after the initial request lease but before committing funds.
	restricted := []int64{primary.ID}
	_, err = svc.UpdateMember(ctx, team.ID, owner.ID, peer.ID, service.UpdateTeamMemberRequest{AllowedGroupIDs: &restricted})
	require.NoError(t, err)
	require.ErrorIs(t, repo.ReserveRequest(ctx, "now-allowed", 1), service.ErrTeamForbidden)
	var reserved float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT reserved_amount FROM team_request_leases WHERE id='now-allowed'").Scan(&reserved))
	require.Zero(t, reserved)
	require.NoError(t, repo.EndRequest(ctx, "now-allowed"))
	reset, err := svc.ResetMemberQuota(ctx, team.ID, owner.ID, peer.ID)
	require.NoError(t, err)
	require.Zero(t, *reset.QuotaUsed)
	require.Equal(t, period, reset.QuotaPeriod)
}

func TestTeamWorkspaceExactBudgetAcrossLeasesAndHolds(t *testing.T) {
	ctx := context.Background()
	db, team, user, key := teamBillingFixture(t)
	r := &teamRepository{db: db}
	_, err := db.ExecContext(ctx, "UPDATE team_members SET quota_limit=0.30 WHERE team_id=$1", team)
	require.NoError(t, err)
	for _, lease := range []string{"first", "second"} {
		require.NoError(t, r.BeginRequest(ctx, team, user, key, lease))
	}
	require.NoError(t, r.ReserveRequest(ctx, "first", 0.10))
	require.NoError(t, r.ReserveRequest(ctx, "second", 0.20))
	require.ErrorIs(t, r.ReserveRequest(ctx, "second", 0.20000001), service.ErrAPIKeyQuotaExhausted)
	require.NoError(t, r.EndRequest(ctx, "second"))
	const batch = "at-limit"
	hold := &service.BatchImageBalanceHoldCommand{
		RequestID: service.BatchImageHoldRequestID(batch), BatchID: batch,
		APIKeyID: key, UserID: user, TeamID: &team, HoldAmount: 0.2, MonetaryVersion: 2,
	}
	_, err = NewUsageBillingRepository(nil, db).ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	require.NoError(t, r.ReserveRequest(ctx, "first", 0.10))
	require.ErrorIs(t, r.ReserveRequest(ctx, "first", 0.10000001), service.ErrAPIKeyQuotaExhausted)
}

func TestTeamWorkspaceVideoSharesBudgetAndSettlesAfterPolicyChange(t *testing.T) {
	ctx, repo, video, user := videoPrechargeFixture(t)
	db := repo.db
	var team, key int64
	require.NoError(t, db.QueryRowContext(ctx,
		"INSERT INTO teams(name,owner_user_id,balance) VALUES('Video team',$1,20) RETURNING id", user.ID).Scan(&team))
	_, err := db.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,role,quota_limit,quota_used,quota_period,quota_month_start)
		VALUES($1,$2,'owner',3,3,'monthly',team_current_month()-interval '1 month')`, team, user.ID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,team_id,name,key,quota)
		VALUES($1,$2,'synthetic video','tkh_video_fixture',100) RETURNING id`, user.ID, team).Scan(&key))
	video.Task.APIKeyID, video.Event.Usage.APIKeyID = key, key
	cmd := &video.Event.Command
	cmd.TeamID, cmd.APIKeyID, cmd.RequestFingerprint = &team, key, ""
	cmd.Normalize()
	money := &videoTaskRepository{db: db}
	r := &teamRepository{db: db}
	require.NoError(t, r.BeginRequest(ctx, team, user.ID, key, "shared"))
	require.NoError(t, r.ReserveRequest(ctx, "shared", 1.1))
	require.ErrorIs(t, money.ReserveVideo(ctx, video, "shared-budget"), service.ErrInsufficientBalance)
	require.NoError(t, r.ReserveRequest(ctx, "shared", 1))
	require.NoError(t, money.ReserveVideo(ctx, video, "shared-budget"))
	require.ErrorIs(t, r.ReserveRequest(ctx, "shared", 1.1), service.ErrAPIKeyQuotaExhausted)
	require.NoError(t, r.EndRequest(ctx, "shared"))
	_, err = db.ExecContext(ctx, "UPDATE team_members SET allowed_group_ids=ARRAY[99]::bigint[] WHERE team_id=$1", team)
	require.NoError(t, err)
	require.ErrorIs(t, r.BeginRequest(ctx, team, user.ID, key, "blocked"), service.ErrTeamForbidden)
	require.NoError(t, money.BeginVideoDispatch(ctx, video.Task.ID))
	require.NoError(t, money.AcceptVideo(ctx, video.Task.ID, "synthetic"))
	require.NoError(t, money.ObserveVideo(ctx, video.Task.ID, "completed"))
	require.NoError(t, money.FinalizeVideo(ctx, video.Task.ID))
	require.NoError(t, money.FinalizeVideo(ctx, video.Task.ID))
	var balance, frozen, used, personal float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT t.balance,t.frozen_balance,m.quota_used,u.balance FROM teams t
		JOIN team_members m ON m.team_id=t.id JOIN users u ON u.id=m.user_id WHERE t.id=$1 AND u.id=$2`,
		team, user.ID).Scan(&balance, &frozen, &used, &personal))
	require.Equal(t, 18.0, balance)
	require.Zero(t, frozen)
	require.Equal(t, video.Amount, used)
	require.Equal(t, user.Balance, personal)
}

func TestTeamWorkspaceInvitationDeliveryFallback(t *testing.T) {
	ctx := context.Background()
	db, id, owner, _ := teamBillingFixture(t)
	repo := &teamRepository{db: db}
	svc := service.NewTeamService(repo, nil, nil, nil)
	req := service.CreateTeamInvitationRequest{InviteType: "direct", InviteeEmail: "synthetic@example.invalid", SendEmail: true}
	created, err := svc.CreateInvitation(ctx, id, owner, req)
	require.NoError(t, err)
	require.Equal(t, "unavailable", created.Invitation.DeliveryStatus)
	repeated, err := svc.CreateInvitation(ctx, id, owner, req)
	require.NoError(t, err)
	require.Equal(t, "limited", repeated.Invitation.DeliveryStatus)
	queued, err := repo.CreateInvitationAtomic(ctx, service.TeamCreateInvitationInput{
		TeamID: id, InviterUserID: owner, InviteType: "direct", InviteeEmail: "queued@example.invalid",
		Role: "member", MaxUses: 1, ExpiresAt: time.Now().Add(time.Hour), TokenHash: "synthetic", TokenPrefix: "fixture", SendEmail: true,
	})
	require.NoError(t, err)
	host, err := repo.InvitationHost(ctx, queued.ID)
	require.NoError(t, err)
	require.Empty(t, host)
	require.NoError(t, repo.FinishInvitationDelivery(ctx, queued.ID, "submitted"))
	_, err = repo.InvitationHost(ctx, queued.ID)
	require.Error(t, err)
}
