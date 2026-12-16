package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type teamRepository struct {
	db *sql.DB
}

var _ service.TeamWalletReplayReader = (*teamRepository)(nil)

// NewTeamRepository creates the pure database/sql repository for teams core tables.
func NewTeamRepository(db *sql.DB) service.TeamRepository {
	return &teamRepository{db: db}
}

func teamTrunc8(d decimal.Decimal) decimal.Decimal {
	return d.Truncate(8)
}

func teamParseDecimal(raw string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return decimal.Zero
	}
	return d
}

func normalizeTeamPagination(params pagination.PaginationParams) (int, int) {
	page := params.Page
	if page < 1 {
		page = 1
	}
	return page, params.Limit()
}

func int64PtrEqual(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func (r *teamRepository) GetUserByID(ctx context.Context, userID int64) (*service.TeamUserRecord, error) {
	if r == nil || r.db == nil || userID <= 0 {
		return nil, service.ErrUserNotFound
	}
	var rec service.TeamUserRecord
	var subsiteID sql.NullInt64
	var balRaw, frozenRaw string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, email, username, status, subsite_id, balance::text, frozen_balance::text
		   FROM users
		  WHERE id = $1 AND deleted_at IS NULL`,
		userID,
	).Scan(&rec.ID, &rec.Email, &rec.Username, &rec.Status, &subsiteID, &balRaw, &frozenRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("get user for team: %w", err)
	}
	if subsiteID.Valid {
		v := subsiteID.Int64
		rec.SubsiteID = &v
	}
	rec.Balance = teamTrunc8(teamParseDecimal(balRaw))
	rec.FrozenBalance = teamTrunc8(teamParseDecimal(frozenRaw))
	return &rec, nil
}

func (r *teamRepository) GetUserByEmail(ctx context.Context, email string) (*service.TeamUserRecord, error) {
	if r == nil || r.db == nil || strings.TrimSpace(email) == "" {
		return nil, service.ErrUserNotFound
	}
	var rec service.TeamUserRecord
	var subsiteID sql.NullInt64
	var balRaw, frozenRaw string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, email, username, status, subsite_id, balance::text, frozen_balance::text
		   FROM users
		  WHERE LOWER(email) = LOWER($1) AND deleted_at IS NULL
		  LIMIT 1`,
		strings.TrimSpace(email),
	).Scan(&rec.ID, &rec.Email, &rec.Username, &rec.Status, &subsiteID, &balRaw, &frozenRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by email for team: %w", err)
	}
	if subsiteID.Valid {
		v := subsiteID.Int64
		rec.SubsiteID = &v
	}
	rec.Balance = teamTrunc8(teamParseDecimal(balRaw))
	rec.FrozenBalance = teamTrunc8(teamParseDecimal(frozenRaw))
	return &rec, nil
}

func scanTeamRow(scanner interface{ Scan(...any) error }) (*service.Team, error) {
	var t service.Team
	var subsiteID sql.NullInt64
	var dailyLimit, monthlyLimit sql.NullFloat64
	var dailyWin, monthlyWin, deletedAt sql.NullTime
	err := scanner.Scan(
		&t.ID, &t.Name, &t.Description, &t.OwnerUserID, &subsiteID, &t.Status, &t.PausedByOwner,
		&t.Balance, &t.FrozenBalance, &t.MaxMembers, &t.MaxAPIKeys, &t.AllowMemberKeyCreation,
		&dailyLimit, &t.DailyUsageUSD, &dailyWin,
		&monthlyLimit, &t.MonthlyUsageUSD, &monthlyWin,
		&t.CreatedAt, &t.UpdatedAt, &deletedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotFound
		}
		return nil, err
	}
	if subsiteID.Valid {
		v := subsiteID.Int64
		t.SubsiteID = &v
	}
	if dailyLimit.Valid {
		v := dailyLimit.Float64
		t.DailyLimitUSD = &v
	}
	if dailyWin.Valid {
		tm := dailyWin.Time
		t.DailyWindowStart = &tm
	}
	if monthlyLimit.Valid {
		v := monthlyLimit.Float64
		t.MonthlyLimitUSD = &v
	}
	if monthlyWin.Valid {
		tm := monthlyWin.Time
		t.MonthlyWindowStart = &tm
	}
	if deletedAt.Valid {
		tm := deletedAt.Time
		t.DeletedAt = &tm
	}
	return &t, nil
}

const teamSelectColumns = `
	id, name, description, owner_user_id, subsite_id, status, paused_by_owner,
	balance::double precision, frozen_balance::double precision,
	max_members, max_api_keys, allow_member_key_creation,
	daily_limit_usd::double precision, daily_usage_usd::double precision, daily_window_start,
	monthly_limit_usd::double precision, monthly_usage_usd::double precision, monthly_window_start,
	created_at, updated_at, deleted_at`

func (r *teamRepository) CreateTeamAtomic(ctx context.Context, input service.TeamCreateInput) (*service.Team, *service.TeamMember, error) {
	if r == nil || r.db == nil {
		return nil, nil, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin create team tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var userStatus string
	var subsiteID sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT status, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		input.OwnerUserID,
	).Scan(&userStatus, &subsiteID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, service.ErrUserNotFound
		}
		return nil, nil, fmt.Errorf("lock owner user: %w", err)
	}
	if userStatus != service.StatusActive {
		return nil, nil, service.ErrTeamForbidden
	}

	var ownedCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM teams WHERE owner_user_id = $1 AND deleted_at IS NULL`,
		input.OwnerUserID,
	).Scan(&ownedCount); err != nil {
		return nil, nil, fmt.Errorf("count owned teams: %w", err)
	}
	if input.MaxOwnedTeams > 0 && ownedCount >= input.MaxOwnedTeams {
		return nil, nil, service.ErrTeamLimitReached
	}

	var dailyLimitArg, monthlyLimitArg any
	if input.DailyLimitUSD != nil {
		dailyLimitArg = teamTrunc8(*input.DailyLimitUSD).StringFixed(8)
	}
	if input.MonthlyLimitUSD != nil {
		monthlyLimitArg = teamTrunc8(*input.MonthlyLimitUSD).StringFixed(8)
	}

	team, err := scanTeamRow(tx.QueryRowContext(ctx,
		`INSERT INTO teams (
			name, description, owner_user_id, subsite_id, status,
			max_members, max_api_keys, allow_member_key_creation,
			daily_limit_usd, monthly_limit_usd
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING `+teamSelectColumns,
		input.Name, input.Description, input.OwnerUserID, subsiteID, service.TeamStatusActive,
		input.MaxMembers, input.MaxAPIKeys, input.AllowMemberKeyCreation,
		dailyLimitArg, monthlyLimitArg,
	))
	if err != nil {
		return nil, nil, fmt.Errorf("insert team: %w", err)
	}

	var member service.TeamMember
	var quotaLimit, quotaUsed float64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO team_members (team_id, user_id, role, status, quota_limit, quota_used)
		 VALUES ($1, $2, $3, $4, 0, 0)
		 RETURNING id, team_id, user_id, role, status, quota_limit::double precision, quota_used::double precision, joined_at, created_at, updated_at`,
		team.ID, input.OwnerUserID, service.TeamRoleOwner, service.TeamMemberStatusActive,
	).Scan(&member.ID, &member.TeamID, &member.UserID, &member.Role, &member.Status, &quotaLimit, &quotaUsed, &member.JoinedAt, &member.CreatedAt, &member.UpdatedAt); err != nil {
		return nil, nil, fmt.Errorf("insert team owner member: %w", err)
	}
	member.QuotaLimit = &quotaLimit
	member.QuotaUsed = &quotaUsed
	member.QuotaPeriod = service.TeamQuotaLifetime

	if err := writeTeamActivity(ctx, tx, team.ID, input.OwnerUserID, "team_created", 0, 0, service.TeamEventDetails{}); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit create team: %w", err)
	}
	return team, &member, nil
}

func (r *teamRepository) GetTeamByID(ctx context.Context, teamID int64) (*service.Team, error) {
	if r == nil || r.db == nil || teamID <= 0 {
		return nil, service.ErrTeamNotFound
	}
	team, err := scanTeamRow(r.db.QueryRowContext(ctx,
		`SELECT `+teamSelectColumns+` FROM teams WHERE id = $1 AND deleted_at IS NULL`,
		teamID,
	))
	if err != nil {
		if errors.Is(err, service.ErrTeamNotFound) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("get team by id: %w", err)
	}
	return team, nil
}

// teamBalanceWithdrawLockMask namespaces the 64-bit PostgreSQL advisory xact lock
// shared between team billing settlement writes (pg_advisory_xact_lock_shared) and
// WithdrawFromTeamAtomic (pg_advisory_xact_lock). Concurrent team API charges remain
// non-blocking with one another, while withdrawals serialize strictly against any
// in-flight team settlement insert or hold/finalization transition.
const teamBalanceWithdrawLockMask int64 = 0x5442574C00000000

func teamBalanceWithdrawLockKey(teamID int64) int64 {
	return teamBalanceWithdrawLockMask + teamID
}

// GetTeamEffectiveBalance returns teams.balance minus any unsettled billing_balance_settlements
// charges/holds for teamID so cache reloads never resurrect pending merge-settlement deductions.
// Direct-PG batch image holds (status=2, request_fingerprint LIKE 'pg-direct-hold:%') already
// decremented teams.balance inside reserveTeamBatchImageBalance and are excluded to avoid
// double subtraction.
func (r *teamRepository) GetTeamEffectiveBalance(ctx context.Context, teamID int64) (float64, error) {
	var balance float64
	err := r.db.QueryRowContext(ctx, "SELECT balance FROM teams WHERE id=$1 AND deleted_at IS NULL", teamID).Scan(&balance)
	return balance, err
}

func (r *teamRepository) GetMember(ctx context.Context, teamID, userID int64) (*service.TeamMember, error) {
	if r == nil || r.db == nil || teamID <= 0 || userID <= 0 {
		return nil, service.ErrTeamNotMember
	}
	var m service.TeamMember
	var quotaLimit, quotaUsed float64
	var invitedBy sql.NullInt64
	err := r.db.QueryRowContext(ctx,
		`SELECT tm.id, tm.team_id, tm.user_id, COALESCE(u.email, ''), COALESCE(u.username, ''),
		        tm.role, tm.status, tm.quota_limit::double precision, team_quota_used(tm.quota_period,tm.quota_month_start,tm.quota_used)::double precision,
		        tm.quota_period,tm.allowed_group_ids,
		        tm.invited_by, tm.joined_at, tm.created_at, tm.updated_at
		   FROM team_members tm
		   LEFT JOIN users u ON u.id = tm.user_id
		  WHERE tm.team_id = $1 AND tm.user_id = $2 AND tm.deleted_at IS NULL`,
		teamID, userID,
	).Scan(
		&m.ID, &m.TeamID, &m.UserID, &m.Email, &m.Username,
		&m.Role, &m.Status, &quotaLimit, &quotaUsed, &m.QuotaPeriod, pq.Array(&m.AllowedGroupIDs),
		&invitedBy, &m.JoinedAt, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("get team member: %w", err)
	}
	m.QuotaLimit = &quotaLimit
	m.QuotaUsed = &quotaUsed
	if invitedBy.Valid {
		v := invitedBy.Int64
		m.InvitedBy = &v
	}
	return &m, nil
}

func (r *teamRepository) CountActiveMembers(ctx context.Context, teamID int64) (int64, error) {
	if r == nil || r.db == nil || teamID <= 0 {
		return 0, nil
	}
	var cnt int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_members WHERE team_id = $1 AND status = $2 AND deleted_at IS NULL`,
		teamID, service.TeamMemberStatusActive,
	).Scan(&cnt); err != nil {
		return 0, fmt.Errorf("count active team members: %w", err)
	}
	return cnt, nil
}

func (r *teamRepository) ListTeamsByUser(ctx context.Context, userID int64) ([]service.TeamSummary, error) {
	if r == nil || r.db == nil || userID <= 0 {
		return []service.TeamSummary{}, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.id, t.name, t.description, t.owner_user_id, t.subsite_id, t.status,
		        tm.role, tm.status, tm.quota_limit::double precision, team_quota_used(tm.quota_period,tm.quota_month_start,tm.quota_used)::double precision,
		        tm.quota_period,tm.allowed_group_ids,
		        t.allow_member_key_creation, t.balance::double precision,
		        (SELECT COUNT(*) FROM team_members cm WHERE cm.team_id = t.id AND cm.status = 'active' AND cm.deleted_at IS NULL) AS member_count,
		        t.created_at, t.updated_at
		   FROM teams t
		   INNER JOIN team_members tm ON tm.team_id = t.id
		  WHERE tm.user_id = $1
		    AND tm.status = 'active'
		    AND tm.deleted_at IS NULL
		    AND t.deleted_at IS NULL
		  ORDER BY t.created_at DESC, t.id DESC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list teams by user: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.TeamSummary, 0)
	for rows.Next() {
		var item service.TeamSummary
		var subsiteID sql.NullInt64
		var bal float64
		if err := rows.Scan(
			&item.ID, &item.Name, &item.Description, &item.OwnerUserID, &subsiteID, &item.Status,
			&item.MyRole, &item.MyStatus, &item.MyQuotaLimit, &item.MyQuotaUsed, &item.MyQuotaPeriod, pq.Array(&item.MyAllowedGroupIDs),
			&item.AllowMemberKeyCreation, &bal, &item.MemberCount,
			&item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan team summary: %w", err)
		}
		if subsiteID.Valid {
			v := subsiteID.Int64
			item.SubsiteID = &v
		}
		if item.MyRole == service.TeamRoleOwner || item.MyRole == service.TeamRoleAdmin {
			b := bal
			item.Balance = &b
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team summaries: %w", err)
	}
	return out, nil
}

func (r *teamRepository) UpdateTeamAtomic(ctx context.Context, teamID, actorUserID int64, input service.TeamUpdateInput) (*service.Team, bool, error) {
	if r == nil || r.db == nil {
		return nil, false, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin update team tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanTeamRow(tx.QueryRowContext(ctx,
		`SELECT `+teamSelectColumns+` FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	))
	if err != nil {
		if errors.Is(err, service.ErrTeamNotFound) {
			return nil, false, service.ErrTeamNotFound
		}
		return nil, false, fmt.Errorf("lock team for update: %w", err)
	}

	var actorRole, actorStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&actorRole, &actorStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, service.ErrTeamNotMember
		}
		return nil, false, fmt.Errorf("lock actor membership: %w", err)
	}
	if actorStatus != service.TeamMemberStatusActive {
		return nil, false, service.ErrTeamNotMember
	}
	if actorRole != service.TeamRoleOwner && actorRole != service.TeamRoleAdmin {
		return nil, false, service.ErrTeamForbidden
	}
	if actorRole != service.TeamRoleOwner {
		if input.Status != nil {
			return nil, false, service.ErrTeamForbidden
		}
		if input.MaxMembers != nil && *input.MaxMembers != existing.MaxMembers {
			return nil, false, service.ErrTeamForbidden
		}
		if input.MaxAPIKeys != nil && *input.MaxAPIKeys != existing.MaxAPIKeys {
			return nil, false, service.ErrTeamForbidden
		}
		if input.ClearDailyLimit && existing.DailyLimitUSD != nil {
			return nil, false, service.ErrTeamForbidden
		}
		if input.DailyLimitUSD != nil && (existing.DailyLimitUSD == nil || !teamTrunc8(*input.DailyLimitUSD).Equal(teamTrunc8(decimal.NewFromFloat(*existing.DailyLimitUSD)))) {
			return nil, false, service.ErrTeamForbidden
		}
		if input.ClearMonthlyLimit && existing.MonthlyLimitUSD != nil {
			return nil, false, service.ErrTeamForbidden
		}
		if input.MonthlyLimitUSD != nil && (existing.MonthlyLimitUSD == nil || !teamTrunc8(*input.MonthlyLimitUSD).Equal(teamTrunc8(decimal.NewFromFloat(*existing.MonthlyLimitUSD)))) {
			return nil, false, service.ErrTeamForbidden
		}
	}

	name := existing.Name
	if input.Name != nil {
		name = *input.Name
	}
	desc := existing.Description
	if input.Description != nil {
		desc = *input.Description
	}
	maxMembers := existing.MaxMembers
	if input.MaxMembers != nil {
		maxMembers = *input.MaxMembers
	}
	maxAPIKeys := existing.MaxAPIKeys
	if input.MaxAPIKeys != nil {
		maxAPIKeys = *input.MaxAPIKeys
	}
	allowMemberKeys := existing.AllowMemberKeyCreation
	if input.AllowMemberKeyCreation != nil {
		allowMemberKeys = *input.AllowMemberKeyCreation
	}
	status := existing.Status
	statusChanged := false
	if input.Status != nil && *input.Status != existing.Status {
		// Prevent team owners from self-re-enabling a team disabled by platform admin.
		if existing.Status == service.TeamStatusDisabled && !existing.PausedByOwner && *input.Status == service.TeamStatusActive {
			return nil, false, service.ErrTeamForbidden
		}
		status = *input.Status
		statusChanged = true
	}

	var dailyLimitArg any
	if input.DailyLimitUSD != nil {
		dailyLimitArg = teamTrunc8(*input.DailyLimitUSD).StringFixed(8)
	}

	var monthlyLimitArg any
	if input.MonthlyLimitUSD != nil {
		monthlyLimitArg = teamTrunc8(*input.MonthlyLimitUSD).StringFixed(8)
	}

	updated, err := scanTeamRow(tx.QueryRowContext(ctx,
		`UPDATE teams
		    SET name = $1,
		        description = $2,
		        max_members = $3,
		        max_api_keys = $4,
		        allow_member_key_creation = $5,
		        daily_limit_usd = CASE WHEN $10 THEN NULL WHEN $6::numeric IS NOT NULL THEN $6::numeric ELSE daily_limit_usd END,
		        monthly_limit_usd = CASE WHEN $11 THEN NULL WHEN $7::numeric IS NOT NULL THEN $7::numeric ELSE monthly_limit_usd END,
		        paused_by_owner = CASE WHEN status <> $8 THEN $8 = 'disabled' ELSE paused_by_owner END,
		        status = $8,
		        updated_at = NOW()
		  WHERE id = $9 AND deleted_at IS NULL
		  RETURNING `+teamSelectColumns,
		name, desc, maxMembers, maxAPIKeys, allowMemberKeys,
		dailyLimitArg, monthlyLimitArg, status, teamID, input.ClearDailyLimit, input.ClearMonthlyLimit,
	))
	if err != nil {
		return nil, false, fmt.Errorf("update team row: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "team_updated", 0, 0, service.TeamEventDetails{Status: updated.Status, Changes: teamSettingChanges(existing, updated)}); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit update team: %w", err)
	}
	return updated, statusChanged, nil
}

func ensureNoUnsettledTeamBillingTx(ctx context.Context, tx *sql.Tx, teamID int64) error {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_request_leases WHERE team_id=$1)
 OR EXISTS(SELECT 1 FROM batch_image_jobs j JOIN api_keys k ON k.id=j.api_key_id
 WHERE k.team_id=$1 AND j.status NOT IN ('completed','failed','cancelled','expired'))
 OR EXISTS(SELECT 1 FROM usage_billing_events e JOIN api_keys k ON k.id=e.api_key_id
 WHERE k.team_id=$1 AND e.state='pending')`, teamID).Scan(&pending)
	if err != nil {
		return err
	}
	if pending {
		return service.ErrTeamInflightRequestsActive
	}
	return nil
}

func sumUnsettledTeamSettlementsTx(ctx context.Context, tx *sql.Tx, teamID int64) (decimal.Decimal, error) {
	if err := ensureNoUnsettledTeamBillingTx(ctx, tx, teamID); err != nil {
		return decimal.Zero, err
	}
	return decimal.Zero, nil
}

func sumUnsettledPersonalSettlementsTx(ctx context.Context, tx *sql.Tx, userID int64) (decimal.Decimal, error) {
	var pending decimal.Decimal
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM((e.payload->'command'->>'BalanceCost')::numeric),0)+(SELECT COALESCE(sum(amount),0) FROM auto_credit_ledger WHERE user_id=$1 AND status='pending')
 +(SELECT COALESCE(sum(amount_usd),0) FROM billing_balance_pending WHERE user_id=$1)
 FROM usage_billing_events e WHERE (e.payload->'command'->>'UserID')::bigint=$1 AND e.state='pending'
 AND NOT EXISTS(SELECT 1 FROM api_keys k WHERE k.id=e.api_key_id AND k.team_id IS NOT NULL)`, userID).Scan(&pending)
	return pending, err
}

func ensureNoUnsettledPersonalBillingForTeamDepositTx(ctx context.Context, tx *sql.Tx, userID int64) error {
	// Transferring confirmed wallet credit never consumes frozen funds or auto-credit debt.
	var frozen float64
	var inFlight bool
	err := tx.QueryRowContext(ctx, "SELECT frozen_balance,EXISTS(SELECT 1 FROM personal_transfer_leases WHERE user_id=$1) FROM users WHERE id=$1", userID).Scan(&frozen, &inFlight)
	if err != nil {
		return err
	}
	if frozen > 0 || inFlight {
		return service.ErrTeamUnsettledPersonalBilling
	}
	return nil
}

func sumOwnerWithdrawableTeamCapTx(ctx context.Context, tx *sql.Tx, teamID, ownerUserID int64) (decimal.Decimal, error) {
	var raw string
	err := tx.QueryRowContext(ctx, `
		WITH last_zero AS (
			SELECT COALESCE(MAX(CASE WHEN team_balance_after <= 0 THEN id ELSE 0 END), 0) AS after_zero_id,
			       COALESCE(MAX(CASE WHEN team_balance_after - amount <= 0 THEN id ELSE 0 END), 0) AS before_zero_id
			  FROM team_wallet_ledger
			 WHERE team_id = $1
		)
		SELECT COALESCE(SUM(
			CASE
				WHEN l.action = 'deposit' AND l.actor_user_id = $2 THEN l.amount
				WHEN l.action = 'withdraw' AND l.actor_user_id = $2 THEN l.amount
				WHEN l.action = 'admin_adjust' THEN l.amount
				ELSE 0
			END
		), 0)::text
		  FROM team_wallet_ledger l, last_zero z
		 WHERE l.team_id = $1
		   AND l.id > z.after_zero_id
		   AND l.id >= z.before_zero_id
	`, teamID, ownerUserID).Scan(&raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("compute owner withdrawable team cap: %w", err)
	}
	capDec := teamTrunc8(teamParseDecimal(raw))
	if capDec.IsNegative() {
		return decimal.Zero, nil
	}
	return capDec, nil
}

func revokePendingInvitationsByInviterTx(ctx context.Context, tx *sql.Tx, teamID, inviterUserID int64) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations
		    SET status = $1,
		        updated_at = NOW()
		  WHERE team_id = $2
		    AND inviter_user_id = $3
		    AND status = $4`,
		service.TeamInviteStatusRevoked, teamID, inviterUserID, service.TeamInviteStatusPending,
	); err != nil {
		return fmt.Errorf("revoke pending invitations by inviter: %w", err)
	}
	return nil
}

func revokePendingAdminInvitationsByInviterTx(ctx context.Context, tx *sql.Tx, teamID, inviterUserID int64) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations
		    SET status = $1,
		        updated_at = NOW()
		  WHERE team_id = $2
		    AND inviter_user_id = $3
		    AND role = $4
		    AND status = $5`,
		service.TeamInviteStatusRevoked, teamID, inviterUserID, service.TeamRoleAdmin, service.TeamInviteStatusPending,
	); err != nil {
		return fmt.Errorf("revoke pending admin invitations by inviter: %w", err)
	}
	return nil
}

func (r *teamRepository) DissolveTeamAtomic(ctx context.Context, teamID, ownerUserID int64, refID string, txHook service.TeamTxHook) (*service.TeamDissolveResult, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin dissolve team tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Serialize team dissolution against every team billing settlement writer
	// (which takes pg_advisory_xact_lock_shared on the same per-team key) so no
	// charge or preauthorization can be inserted between ensureNoUnsettledTeamBillingTx
	// and the soft-delete commit.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, teamBalanceWithdrawLockKey(teamID)); err != nil {
		return nil, fmt.Errorf("lock team dissolution settlement gate: %w", err)
	}

	var lockedOwnerID int64
	var balRaw, frozenRaw string
	if err := tx.QueryRowContext(ctx,
		`SELECT owner_user_id, balance::text, frozen_balance::text
		   FROM teams
		  WHERE id = $1 AND deleted_at IS NULL
		  FOR UPDATE`,
		teamID,
	).Scan(&lockedOwnerID, &balRaw, &frozenRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for dissolve: %w", err)
	}
	if lockedOwnerID != ownerUserID {
		return nil, service.ErrTeamForbidden
	}

	frozenDec := teamTrunc8(teamParseDecimal(frozenRaw))
	if !frozenDec.IsZero() {
		return nil, service.ErrTeamFrozenBalanceNonZero
	}
	if err := ensureNoUnsettledTeamBillingTx(ctx, tx, teamID); err != nil {
		return nil, err
	}

	balDec := teamTrunc8(teamParseDecimal(balRaw))
	if balDec.IsNegative() {
		return nil, service.ErrTeamNegativeBalance
	}
	var ownerBalFloat float64
	var refundedFloat float64

	if balDec.IsPositive() {
		ownerCap, err := sumOwnerWithdrawableTeamCapTx(ctx, tx, teamID, ownerUserID)
		if err != nil {
			return nil, err
		}
		if balDec.GreaterThan(ownerCap) {
			return nil, service.ErrTeamNonOwnerBalanceRemaining
		}

		var lockedUID int64
		if err := tx.QueryRowContext(ctx,
			`SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
			ownerUserID,
		).Scan(&lockedUID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrUserNotFound
			}
			return nil, fmt.Errorf("lock owner user for dissolve refund: %w", err)
		}

		var newOwnerBalRaw string
		if err := tx.QueryRowContext(ctx,
			`UPDATE users
			    SET balance = balance + $1,
			        updated_at = NOW()
			  WHERE id = $2 AND deleted_at IS NULL
			  RETURNING balance::text`,
			balDec.StringFixed(8), ownerUserID,
		).Scan(&newOwnerBalRaw); err != nil {
			return nil, fmt.Errorf("refund team balance to owner: %w", err)
		}
		ownerBalFloat, _ = teamTrunc8(teamParseDecimal(newOwnerBalRaw)).Float64()
		refundedFloat, _ = balDec.Float64()

		negAmt := balDec.Neg().StringFixed(8)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO team_wallet_ledger (
				team_id, actor_user_id, action, amount, team_balance_after, user_balance_after, ref_id, note
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			teamID, ownerUserID, service.TeamWalletActionWithdraw,
			negAmt, "0.00000000", teamTrunc8(teamParseDecimal(newOwnerBalRaw)).StringFixed(8),
			refID, "team dissolved refund",
		); err != nil {
			return nil, fmt.Errorf("insert dissolve refund ledger: %w", err)
		}
	} else {
		var curOwnerBalRaw string
		if err := tx.QueryRowContext(ctx,
			`SELECT balance::text FROM users WHERE id = $1 AND deleted_at IS NULL`,
			ownerUserID,
		).Scan(&curOwnerBalRaw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrUserNotFound
			}
			return nil, fmt.Errorf("load owner balance for dissolve: %w", err)
		}
		ownerBalFloat, _ = teamTrunc8(teamParseDecimal(curOwnerBalRaw)).Float64()
	}

	if txHook != nil {
		if err := txHook(ctx, tx); err != nil {
			return nil, fmt.Errorf("dissolve tx hook: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE teams
		    SET status = $1,
		        balance = 0,
		        deleted_at = NOW(),
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL`,
		service.TeamStatusDisabled, teamID,
	); err != nil {
		return nil, fmt.Errorf("soft delete team: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_members
		    SET status = $1,
		        deleted_at = NOW(),
		        updated_at = NOW()
		  WHERE team_id = $2 AND deleted_at IS NULL`,
		service.TeamMemberStatusRemoved, teamID,
	); err != nil {
		return nil, fmt.Errorf("remove team members on dissolve: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations
		    SET status = $1,
		        updated_at = NOW()
		  WHERE team_id = $2 AND status = $3`,
		service.TeamInviteStatusRevoked, teamID, service.TeamInviteStatusPending,
	); err != nil {
		return nil, fmt.Errorf("revoke pending invitations on dissolve: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, ownerUserID, "team_dissolved", 0, 0, service.TeamEventDetails{Amount: &refundedFloat}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit dissolve team: %w", err)
	}
	return &service.TeamDissolveResult{
		TeamID:         teamID,
		OwnerUserID:    ownerUserID,
		RefundedAmount: refundedFloat,
		OwnerBalance:   ownerBalFloat,
	}, nil
}

func scanWalletLedgerByRefRow(row *sql.Row) (*service.TeamWalletLedgerEntry, decimal.Decimal, error) {
	var entry service.TeamWalletLedgerEntry
	var amtRaw, teamBalRaw string
	var userBalRaw sql.NullString
	err := row.Scan(
		&entry.ID, &entry.TeamID, &entry.ActorUserID, &entry.Action,
		&amtRaw, &teamBalRaw, &userBalRaw, &entry.RefID, &entry.Note, &entry.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, decimal.Zero, nil
		}
		return nil, decimal.Zero, err
	}
	amtDec := teamTrunc8(teamParseDecimal(amtRaw))
	entry.Amount, _ = amtDec.Float64()
	entry.TeamBalanceAfter, _ = teamTrunc8(teamParseDecimal(teamBalRaw)).Float64()
	if userBalRaw.Valid {
		v, _ := teamTrunc8(teamParseDecimal(userBalRaw.String)).Float64()
		entry.UserBalanceAfter = &v
	}
	return &entry, amtDec, nil
}

func (r *teamRepository) GetWalletLedgerByRef(
	ctx context.Context,
	teamID int64,
	refID string,
) (*service.TeamWalletLedgerEntry, decimal.Decimal, error) {
	if r == nil || r.db == nil || teamID <= 0 || refID == "" {
		return nil, decimal.Zero, nil
	}
	return scanWalletLedgerByRefRow(r.db.QueryRowContext(ctx,
		`SELECT id, team_id, actor_user_id, action, amount::text, team_balance_after::text, user_balance_after::text, ref_id, note, created_at
		   FROM team_wallet_ledger
		  WHERE team_id = $1 AND ref_id = $2`,
		teamID, refID,
	))
}

func (r *teamRepository) findExistingLedgerByRefTx(
	ctx context.Context,
	tx *sql.Tx,
	teamID int64,
	refID string,
) (*service.TeamWalletLedgerEntry, decimal.Decimal, error) {
	return scanWalletLedgerByRefRow(tx.QueryRowContext(ctx,
		`SELECT id, team_id, actor_user_id, action, amount::text, team_balance_after::text, user_balance_after::text, ref_id, note, created_at
		   FROM team_wallet_ledger
		  WHERE team_id = $1 AND ref_id = $2`,
		teamID, refID,
	))
}

func (r *teamRepository) DepositToTeamAtomic(
	ctx context.Context,
	teamID, actorUserID int64,
	amount decimal.Decimal,
	refID, note string,
) (*service.TeamWalletTransferResult, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	amtDec := teamTrunc8(amount)
	if !amtDec.IsPositive() {
		return nil, service.ErrTeamInvalidAmount
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin deposit tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var teamStatus, teamBalRaw string
	if err := tx.QueryRowContext(ctx,
		`SELECT status, balance::text FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&teamStatus, &teamBalRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for deposit: %w", err)
	}
	teamBalDec := teamTrunc8(teamParseDecimal(teamBalRaw))

	var role, memberStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&role, &memberStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("lock actor member for deposit: %w", err)
	}
	if memberStatus != service.TeamMemberStatusActive {
		return nil, service.ErrTeamNotMember
	}
	if role != service.TeamRoleOwner && role != service.TeamRoleAdmin {
		return nil, service.ErrTeamForbidden
	}

	if existing, existingAmt, err := r.findExistingLedgerByRefTx(ctx, tx, teamID, refID); err != nil {
		return nil, fmt.Errorf("check deposit ref_id: %w", err)
	} else if existing != nil {
		if existing.Action != service.TeamWalletActionDeposit || existing.ActorUserID != actorUserID || !existingAmt.Equal(amtDec) {
			return nil, service.ErrTeamRefIDConflict
		}
		var uBal float64
		if existing.UserBalanceAfter != nil {
			uBal = *existing.UserBalanceAfter
		}
		return &service.TeamWalletTransferResult{
			Ledger:           existing,
			TeamBalance:      existing.TeamBalanceAfter,
			UserBalance:      uBal,
			IdempotentReplay: true,
		}, nil
	}

	if teamStatus != service.TeamStatusActive {
		// Allow the team owner to repay debt on a disabled team with negative
		// balance (capped at abs(balance)) so disabled indebted teams can settle
		// debt and dissolve without deadlock.
		if teamStatus != service.TeamStatusDisabled || role != service.TeamRoleOwner || !teamBalDec.IsNegative() {
			return nil, service.ErrTeamDisabled
		}
		if amtDec.GreaterThan(teamBalDec.Abs()) {
			return nil, service.ErrTeamInvalidAmount
		}
	}

	var (
		userBalRaw          string
		userStatus          string
		userBalanceDisabled bool
	)
	if err := tx.QueryRowContext(ctx,
		`SELECT balance::text, status, FALSE FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		actorUserID,
	).Scan(&userBalRaw, &userStatus, &userBalanceDisabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("lock actor user for deposit: %w", err)
	}
	if userStatus != service.StatusActive {
		return nil, service.ErrTeamForbidden
	}
	if userBalanceDisabled {
		return nil, service.ErrTeamForbidden
	}

	// users.balance already reflects direct-PG frozen_balance holds; only subtract
	// unsettled personal billing_balance_settlements (excluding pg-direct-hold:%).
	unsettledPersonal, err := sumUnsettledPersonalSettlementsTx(ctx, tx, actorUserID)
	if err != nil {
		return nil, fmt.Errorf("sum unsettled personal settlements for deposit: %w", err)
	}
	userAvail := teamTrunc8(teamParseDecimal(userBalRaw)).Sub(unsettledPersonal)
	if userAvail.LessThan(amtDec) {
		return nil, service.ErrTeamUserInsufficientFunds
	}
	if err := ensureNoUnsettledPersonalBillingForTeamDepositTx(ctx, tx, actorUserID); err != nil {
		return nil, err
	}

	var newUserBalRaw string
	if err := tx.QueryRowContext(ctx,
		`UPDATE users
		    SET balance = balance - $1,
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL
		  RETURNING balance::text`,
		amtDec.StringFixed(8), actorUserID,
	).Scan(&newUserBalRaw); err != nil {
		return nil, fmt.Errorf("debit user balance: %w", err)
	}

	var newTeamBalRaw string
	if err := tx.QueryRowContext(ctx,
		`UPDATE teams
		    SET balance = balance + $1,
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL
		  RETURNING balance::text`,
		amtDec.StringFixed(8), teamID,
	).Scan(&newTeamBalRaw); err != nil {
		return nil, fmt.Errorf("credit team balance: %w", err)
	}

	newUserBal := teamTrunc8(teamParseDecimal(newUserBalRaw))
	newTeamBal := teamTrunc8(teamParseDecimal(newTeamBalRaw))

	var entry service.TeamWalletLedgerEntry
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO team_wallet_ledger (
			team_id, actor_user_id, action, amount, team_balance_after, user_balance_after, ref_id, note
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at`,
		teamID, actorUserID, service.TeamWalletActionDeposit,
		amtDec.StringFixed(8), newTeamBal.StringFixed(8), newUserBal.StringFixed(8),
		refID, note,
	).Scan(&entry.ID, &entry.CreatedAt); err != nil {
		if teamUniqueViolation(err) {
			return nil, service.ErrTeamRefIDConflict
		}
		return nil, fmt.Errorf("insert deposit ledger: %w", err)
	}

	eventAmount := amtDec.InexactFloat64()
	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "deposit", 0, entry.ID, service.TeamEventDetails{Amount: &eventAmount}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit deposit tx: %w", err)
	}

	amtFloat, _ := amtDec.Float64()
	teamBalFloat, _ := newTeamBal.Float64()
	userBalFloat, _ := newUserBal.Float64()
	entry.TeamID = teamID
	entry.ActorUserID = actorUserID
	entry.Action = service.TeamWalletActionDeposit
	entry.Amount = amtFloat
	entry.TeamBalanceAfter = teamBalFloat
	entry.UserBalanceAfter = &userBalFloat
	entry.RefID = refID
	entry.Note = note

	return &service.TeamWalletTransferResult{
		Ledger:           &entry,
		TeamBalance:      teamBalFloat,
		UserBalance:      userBalFloat,
		UserBalanceDelta: -amtFloat,
	}, nil
}

func (r *teamRepository) WithdrawFromTeamAtomic(
	ctx context.Context,
	teamID, ownerUserID int64,
	amount decimal.Decimal,
	refID, note string,
) (*service.TeamWalletTransferResult, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	amtDec := teamTrunc8(amount)
	if !amtDec.IsPositive() {
		return nil, service.ErrTeamInvalidAmount
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin withdraw tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Acquire the per-team exclusive advisory transaction lock BEFORE reading teams or
	// unsettled settlements so concurrent team preauthorization/enqueue paths (which take
	// pg_advisory_xact_lock_shared on the same key) cannot record a new charge between
	// the spendable balance check and the debit.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, teamBalanceWithdrawLockKey(teamID)); err != nil {
		return nil, fmt.Errorf("lock team withdrawal settlement gate: %w", err)
	}

	var lockedOwnerID int64
	var teamBalRaw string
	if err := tx.QueryRowContext(ctx,
		`SELECT owner_user_id, balance::text
		   FROM teams
		  WHERE id = $1 AND deleted_at IS NULL
		  FOR UPDATE`,
		teamID,
	).Scan(&lockedOwnerID, &teamBalRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for withdraw: %w", err)
	}
	if lockedOwnerID != ownerUserID {
		return nil, service.ErrTeamForbidden
	}

	if existing, existingAmt, err := r.findExistingLedgerByRefTx(ctx, tx, teamID, refID); err != nil {
		return nil, fmt.Errorf("check withdraw ref_id: %w", err)
	} else if existing != nil {
		if existing.Action != service.TeamWalletActionWithdraw || existing.ActorUserID != ownerUserID || !existingAmt.Equal(amtDec.Neg()) {
			return nil, service.ErrTeamRefIDConflict
		}
		var uBal float64
		if existing.UserBalanceAfter != nil {
			uBal = *existing.UserBalanceAfter
		}
		return &service.TeamWalletTransferResult{
			Ledger:           existing,
			TeamBalance:      existing.TeamBalanceAfter,
			UserBalance:      uBal,
			IdempotentReplay: true,
		}, nil
	}

	// Subtract unsettled team settlement charges/holds using the same status set as
	// GetTeamEffectiveBalance. teams.balance already reflects direct-PG frozen_balance
	// holds, so do not subtract frozen_balance a second time.
	// Also block withdrawal while refundable team batch-image jobs are active so
	// withdrawing down to zero cannot create a ledger zero-boundary before a hold releases.
	unsettledDec, err := sumUnsettledTeamSettlementsTx(ctx, tx, teamID)
	if err != nil {
		return nil, fmt.Errorf("sum unsettled team settlements for withdraw: %w", err)
	}

	teamAvail := teamTrunc8(teamParseDecimal(teamBalRaw)).Sub(unsettledDec)
	if teamAvail.LessThan(amtDec) {
		return nil, service.ErrTeamInsufficientBalance
	}
	ownerCap, err := sumOwnerWithdrawableTeamCapTx(ctx, tx, teamID, ownerUserID)
	if err != nil {
		return nil, err
	}
	if amtDec.GreaterThan(ownerCap) {
		return nil, service.ErrTeamInsufficientBalance
	}

	var userStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT status FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		ownerUserID,
	).Scan(&userStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("lock owner user for withdraw: %w", err)
	}
	if userStatus != service.StatusActive {
		return nil, service.ErrTeamForbidden
	}

	var newTeamBalRaw string
	if err := tx.QueryRowContext(ctx,
		`UPDATE teams
		    SET balance = balance - $1,
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL
		  RETURNING balance::text`,
		amtDec.StringFixed(8), teamID,
	).Scan(&newTeamBalRaw); err != nil {
		return nil, fmt.Errorf("debit team balance: %w", err)
	}

	var newUserBalRaw string
	if err := tx.QueryRowContext(ctx,
		`UPDATE users
		    SET balance = balance + $1,
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL
		  RETURNING balance::text`,
		amtDec.StringFixed(8), ownerUserID,
	).Scan(&newUserBalRaw); err != nil {
		return nil, fmt.Errorf("credit owner user balance: %w", err)
	}

	newTeamBal := teamTrunc8(teamParseDecimal(newTeamBalRaw))
	newUserBal := teamTrunc8(teamParseDecimal(newUserBalRaw))
	negAmt := amtDec.Neg()

	var entry service.TeamWalletLedgerEntry
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO team_wallet_ledger (
			team_id, actor_user_id, action, amount, team_balance_after, user_balance_after, ref_id, note
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at`,
		teamID, ownerUserID, service.TeamWalletActionWithdraw,
		negAmt.StringFixed(8), newTeamBal.StringFixed(8), newUserBal.StringFixed(8),
		refID, note,
	).Scan(&entry.ID, &entry.CreatedAt); err != nil {
		if teamUniqueViolation(err) {
			return nil, service.ErrTeamRefIDConflict
		}
		return nil, fmt.Errorf("insert withdraw ledger: %w", err)
	}

	eventAmount := negAmt.InexactFloat64()
	if err := writeTeamActivity(ctx, tx, teamID, ownerUserID, "withdraw", 0, entry.ID, service.TeamEventDetails{Amount: &eventAmount}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit withdraw tx: %w", err)
	}

	amtFloat, _ := amtDec.Float64()
	negFloat, _ := negAmt.Float64()
	teamBalFloat, _ := newTeamBal.Float64()
	userBalFloat, _ := newUserBal.Float64()
	entry.TeamID = teamID
	entry.ActorUserID = ownerUserID
	entry.Action = service.TeamWalletActionWithdraw
	entry.Amount = negFloat
	entry.TeamBalanceAfter = teamBalFloat
	entry.UserBalanceAfter = &userBalFloat
	entry.RefID = refID
	entry.Note = note

	return &service.TeamWalletTransferResult{
		Ledger:           &entry,
		TeamBalance:      teamBalFloat,
		UserBalance:      userBalFloat,
		UserBalanceDelta: amtFloat,
	}, nil
}

func (r *teamRepository) ListWalletLedger(
	ctx context.Context,
	teamID int64,
	viewerUserID *int64,
	params pagination.PaginationParams,
) ([]service.TeamWalletLedgerEntry, *pagination.PaginationResult, error) {
	page, pageSize := normalizeTeamPagination(params)
	if r == nil || r.db == nil || teamID <= 0 {
		return []service.TeamWalletLedgerEntry{}, &pagination.PaginationResult{Page: page, PageSize: pageSize}, nil
	}
	var total int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_wallet_ledger WHERE team_id = $1`,
		teamID,
	).Scan(&total); err != nil {
		return nil, nil, fmt.Errorf("count team wallet ledger: %w", err)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT l.id, l.team_id, l.actor_user_id, COALESCE(u.username, ''), COALESCE(u.email, ''),
		        l.action, l.amount::double precision, l.team_balance_after::double precision,
		        l.user_balance_after::double precision, l.ref_id, l.note, l.created_at
		   FROM team_wallet_ledger l
		   LEFT JOIN users u ON u.id = l.actor_user_id
		  WHERE l.team_id = $1
		  ORDER BY l.created_at DESC, l.id DESC
		  LIMIT $2 OFFSET $3`,
		teamID, params.Limit(), params.Offset(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("list team wallet ledger: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.TeamWalletLedgerEntry, 0)
	for rows.Next() {
		var e service.TeamWalletLedgerEntry
		var userBal sql.NullFloat64
		if err := rows.Scan(
			&e.ID, &e.TeamID, &e.ActorUserID, &e.ActorUsername, &e.ActorEmail,
			&e.Action, &e.Amount, &e.TeamBalanceAfter, &userBal, &e.RefID, &e.Note, &e.CreatedAt,
		); err != nil {
			return nil, nil, fmt.Errorf("scan team wallet ledger: %w", err)
		}
		if userBal.Valid {
			v := userBal.Float64
			e.UserBalanceAfter = &v
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate team wallet ledger: %w", err)
	}

	pages := 0
	if pageSize > 0 {
		pages = int((total + int64(pageSize) - 1) / int64(pageSize))
	}
	return items, &pagination.PaginationResult{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Pages:    pages,
	}, nil
}

func (r *teamRepository) ListMembers(ctx context.Context, teamID int64) ([]service.TeamMember, error) {
	if r == nil || r.db == nil || teamID <= 0 {
		return []service.TeamMember{}, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT tm.id, tm.team_id, tm.user_id, COALESCE(u.email, ''), COALESCE(u.username, ''),
		        tm.role, tm.status, tm.quota_limit::double precision, team_quota_used(tm.quota_period,tm.quota_month_start,tm.quota_used)::double precision,
		        tm.quota_period,tm.allowed_group_ids,
		        tm.invited_by, tm.joined_at, tm.created_at, tm.updated_at
		   FROM team_members tm
		   LEFT JOIN users u ON u.id = tm.user_id
		  WHERE tm.team_id = $1 AND tm.deleted_at IS NULL
		  ORDER BY CASE tm.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, tm.joined_at ASC, tm.id ASC`,
		teamID,
	)
	if err != nil {
		return nil, fmt.Errorf("list team members: %w", err)
	}
	defer func() { _ = rows.Close() }()

	members := make([]service.TeamMember, 0)
	for rows.Next() {
		var m service.TeamMember
		var quotaLimit, quotaUsed float64
		var invitedBy sql.NullInt64
		if err := rows.Scan(
			&m.ID, &m.TeamID, &m.UserID, &m.Email, &m.Username,
			&m.Role, &m.Status, &quotaLimit, &quotaUsed, &m.QuotaPeriod, pq.Array(&m.AllowedGroupIDs),
			&invitedBy, &m.JoinedAt, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		m.QuotaLimit = &quotaLimit
		m.QuotaUsed = &quotaUsed
		if invitedBy.Valid {
			v := invitedBy.Int64
			m.InvitedBy = &v
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team members: %w", err)
	}
	return members, nil
}

func (r *teamRepository) UpdateMemberAtomic(
	ctx context.Context,
	teamID, actorUserID, targetUserID int64,
	input service.TeamMemberUpdateInput,
	deactivateHook service.TeamTxHook,
) (*service.TeamMember, bool, error) {
	if r == nil || r.db == nil {
		return nil, false, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin update member tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var maxMembers int
	if err := tx.QueryRowContext(ctx,
		`SELECT max_members FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&maxMembers); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, service.ErrTeamNotFound
		}
		return nil, false, fmt.Errorf("lock team for member update: %w", err)
	}

	var actorRole, actorStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&actorRole, &actorStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, service.ErrTeamNotMember
		}
		return nil, false, fmt.Errorf("lock actor member: %w", err)
	}
	if actorStatus != service.TeamMemberStatusActive {
		return nil, false, service.ErrTeamNotMember
	}
	if actorRole != service.TeamRoleOwner && actorRole != service.TeamRoleAdmin {
		return nil, false, service.ErrTeamForbidden
	}

	var target service.TeamMember
	var curQuotaLimit, curQuotaUsed float64
	var invitedBy sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT id, team_id, user_id, role, status, quota_limit::double precision, quota_used::double precision,
		        invited_by, joined_at, created_at, updated_at
		   FROM team_members
		  WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL
		  FOR UPDATE`,
		teamID, targetUserID,
	).Scan(
		&target.ID, &target.TeamID, &target.UserID, &target.Role, &target.Status,
		&curQuotaLimit, &curQuotaUsed, &invitedBy, &target.JoinedAt, &target.CreatedAt, &target.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, service.ErrTeamNotMember
		}
		return nil, false, fmt.Errorf("lock target member: %w", err)
	}

	// Owner role/status cannot be mutated via UpdateMember (use TransferOwnership).
	// Owner CAN adjust own quota_limit if desired, or admin cannot touch owner/other admin.
	if target.Role == service.TeamRoleOwner {
		if actorRole != service.TeamRoleOwner || input.Role != nil || input.Status != nil {
			return nil, false, service.ErrTeamForbidden
		}
	}
	if actorRole == service.TeamRoleAdmin && target.Role == service.TeamRoleAdmin {
		return nil, false, service.ErrTeamForbidden
	}
	if input.Role != nil && actorRole != service.TeamRoleOwner {
		return nil, false, service.ErrTeamForbidden
	}

	newRole := target.Role
	if input.Role != nil {
		newRole = *input.Role
	}
	demotedToMember := input.Role != nil && newRole == service.TeamRoleMember && target.Role != service.TeamRoleMember
	newStatus := target.Status
	deactivated := false
	if input.Status != nil {
		newStatus = *input.Status
		if target.Status == service.TeamMemberStatusActive && newStatus != service.TeamMemberStatusActive {
			deactivated = true
		}
		if target.Status != service.TeamMemberStatusActive && newStatus == service.TeamMemberStatusActive {
			var activeMembers int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM team_members WHERE team_id = $1 AND status = $2 AND deleted_at IS NULL`,
				teamID, service.TeamMemberStatusActive,
			).Scan(&activeMembers); err != nil {
				return nil, false, fmt.Errorf("count active members on reactivate: %w", err)
			}
			if activeMembers >= maxMembers {
				return nil, false, service.ErrTeamMemberLimitReached
			}
		}
	}
	var newQuotaLimitArg any
	if input.QuotaLimit != nil {
		newQuotaLimitArg = teamTrunc8(*input.QuotaLimit).StringFixed(8)
	}

	var groupArg any
	if input.AllowedGroupIDs != nil {
		if err := validateTeamGroupList(ctx, tx, *input.AllowedGroupIDs); err != nil {
			return nil, false, err
		}
		groupArg = pq.Array(append([]int64{}, (*input.AllowedGroupIDs)...))
	}
	var updatedQuotaLimit, updatedQuotaUsed float64
	if err := tx.QueryRowContext(ctx,
		`UPDATE team_members
		    SET role = $1,
		        status = $2,
		        quota_limit = COALESCE($3::numeric, quota_limit),
		        quota_used = team_quota_used(quota_period,quota_month_start,quota_used),
		        quota_month_start = team_current_month(),
		        quota_period = COALESCE($5, quota_period),
		        allowed_group_ids = COALESCE($6::bigint[], allowed_group_ids),
		        updated_at = NOW()
		  WHERE id = $4 AND deleted_at IS NULL
		  RETURNING role, status, quota_limit::double precision, quota_used::double precision, updated_at,quota_period,allowed_group_ids`,
		newRole, newStatus, newQuotaLimitArg, target.ID, input.QuotaPeriod, groupArg,
	).Scan(&target.Role, &target.Status, &updatedQuotaLimit, &updatedQuotaUsed, &target.UpdatedAt, &target.QuotaPeriod, pq.Array(&target.AllowedGroupIDs)); err != nil {
		return nil, false, fmt.Errorf("update team member row: %w", err)
	}
	target.QuotaLimit = &updatedQuotaLimit
	target.QuotaUsed = &updatedQuotaUsed
	if invitedBy.Valid {
		v := invitedBy.Int64
		target.InvitedBy = &v
	}

	if deactivated || demotedToMember {
		if err := revokePendingInvitationsByInviterTx(ctx, tx, teamID, targetUserID); err != nil {
			return nil, false, err
		}
	}

	if deactivated && deactivateHook != nil {
		if err := deactivateHook(ctx, tx); err != nil {
			return nil, false, fmt.Errorf("member deactivate hook: %w", err)
		}
	}

	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "member_updated", targetUserID, target.ID, service.TeamEventDetails{Role: target.Role, Status: target.Status, Quota: &updatedQuotaLimit, PreviousQuota: &curQuotaLimit, Period: target.QuotaPeriod, GroupIDs: input.AllowedGroupIDs}); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit update team member: %w", err)
	}
	return &target, deactivated, nil
}

func (r *teamRepository) ResetMemberQuotaAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64) (*service.TeamMember, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin reset member quota tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedTeamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&lockedTeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for reset quota: %w", err)
	}

	var actorRole, actorStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&actorRole, &actorStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("lock actor for reset quota: %w", err)
	}
	if actorStatus != service.TeamMemberStatusActive {
		return nil, service.ErrTeamNotMember
	}
	if actorRole != service.TeamRoleOwner && actorRole != service.TeamRoleAdmin {
		return nil, service.ErrTeamForbidden
	}

	var target service.TeamMember
	var quotaLimit, quotaUsed float64
	var invitedBy sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT id, team_id, user_id, role, status, quota_limit::double precision, quota_used::double precision,
		        invited_by, joined_at, created_at, updated_at
		   FROM team_members
		  WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL
		  FOR UPDATE`,
		teamID, targetUserID,
	).Scan(
		&target.ID, &target.TeamID, &target.UserID, &target.Role, &target.Status,
		&quotaLimit, &quotaUsed, &invitedBy, &target.JoinedAt, &target.CreatedAt, &target.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("lock target for reset quota: %w", err)
	}
	if actorRole == service.TeamRoleAdmin && (target.Role == service.TeamRoleOwner || target.Role == service.TeamRoleAdmin) {
		return nil, service.ErrTeamForbidden
	}

	if err := tx.QueryRowContext(ctx,
		`UPDATE team_members SET quota_used = 0, quota_month_start=team_current_month(),updated_at = NOW() WHERE id = $1 RETURNING quota_used::double precision, updated_at,quota_period,allowed_group_ids`,
		target.ID,
	).Scan(&quotaUsed, &target.UpdatedAt, &target.QuotaPeriod, pq.Array(&target.AllowedGroupIDs)); err != nil {
		return nil, fmt.Errorf("reset member quota_used: %w", err)
	}
	target.QuotaLimit = &quotaLimit
	target.QuotaUsed = &quotaUsed
	if invitedBy.Valid {
		v := invitedBy.Int64
		target.InvitedBy = &v
	}

	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "quota_reset", targetUserID, target.ID, service.TeamEventDetails{Period: target.QuotaPeriod}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit reset member quota: %w", err)
	}
	return &target, nil
}

func (r *teamRepository) RemoveMemberAtomic(
	ctx context.Context,
	teamID, actorUserID, targetUserID int64,
	deactivateHook service.TeamTxHook,
) error {
	if r == nil || r.db == nil {
		return errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin remove member tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedTeamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&lockedTeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		return fmt.Errorf("lock team for remove member: %w", err)
	}

	var actorRole, actorStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&actorRole, &actorStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotMember
		}
		return fmt.Errorf("lock actor for remove member: %w", err)
	}
	if actorStatus != service.TeamMemberStatusActive {
		return service.ErrTeamNotMember
	}
	if actorRole != service.TeamRoleOwner && actorRole != service.TeamRoleAdmin {
		return service.ErrTeamForbidden
	}

	var targetID int64
	var targetRole string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, role FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, targetUserID,
	).Scan(&targetID, &targetRole); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotMember
		}
		return fmt.Errorf("lock target for remove member: %w", err)
	}
	if targetRole == service.TeamRoleOwner {
		return service.ErrTeamForbidden
	}
	if actorRole == service.TeamRoleAdmin && targetRole != service.TeamRoleMember {
		return service.ErrTeamForbidden
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_members
		    SET status = $1,
		        deleted_at = NOW(),
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL`,
		service.TeamMemberStatusRemoved, targetID,
	); err != nil {
		return fmt.Errorf("soft remove team member: %w", err)
	}

	if err := revokePendingInvitationsByInviterTx(ctx, tx, teamID, targetUserID); err != nil {
		return err
	}

	if deactivateHook != nil {
		if err := deactivateHook(ctx, tx); err != nil {
			return fmt.Errorf("remove member hook: %w", err)
		}
	}

	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "member_removed", targetUserID, targetID, service.TeamEventDetails{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit remove member: %w", err)
	}
	return nil
}

func (r *teamRepository) LeaveTeamAtomic(
	ctx context.Context,
	teamID, userID int64,
	deactivateHook service.TeamTxHook,
) error {
	if r == nil || r.db == nil {
		return errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin leave team tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedTeamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&lockedTeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		return fmt.Errorf("lock team for leave: %w", err)
	}

	var memberID int64
	var role, status string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, userID,
	).Scan(&memberID, &role, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotMember
		}
		return fmt.Errorf("lock member for leave: %w", err)
	}
	if role == service.TeamRoleOwner {
		return service.ErrTeamOwnerCannotLeave
	}
	if status != service.TeamMemberStatusActive {
		return service.ErrTeamNotMember
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_members
		    SET status = $1,
		        deleted_at = NOW(),
		        updated_at = NOW()
		  WHERE id = $2 AND deleted_at IS NULL`,
		service.TeamMemberStatusRemoved, memberID,
	); err != nil {
		return fmt.Errorf("mark member removed on leave: %w", err)
	}

	if err := revokePendingInvitationsByInviterTx(ctx, tx, teamID, userID); err != nil {
		return err
	}

	if deactivateHook != nil {
		if err := deactivateHook(ctx, tx); err != nil {
			return fmt.Errorf("leave team hook: %w", err)
		}
	}

	if err := writeTeamActivity(ctx, tx, teamID, userID, "member_left", userID, memberID, service.TeamEventDetails{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit leave team: %w", err)
	}
	return nil
}

func (r *teamRepository) TransferOwnershipAtomic(ctx context.Context, teamID, currentOwnerID, targetUserID int64) (*service.Team, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	if currentOwnerID == targetUserID {
		return nil, service.ErrTeamInvalidInput
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin transfer ownership tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, teamBalanceWithdrawLockKey(teamID)); err != nil {
		return nil, fmt.Errorf("lock team transfer ownership settlement gate: %w", err)
	}

	team, err := scanTeamRow(tx.QueryRowContext(ctx,
		`SELECT `+teamSelectColumns+` FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	))
	if err != nil {
		if errors.Is(err, service.ErrTeamNotFound) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for transfer ownership: %w", err)
	}
	if team.OwnerUserID != currentOwnerID {
		return nil, service.ErrTeamForbidden
	}
	if team.Status != service.TeamStatusActive {
		return nil, service.ErrTeamDisabled
	}
	if !teamTrunc8(decimal.NewFromFloat(team.FrozenBalance)).IsZero() {
		return nil, service.ErrTeamFrozenBalanceNonZero
	}
	if !teamTrunc8(decimal.NewFromFloat(team.Balance)).IsZero() {
		return nil, service.ErrTeamTransferRequiresZeroBalance
	}
	if err := ensureNoUnsettledTeamBillingTx(ctx, tx, teamID); err != nil {
		return nil, err
	}

	var curMemberID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = $3 AND status = $4 AND deleted_at IS NULL FOR UPDATE`,
		teamID, currentOwnerID, service.TeamRoleOwner, service.TeamMemberStatusActive,
	).Scan(&curMemberID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamForbidden
		}
		return nil, fmt.Errorf("lock current owner member: %w", err)
	}

	var targetMemberID int64
	var targetStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, targetUserID,
	).Scan(&targetMemberID, &targetStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("lock target member for transfer: %w", err)
	}
	if targetStatus != service.TeamMemberStatusActive {
		return nil, service.ErrTeamNotMember
	}

	var targetUserStatus string
	var targetSubsite sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT status, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		targetUserID,
	).Scan(&targetUserStatus, &targetSubsite); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("lock target user for transfer: %w", err)
	}
	if targetUserStatus != service.StatusActive {
		return nil, service.ErrTeamNotMember
	}
	var targetSubsitePtr *int64
	if targetSubsite.Valid {
		v := targetSubsite.Int64
		targetSubsitePtr = &v
	}
	if !int64PtrEqual(team.SubsiteID, targetSubsitePtr) {
		return nil, service.ErrTeamSubsiteMismatch
	}

	var ownedCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM teams WHERE owner_user_id = $1 AND deleted_at IS NULL`,
		targetUserID,
	).Scan(&ownedCount); err != nil {
		return nil, fmt.Errorf("count target owned teams for transfer: %w", err)
	}
	if ownedCount >= service.TeamDefaultMaxOwnedTeams {
		return nil, service.ErrTeamLimitReached
	}

	// Demote current owner BEFORE promoting new owner to satisfy uq_team_members_owner.
	if _, err := tx.ExecContext(ctx,
		`UPDATE team_members SET role = $1, updated_at = NOW() WHERE id = $2`,
		service.TeamRoleAdmin, curMemberID,
	); err != nil {
		return nil, fmt.Errorf("demote current owner: %w", err)
	}

	if err := revokePendingAdminInvitationsByInviterTx(ctx, tx, teamID, currentOwnerID); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_members SET role = $1, updated_at = NOW() WHERE id = $2`,
		service.TeamRoleOwner, targetMemberID,
	); err != nil {
		return nil, fmt.Errorf("promote new owner: %w", err)
	}

	updated, err := scanTeamRow(tx.QueryRowContext(ctx,
		`UPDATE teams SET owner_user_id = $1, updated_at = NOW() WHERE id = $2 AND deleted_at IS NULL RETURNING `+teamSelectColumns,
		targetUserID, teamID,
	))
	if err != nil {
		return nil, fmt.Errorf("update team owner_user_id: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, currentOwnerID, "ownership_transferred", targetUserID, targetMemberID, service.TeamEventDetails{}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit transfer ownership: %w", err)
	}
	return updated, nil
}

func (r *teamRepository) CreateInvitationAtomic(ctx context.Context, input service.TeamCreateInvitationInput) (*service.TeamInvitation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create invitation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	team, err := scanTeamRow(tx.QueryRowContext(ctx,
		`SELECT `+teamSelectColumns+` FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		input.TeamID,
	))
	if err != nil {
		if errors.Is(err, service.ErrTeamNotFound) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for invitation: %w", err)
	}
	if team.Status != service.TeamStatusActive {
		return nil, service.ErrTeamDisabled
	}

	var inviterRole, inviterStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		input.TeamID, input.InviterUserID,
	).Scan(&inviterRole, &inviterStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamNotMember
		}
		return nil, fmt.Errorf("lock inviter member: %w", err)
	}
	if inviterStatus != service.TeamMemberStatusActive {
		return nil, service.ErrTeamNotMember
	}
	if inviterRole != service.TeamRoleOwner && inviterRole != service.TeamRoleAdmin {
		return nil, service.ErrTeamForbidden
	}
	if input.Role != service.TeamRoleAdmin && input.Role != service.TeamRoleMember {
		return nil, service.ErrTeamInvalidInput
	}
	if input.Role == service.TeamRoleAdmin && inviterRole != service.TeamRoleOwner {
		return nil, service.ErrTeamForbidden
	}

	if input.Role == service.TeamRoleAdmin && input.InviteType != service.TeamInviteTypeDirect {
		return nil, service.ErrTeamForbidden
	}
	if err := validateTeamGroupList(ctx, tx, input.AllowedGroupIDs); err != nil {
		return nil, err
	}
	if input.QuotaPeriod == "" {
		input.QuotaPeriod = service.TeamQuotaLifetime
	}
	var pendingCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*)
		   FROM team_invitations
		  WHERE team_id = $1
		    AND status = $2
		    AND expires_at > NOW()
		    AND used_count < max_uses`,
		input.TeamID, service.TeamInviteStatusPending,
	).Scan(&pendingCount); err != nil {
		return nil, fmt.Errorf("count pending team invitations: %w", err)
	}
	if pendingCount >= service.TeamMaxPendingInvitations {
		return nil, service.ErrTeamPendingInvitationsLimit
	}

	var resolvedInviteeID sql.NullInt64
	inviteeEmail := strings.TrimSpace(input.InviteeEmail)
	if input.InviteType == service.TeamInviteTypeDirect {
		if input.InviteeUserID != nil && *input.InviteeUserID > 0 {
			var uStatus string
			var uSubsite sql.NullInt64
			if err := tx.QueryRowContext(ctx,
				`SELECT status, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL`,
				*input.InviteeUserID,
			).Scan(&uStatus, &uSubsite); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, service.ErrTeamInviteeUnavailable
				}
				return nil, fmt.Errorf("load invitee user: %w", err)
			}
			var uSubsitePtr *int64
			if uSubsite.Valid {
				v := uSubsite.Int64
				uSubsitePtr = &v
			}
			// Return a uniform error for inactive or cross-subsite users so callers
			// cannot enumerate user status or tenant membership via UID probing.
			if uStatus != service.StatusActive || !int64PtrEqual(team.SubsiteID, uSubsitePtr) {
				return nil, service.ErrTeamInviteeUnavailable
			}
			resolvedInviteeID = sql.NullInt64{Int64: *input.InviteeUserID, Valid: true}
			// Never copy or echo another user's email from users table into invitation DTOs.
			inviteeEmail = ""

			var existingID int64
			if err := tx.QueryRowContext(ctx,
				`SELECT id FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL`,
				input.TeamID, resolvedInviteeID.Int64,
			).Scan(&existingID); err == nil {
				return nil, service.ErrTeamAlreadyMember
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("check existing team member: %w", err)
			}
		} else if inviteeEmail != "" {
			// Only check whether this email already belongs to a member of THIS team;
			// do not resolve arbitrary global users or leak cross-site existence/UIDs.
			var existingID int64
			if err := tx.QueryRowContext(ctx,
				`SELECT tm.id
				   FROM team_members tm
				   INNER JOIN users u ON u.id = tm.user_id
				  WHERE tm.team_id = $1
				    AND tm.deleted_at IS NULL
				    AND u.deleted_at IS NULL
				    AND LOWER(u.email) = LOWER($2)
				  LIMIT 1`,
				input.TeamID, inviteeEmail,
			).Scan(&existingID); err == nil {
				return nil, service.ErrTeamAlreadyMember
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("check existing team member by email: %w", err)
			}
		}
	}

	delivery := "not_requested"
	if input.SendEmail && input.InviteType == service.TeamInviteTypeDirect && inviteeEmail != "" {
		// Serialize sends per inviter across teams. Suppression does not disclose site accounts.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('team-mail:' || $1::bigint::text, 0))`, input.InviterUserID); err != nil {
			return nil, err
		}
		var limited bool
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) >= 20 OR COUNT(*) FILTER(WHERE lower(invitee_email)=lower($2)
		    AND created_at>now()-interval '5 minutes')>0 FROM team_invitations WHERE inviter_user_id=$1
		    AND delivery_status<>'not_requested' AND created_at>now()-interval '1 hour'`, input.InviterUserID, inviteeEmail).Scan(&limited); err != nil {
			return nil, err
		}
		delivery = "queued"
		if limited {
			delivery = "limited"
		}
	}
	var inv service.TeamInvitation
	var inviterUID, inviteeUID sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO team_invitations (
			team_id, inviter_user_id, invitee_user_id, invitee_email,
			invite_type, role, token_hash, token_prefix, max_uses, used_count, status, expires_at,quota_limit,quota_period,allowed_group_ids,delivery_status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 0, $10, $11,$12,$13,$14,$15)
		RETURNING id, team_id, inviter_user_id, invitee_user_id, invitee_email,
		          invite_type, role, token_prefix, max_uses, used_count, status, expires_at, created_at, updated_at,quota_limit,quota_period,allowed_group_ids,delivery_status`,
		input.TeamID, input.InviterUserID, resolvedInviteeID, inviteeEmail,
		input.InviteType, input.Role, input.TokenHash, input.TokenPrefix,
		input.MaxUses, service.TeamInviteStatusPending, input.ExpiresAt, input.QuotaLimit.StringFixed(8), input.QuotaPeriod, pq.Array(append([]int64{}, input.AllowedGroupIDs...)), delivery,
	).Scan(
		&inv.ID, &inv.TeamID, &inviterUID, &inviteeUID, &inv.InviteeEmail,
		&inv.InviteType, &inv.Role, &inv.TokenPrefix, &inv.MaxUses, &inv.UsedCount,
		&inv.Status, &inv.ExpiresAt, &inv.CreatedAt, &inv.UpdatedAt, &inv.QuotaLimit, &inv.QuotaPeriod, pq.Array(&inv.AllowedGroupIDs), &inv.DeliveryStatus,
	); err != nil {
		return nil, fmt.Errorf("insert team invitation: %w", err)
	}
	if inviterUID.Valid {
		inv.InviterUserID = inviterUID.Int64
	}
	if inviteeUID.Valid {
		v := inviteeUID.Int64
		inv.InviteeUserID = &v
	}

	if err := writeTeamActivity(ctx, tx, input.TeamID, input.InviterUserID, "invitation_created", 0, inv.ID, service.TeamEventDetails{Role: inv.Role, Period: inv.QuotaPeriod, Quota: &inv.QuotaLimit, GroupIDs: &inv.AllowedGroupIDs}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create invitation: %w", err)
	}
	return &inv, nil
}

func (r *teamRepository) ListTeamInvitations(
	ctx context.Context,
	teamID int64,
	params pagination.PaginationParams,
) ([]service.TeamInvitation, *pagination.PaginationResult, error) {
	page, pageSize := normalizeTeamPagination(params)
	if r == nil || r.db == nil || teamID <= 0 {
		return []service.TeamInvitation{}, &pagination.PaginationResult{Page: page, PageSize: pageSize}, nil
	}
	var total int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_invitations WHERE team_id = $1`,
		teamID,
	).Scan(&total); err != nil {
		return nil, nil, fmt.Errorf("count team invitations: %w", err)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT i.id, i.team_id, t.name, i.inviter_user_id, COALESCE(u.username, ''),
		        i.invitee_user_id, i.invitee_email, i.invite_type, i.role, i.token_prefix,
		        i.max_uses, i.used_count, i.status, i.expires_at, i.accepted_by, i.accepted_at,
		        i.created_at, i.updated_at,i.quota_limit,i.quota_period,i.allowed_group_ids,
		        CASE WHEN i.delivery_status='queued' AND i.created_at<now()-interval '5 minutes' THEN 'unknown' ELSE i.delivery_status END
		   FROM team_invitations i
		   INNER JOIN teams t ON t.id = i.team_id
		   LEFT JOIN users u ON u.id = i.inviter_user_id
		  WHERE i.team_id = $1
		  ORDER BY i.created_at DESC, i.id DESC
		  LIMIT $2 OFFSET $3`,
		teamID, params.Limit(), params.Offset(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("list team invitations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.TeamInvitation, 0)
	for rows.Next() {
		var inv service.TeamInvitation
		var inviterUID, inviteeUID, acceptedBy sql.NullInt64
		var acceptedAt sql.NullTime
		if err := rows.Scan(
			&inv.ID, &inv.TeamID, &inv.TeamName, &inviterUID, &inv.InviterName,
			&inviteeUID, &inv.InviteeEmail, &inv.InviteType, &inv.Role, &inv.TokenPrefix,
			&inv.MaxUses, &inv.UsedCount, &inv.Status, &inv.ExpiresAt, &acceptedBy, &acceptedAt,
			&inv.CreatedAt, &inv.UpdatedAt, &inv.QuotaLimit, &inv.QuotaPeriod, pq.Array(&inv.AllowedGroupIDs), &inv.DeliveryStatus,
		); err != nil {
			return nil, nil, fmt.Errorf("scan team invitation: %w", err)
		}
		if inviterUID.Valid {
			inv.InviterUserID = inviterUID.Int64
		}
		if inviteeUID.Valid {
			v := inviteeUID.Int64
			inv.InviteeUserID = &v
		}
		if acceptedBy.Valid {
			v := acceptedBy.Int64
			inv.AcceptedBy = &v
		}
		if acceptedAt.Valid {
			tm := acceptedAt.Time
			inv.AcceptedAt = &tm
		}
		items = append(items, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate team invitations: %w", err)
	}

	pages := 0
	if pageSize > 0 {
		pages = int((total + int64(pageSize) - 1) / int64(pageSize))
	}
	return items, &pagination.PaginationResult{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Pages:    pages,
	}, nil
}

func (r *teamRepository) RevokeInvitationAtomic(ctx context.Context, teamID, actorUserID, inviteID int64) error {
	if r == nil || r.db == nil {
		return errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin revoke invitation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var lockedTeamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	).Scan(&lockedTeamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		return fmt.Errorf("lock team for revoke invitation: %w", err)
	}

	var actorRole, actorStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, actorUserID,
	).Scan(&actorRole, &actorStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotMember
		}
		return fmt.Errorf("lock actor for revoke invitation: %w", err)
	}
	if actorStatus != service.TeamMemberStatusActive {
		return service.ErrTeamNotMember
	}
	if actorRole != service.TeamRoleOwner && actorRole != service.TeamRoleAdmin {
		return service.ErrTeamForbidden
	}

	var inviteRole, status string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_invitations WHERE id = $1 AND team_id = $2 FOR UPDATE`,
		inviteID, teamID,
	).Scan(&inviteRole, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamInvitationNotFound
		}
		return fmt.Errorf("lock invitation for revoke: %w", err)
	}
	if inviteRole == service.TeamRoleAdmin && actorRole != service.TeamRoleOwner {
		return service.ErrTeamForbidden
	}
	if status != service.TeamInviteStatusPending {
		return service.ErrTeamInvitationInvalid
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations SET status = $1, updated_at = NOW() WHERE id = $2`,
		service.TeamInviteStatusRevoked, inviteID,
	); err != nil {
		return fmt.Errorf("update invitation status revoked: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, actorUserID, "invitation_revoked", 0, inviteID, service.TeamEventDetails{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit revoke invitation: %w", err)
	}
	return nil
}

func (r *teamRepository) ListMyInvitations(ctx context.Context, userID int64, userEmail string) ([]service.TeamInvitation, error) {
	if r == nil || r.db == nil || userID <= 0 {
		return []service.TeamInvitation{}, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT i.id, i.team_id, t.name, i.inviter_user_id, COALESCE(u.username, ''),
		        i.invitee_user_id, i.invitee_email, i.invite_type, i.role, i.token_prefix,
		        i.max_uses, i.used_count, i.status, i.expires_at, i.created_at, i.updated_at,i.quota_limit,i.quota_period,i.allowed_group_ids,i.delivery_status
		   FROM team_invitations i
		   INNER JOIN teams t ON t.id = i.team_id AND t.deleted_at IS NULL AND t.status = 'active'
		   INNER JOIN users viewer ON viewer.id = $1 AND viewer.deleted_at IS NULL
		   LEFT JOIN users u ON u.id = i.inviter_user_id
		  WHERE i.status = 'pending'
		    AND i.invite_type = 'direct'
		    AND i.expires_at > NOW()
		    AND i.used_count < i.max_uses
		    AND t.subsite_id IS NOT DISTINCT FROM viewer.subsite_id
		    AND (i.invitee_user_id = $1 OR ($2 <> '' AND i.invitee_user_id IS NULL AND LOWER(i.invitee_email) = LOWER($2)))
		  ORDER BY i.created_at DESC, i.id DESC`,
		userID, strings.TrimSpace(userEmail),
	)
	if err != nil {
		return nil, fmt.Errorf("list my invitations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.TeamInvitation, 0)
	for rows.Next() {
		var inv service.TeamInvitation
		var inviterUID, inviteeUID sql.NullInt64
		if err := rows.Scan(
			&inv.ID, &inv.TeamID, &inv.TeamName, &inviterUID, &inv.InviterName,
			&inviteeUID, &inv.InviteeEmail, &inv.InviteType, &inv.Role, &inv.TokenPrefix,
			&inv.MaxUses, &inv.UsedCount, &inv.Status, &inv.ExpiresAt, &inv.CreatedAt, &inv.UpdatedAt, &inv.QuotaLimit, &inv.QuotaPeriod, pq.Array(&inv.AllowedGroupIDs), &inv.DeliveryStatus,
		); err != nil {
			return nil, fmt.Errorf("scan my invitation: %w", err)
		}
		if inviterUID.Valid {
			inv.InviterUserID = inviterUID.Int64
		}
		if inviteeUID.Valid {
			v := inviteeUID.Int64
			inv.InviteeUserID = &v
		}
		items = append(items, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate my invitations: %w", err)
	}
	return items, nil
}

func (r *teamRepository) GetInvitationPreviewByTokenHash(ctx context.Context, tokenHash string, viewerUserID int64) (*service.TeamInvitationPreview, error) {
	if r == nil || r.db == nil || tokenHash == "" {
		return nil, service.ErrTeamInvitationNotFound
	}
	var p service.TeamInvitationPreview
	var status string
	var maxUses, usedCount int
	var teamDeletedAt sql.NullTime
	var teamSubsite sql.NullInt64
	var inviteeUID sql.NullInt64
	var inviteeEmail string
	var inviterRole, inviterStatus sql.NullString
	var alreadyAccepted bool
	err := r.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.description, t.status, t.deleted_at, t.subsite_id,
		        i.role, i.invite_type, COALESCE(NULLIF(u.username, ''), 'Team Admin'),
		        i.expires_at, i.status, i.max_uses, i.used_count, i.invitee_user_id, i.invitee_email,
		        invm.role, invm.status,i.quota_limit,i.quota_period,i.allowed_group_ids, EXISTS(SELECT 1 FROM team_invitation_acceptances a WHERE a.invitation_id=i.id AND a.user_id=$2)
		   FROM team_invitations i
		   INNER JOIN teams t ON t.id = i.team_id
		   LEFT JOIN users u ON u.id = i.inviter_user_id
		   LEFT JOIN team_members invm ON invm.team_id = i.team_id AND invm.user_id = i.inviter_user_id AND invm.deleted_at IS NULL
		  WHERE i.token_hash = $1`,
		tokenHash, viewerUserID,
	).Scan(
		&p.TeamID, &p.TeamName, &p.TeamDescription, &p.TeamStatus, &teamDeletedAt, &teamSubsite,
		&p.Role, &p.InviteType, &p.InviterName,
		&p.ExpiresAt, &status, &maxUses, &usedCount, &inviteeUID, &inviteeEmail,
		&inviterRole, &inviterStatus, &p.QuotaLimit, &p.QuotaPeriod, pq.Array(&p.AllowedGroupIDs), &alreadyAccepted,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamInvitationNotFound
		}
		return nil, fmt.Errorf("preview invitation: %w", err)
	}

	p.Valid = true
	switch {
	case teamDeletedAt.Valid:
		p.Valid = false
		p.InvalidReason = "TEAM_NOT_FOUND"
	case p.TeamStatus != service.TeamStatusActive:
		p.Valid = false
		p.InvalidReason = "TEAM_DISABLED"
	case status != service.TeamInviteStatusPending:
		p.Valid = false
		p.InvalidReason = "INVITATION_" + strings.ToUpper(status)
	case !p.ExpiresAt.After(time.Now()):
		p.Valid = false
		p.InvalidReason = "INVITATION_EXPIRED"
	case alreadyAccepted:
		p.Valid = false
		p.InvalidReason = "INVITATION_ACCEPTED"
	case usedCount >= maxUses:
		p.Valid = false
		p.InvalidReason = "INVITATION_MAX_USES_REACHED"
	case !inviterRole.Valid || !inviterStatus.Valid || inviterStatus.String != service.TeamMemberStatusActive:
		p.Valid = false
		p.InvalidReason = "INVITATION_REVOKED"
	case p.Role == service.TeamRoleAdmin && inviterRole.String != service.TeamRoleOwner:
		p.Valid = false
		p.InvalidReason = "INVITATION_REVOKED"
	case p.Role == service.TeamRoleMember && inviterRole.String != service.TeamRoleOwner && inviterRole.String != service.TeamRoleAdmin:
		p.Valid = false
		p.InvalidReason = "INVITATION_REVOKED"
	}

	if viewerUserID > 0 {
		var memberID int64
		if err := r.db.QueryRowContext(ctx,
			`SELECT id FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL`,
			p.TeamID, viewerUserID,
		).Scan(&memberID); err == nil {
			p.AlreadyMember = true
		}
		if p.Valid {
			var viewerEmail string
			var viewerSubsite sql.NullInt64
			if err := r.db.QueryRowContext(ctx,
				`SELECT email, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL`,
				viewerUserID,
			).Scan(&viewerEmail, &viewerSubsite); err == nil {
				var tSub, vSub *int64
				if teamSubsite.Valid {
					v := teamSubsite.Int64
					tSub = &v
				}
				if viewerSubsite.Valid {
					v := viewerSubsite.Int64
					vSub = &v
				}
				if !int64PtrEqual(tSub, vSub) {
					p.Valid = false
					p.InvalidReason = "TEAM_SITE_MISMATCH"
				} else if p.InviteType == service.TeamInviteTypeDirect {
					if inviteeUID.Valid && inviteeUID.Int64 != viewerUserID {
						p.Valid = false
						p.InvalidReason = "TEAM_INVITATION_WRONG_TARGET"
					} else if !inviteeUID.Valid && inviteeEmail != "" && !strings.EqualFold(inviteeEmail, viewerEmail) {
						p.Valid = false
						p.InvalidReason = "TEAM_INVITATION_WRONG_TARGET"
					}
				}
			}
		}
	}

	return &p, nil
}

func (r *teamRepository) AcceptInvitationByTokenHashAtomic(ctx context.Context, tokenHash string, userID int64) (*service.TeamMember, error) {
	return r.acceptInvitationAtomic(ctx, `WHERE token_hash = $1`, tokenHash, userID, false)
}

func (r *teamRepository) AcceptInvitationByIDAtomic(ctx context.Context, inviteID, userID int64) (*service.TeamMember, error) {
	return r.acceptInvitationAtomic(ctx, `WHERE id = $1`, inviteID, userID, true)
}

func (r *teamRepository) acceptInvitationAtomic(ctx context.Context, whereClause string, arg any, userID int64, directOnly bool) (*service.TeamMember, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin accept invitation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Look up team_id first without locking so we acquire teams -> team_invitations
	// in the global lock order and avoid deadlocks with concurrent team mutations.
	var teamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT team_id FROM team_invitations `+whereClause,
		arg,
	).Scan(&teamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamInvitationNotFound
		}
		return nil, fmt.Errorf("lookup invitation team for accept: %w", err)
	}

	// Lock team -> invitation -> member check -> user to match global lock ordering.
	team, err := scanTeamRow(tx.QueryRowContext(ctx,
		`SELECT `+teamSelectColumns+` FROM teams WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		teamID,
	))
	if err != nil {
		if errors.Is(err, service.ErrTeamNotFound) {
			return nil, service.ErrTeamNotFound
		}
		return nil, fmt.Errorf("lock team for accept invitation: %w", err)
	}
	if team.Status != service.TeamStatusActive {
		return nil, service.ErrTeamDisabled
	}

	var invID, lockedTeamID int64
	var inviterUID, inviteeUID sql.NullInt64
	var inviteeEmail, inviteType, role, invStatus string
	var maxUses, usedCount int
	var expiresAt time.Time
	query := `SELECT id, team_id, inviter_user_id, invitee_user_id, invitee_email,
	                 invite_type, role, max_uses, used_count, status, expires_at
	            FROM team_invitations ` + whereClause + ` FOR UPDATE`
	if err := tx.QueryRowContext(ctx, query, arg).Scan(
		&invID, &lockedTeamID, &inviterUID, &inviteeUID, &inviteeEmail,
		&inviteType, &role, &maxUses, &usedCount, &invStatus, &expiresAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamInvitationNotFound
		}
		return nil, fmt.Errorf("lock invitation for accept: %w", err)
	}
	if lockedTeamID != team.ID {
		return nil, service.ErrTeamInvitationNotFound
	}
	if directOnly && inviteType != service.TeamInviteTypeDirect {
		return nil, service.ErrTeamInvitationInvalid
	}

	if invStatus != service.TeamInviteStatusPending || usedCount >= maxUses || !expiresAt.After(time.Now()) {
		return nil, service.ErrTeamInvitationInvalid
	}

	// Re-verify that the inviter still holds active authority for the granted role
	// so demoted/removed admins cannot leave usable backdoor invitations behind.
	if !inviterUID.Valid || inviterUID.Int64 <= 0 {
		return nil, service.ErrTeamInvitationInvalid
	}
	var inviterRole, inviterStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT role, status FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR SHARE`,
		teamID, inviterUID.Int64,
	).Scan(&inviterRole, &inviterStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamInvitationInvalid
		}
		return nil, fmt.Errorf("verify inviter membership on accept: %w", err)
	}
	if inviterStatus != service.TeamMemberStatusActive {
		return nil, service.ErrTeamInvitationInvalid
	}
	switch role {
	case service.TeamRoleAdmin:
		if inviterRole != service.TeamRoleOwner {
			return nil, service.ErrTeamInvitationInvalid
		}
	case service.TeamRoleMember:
		if inviterRole != service.TeamRoleOwner && inviterRole != service.TeamRoleAdmin {
			return nil, service.ErrTeamInvitationInvalid
		}
	default:
		return nil, service.ErrTeamInvitationInvalid
	}

	var existingMemberID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM team_members WHERE team_id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE`,
		teamID, userID,
	).Scan(&existingMemberID); err == nil {
		return nil, service.ErrTeamAlreadyMember
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check existing membership on accept: %w", err)
	}

	var userEmail, userUsername, userStatus string
	var userSubsite sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT email, username, status, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		userID,
	).Scan(&userEmail, &userUsername, &userStatus, &userSubsite); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		return nil, fmt.Errorf("lock invitee user on accept: %w", err)
	}
	if userStatus != service.StatusActive {
		return nil, service.ErrTeamForbidden
	}

	var userSubsitePtr *int64
	if userSubsite.Valid {
		v := userSubsite.Int64
		userSubsitePtr = &v
	}
	if !int64PtrEqual(team.SubsiteID, userSubsitePtr) {
		return nil, service.ErrTeamSubsiteMismatch
	}

	if inviteType == service.TeamInviteTypeDirect {
		if inviteeUID.Valid {
			if inviteeUID.Int64 != userID {
				return nil, service.ErrTeamInvitationWrongTarget
			}
		} else if inviteeEmail == "" || !strings.EqualFold(inviteeEmail, userEmail) {
			return nil, service.ErrTeamInvitationWrongTarget
		}
	}

	var activeMembers int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM team_members WHERE team_id = $1 AND status = $2 AND deleted_at IS NULL`,
		teamID, service.TeamMemberStatusActive,
	).Scan(&activeMembers); err != nil {
		return nil, fmt.Errorf("count active members on accept: %w", err)
	}
	if activeMembers >= team.MaxMembers {
		return nil, service.ErrTeamMemberLimitReached
	}

	var member service.TeamMember
	var quotaLimit, quotaUsed float64
	var invitedByOut sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO team_members (team_id, user_id, role, status, quota_limit, quota_used, invited_by, quota_period, allowed_group_ids)
		 SELECT $1,$2,$3,$4,quota_limit,0,$5,quota_period,allowed_group_ids FROM team_invitations WHERE id=$6
		 RETURNING id, team_id, user_id, role, status, quota_limit::double precision, quota_used::double precision, invited_by, joined_at, created_at, updated_at,quota_period,allowed_group_ids`,
		teamID, userID, role, service.TeamMemberStatusActive, inviterUID, invID,
	).Scan(
		&member.ID, &member.TeamID, &member.UserID, &member.Role, &member.Status,
		&quotaLimit, &quotaUsed, &invitedByOut, &member.JoinedAt, &member.CreatedAt, &member.UpdatedAt, &member.QuotaPeriod, pq.Array(&member.AllowedGroupIDs),
	); err != nil {
		if teamUniqueViolation(err) {
			return nil, service.ErrTeamAlreadyMember
		}
		return nil, fmt.Errorf("insert accepted team member: %w", err)
	}
	member.Email = userEmail
	member.Username = userUsername
	member.QuotaLimit = &quotaLimit
	member.QuotaUsed = &quotaUsed
	if invitedByOut.Valid {
		v := invitedByOut.Int64
		member.InvitedBy = &v
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO team_invitation_acceptances(invitation_id,user_id,member_id) VALUES($1,$2,$3)`, invID, userID, member.ID); err != nil {
		if teamUniqueViolation(err) {
			return nil, service.ErrTeamInvitationInvalid
		}
		return nil, err
	}
	newStatus := service.TeamInviteStatusPending
	if usedCount+1 >= maxUses {
		newStatus = service.TeamInviteStatusAccepted
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations
		    SET used_count = used_count + 1,
		        status = $1,
		        accepted_by = $2,
		        accepted_at = NOW(),
		        updated_at = NOW()
		  WHERE id = $3`,
		newStatus, userID, invID,
	); err != nil {
		return nil, fmt.Errorf("update invitation accepted: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, userID, "invitation_accepted", userID, invID, service.TeamEventDetails{Role: role, Period: member.QuotaPeriod, Quota: member.QuotaLimit, GroupIDs: &member.AllowedGroupIDs}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit accept invitation: %w", err)
	}
	return &member, nil
}

func (r *teamRepository) DeclineInvitationAtomic(ctx context.Context, inviteID, userID int64) error {
	if r == nil || r.db == nil {
		return errors.New("team repository unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin decline invitation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Look up team_id first without locking so we acquire teams -> team_invitations -> users
	// in global lock order and prevent cross-subsite users from declining foreign invitations.
	var teamID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT team_id FROM team_invitations WHERE id = $1`,
		inviteID,
	).Scan(&teamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamInvitationNotFound
		}
		return fmt.Errorf("lookup invitation team for decline: %w", err)
	}

	var teamSubsite sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT subsite_id FROM teams WHERE id = $1 AND deleted_at IS NULL FOR SHARE`,
		teamID,
	).Scan(&teamSubsite); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		return fmt.Errorf("lock team for decline invitation: %w", err)
	}

	var lockedTeamID int64
	var inviteeUID sql.NullInt64
	var inviteeEmail, inviteType, status string
	var expiresAt time.Time
	if err := tx.QueryRowContext(ctx,
		`SELECT team_id, invitee_user_id, invitee_email, invite_type, status, expires_at
		   FROM team_invitations
		  WHERE id = $1
		  FOR UPDATE`,
		inviteID,
	).Scan(&lockedTeamID, &inviteeUID, &inviteeEmail, &inviteType, &status, &expiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamInvitationNotFound
		}
		return fmt.Errorf("lock invitation for decline: %w", err)
	}
	if lockedTeamID != teamID || inviteType != service.TeamInviteTypeDirect || status != service.TeamInviteStatusPending || !expiresAt.After(time.Now()) {
		return service.ErrTeamInvitationInvalid
	}

	var userEmail string
	var userSubsite sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT email, subsite_id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		userID,
	).Scan(&userEmail, &userSubsite); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrUserNotFound
		}
		return fmt.Errorf("lock user for decline: %w", err)
	}
	var tSub, uSub *int64
	if teamSubsite.Valid {
		v := teamSubsite.Int64
		tSub = &v
	}
	if userSubsite.Valid {
		v := userSubsite.Int64
		uSub = &v
	}
	if !int64PtrEqual(tSub, uSub) {
		return service.ErrTeamInvitationWrongTarget
	}
	if inviteeUID.Valid {
		if inviteeUID.Int64 != userID {
			return service.ErrTeamInvitationWrongTarget
		}
	} else if inviteeEmail == "" || !strings.EqualFold(inviteeEmail, userEmail) {
		return service.ErrTeamInvitationWrongTarget
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE team_invitations SET status = $1, updated_at = NOW() WHERE id = $2`,
		service.TeamInviteStatusDeclined, inviteID,
	); err != nil {
		return fmt.Errorf("update invitation declined: %w", err)
	}

	if err := writeTeamActivity(ctx, tx, teamID, userID, "invitation_declined", 0, inviteID, service.TeamEventDetails{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit decline invitation: %w", err)
	}
	return nil
}

func (r *teamRepository) GetTeamUsageSummary(
	ctx context.Context,
	teamID int64,
	startDate, endDate time.Time,
	onlyUserID *int64,
) (*service.TeamUsageSummary, error) {
	if r == nil || r.db == nil || teamID <= 0 {
		return nil, service.ErrTeamNotFound
	}

	summary := &service.TeamUsageSummary{
		TeamID:    teamID,
		StartDate: startDate.Format("2006-01-02"),
		EndDate:   endDate.Format("2006-01-02"),
		Members:   make([]service.TeamMemberUsageItem, 0),
	}

	args := []any{teamID, summary.StartDate, summary.EndDate}
	userFilter := ""
	if onlyUserID != nil && *onlyUserID > 0 {
		userFilter = " AND d.user_id = $4"
		args = append(args, *onlyUserID)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT d.user_id,
		        COALESCE(u.username, ''),
		        COALESCE(u.email, ''),
		        COALESCE(tm.role, 'removed'),
		        COALESCE(tm.status, 'removed'),
		        COALESCE(SUM(d.requests), 0),
		        COALESCE(SUM(d.input_tokens), 0),
		        COALESCE(SUM(d.output_tokens), 0),
		        COALESCE(SUM(d.cache_tokens), 0),
		        COALESCE(SUM(d.total_cost), 0)::double precision,
		        COALESCE(SUM(d.actual_cost), 0)::double precision
		   FROM team_usage_daily d
		   LEFT JOIN users u ON u.id = d.user_id
		   LEFT JOIN team_members tm ON tm.team_id = d.team_id AND tm.user_id = d.user_id AND tm.deleted_at IS NULL
		  WHERE d.team_id = $1
		    AND d.bucket_date >= $2::date
		    AND d.bucket_date <= $3::date`+userFilter+`
		  GROUP BY d.user_id, u.username, u.email, tm.role, tm.status
		  ORDER BY COALESCE(SUM(d.actual_cost), 0) DESC, COALESCE(SUM(d.requests), 0) DESC, d.user_id ASC`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("query team usage summary: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var totalCostDec, actualCostDec decimal.Decimal
	for rows.Next() {
		var item service.TeamMemberUsageItem
		if err := rows.Scan(
			&item.UserID, &item.Username, &item.Email, &item.Role, &item.Status,
			&item.Requests, &item.InputTokens, &item.OutputTokens, &item.CacheTokens,
			&item.TotalCost, &item.ActualCost,
		); err != nil {
			return nil, fmt.Errorf("scan team usage member item: %w", err)
		}
		summary.Requests += item.Requests
		summary.InputTokens += item.InputTokens
		summary.OutputTokens += item.OutputTokens
		summary.CacheTokens += item.CacheTokens
		totalCostDec = totalCostDec.Add(decimal.NewFromFloat(item.TotalCost))
		actualCostDec = actualCostDec.Add(decimal.NewFromFloat(item.ActualCost))
		summary.Members = append(summary.Members, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team usage summary: %w", err)
	}

	summary.TotalCost, _ = teamTrunc8(totalCostDec).Float64()
	summary.ActualCost, _ = teamTrunc8(actualCostDec).Float64()
	return summary, nil
}

func (r *teamRepository) HasActiveOrFundedOwnedTeams(ctx context.Context, ownerUserID int64) (bool, error) {
	if r == nil || r.db == nil || ownerUserID <= 0 {
		return false, nil
	}
	var marker int
	err := r.db.QueryRowContext(ctx,
		`SELECT 1 FROM teams WHERE owner_user_id = $1 AND deleted_at IS NULL LIMIT 1`,
		ownerUserID,
	).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check owned teams for user: %w", err)
	}
	return true, nil
}

func teamUniqueViolation(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "23505"
}
