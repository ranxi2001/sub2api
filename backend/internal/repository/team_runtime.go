package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"math/rand/v2"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *apiKeyRepository) createTeamAPIKey(ctx context.Context, key *service.APIKey) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tc := tx.Client()
	rows, err := tc.QueryContext(ctx, `SELECT t.max_api_keys,t.allow_member_key_creation,m.role,m.allowed_group_ids,m.id FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL AND u.status='active' WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL AND t.subsite_id IS NOT DISTINCT FROM u.subsite_id FOR UPDATE OF t,m`, *key.TeamID, key.UserID)
	if err != nil {
		return err
	}
	var limit int
	var allow bool
	var role string
	var allowedGroups []int64
	var memberID int64
	if !rows.Next() {
		_ = rows.Close()
		return service.ErrTeamForbidden
	}
	err = rows.Scan(&limit, &allow, &role, pq.Array(&allowedGroups), &memberID)
	_ = rows.Close()
	if err != nil {
		return err
	}
	if !service.TeamGroupsAllowed(allowedGroups, key.ConfiguredGroupIDs()) {
		return service.ErrTeamForbidden
	}
	claimID := service.TeamClaimID(ctx)
	if role == service.TeamRoleMember && !allow && claimID == 0 {
		return service.ErrTeamForbidden
	}
	var count int
	cr, err := tc.QueryContext(ctx, "SELECT count(*) FROM api_keys WHERE team_id=$1 AND deleted_at IS NULL", *key.TeamID)
	if err != nil {
		return err
	}
	if !cr.Next() {
		_ = cr.Close()
		return service.ErrServiceUnavailable
	}
	err = cr.Scan(&count)
	_ = cr.Close()
	if err != nil {
		return err
	}
	if count >= limit {
		return service.ErrTeamLimitReached
	}
	saved, err := tc.APIKey.Create().SetUserID(key.UserID).SetTeamID(*key.TeamID).SetKey(key.Key).SetName(key.Name).SetStatus(key.Status).SetNillableGroupID(key.GroupID).SetQuota(key.Quota).SetConcurrencyLimit(key.ConcurrencyLimit).SetRateLimit5h(key.RateLimit5h).SetRateLimit1d(key.RateLimit1d).SetRateLimit7d(key.RateLimit7d).SetIPWhitelist(key.IPWhitelist).SetIPBlacklist(key.IPBlacklist).SetNillableExpiresAt(key.ExpiresAt).Save(ctx)
	if err != nil {
		return err
	}
	key.ID = saved.ID
	key.CreatedAt = saved.CreatedAt
	key.UpdatedAt = saved.UpdatedAt
	key.AllowLongContext = saved.AllowLongContext
	if len(key.GroupIDs) > 1 {
		if err = r.replaceExtraGroups(dbent.NewTxContext(ctx, tx), key); err != nil {
			return err
		}
	}
	if claimID != 0 {
		if len(key.ConfiguredGroupIDs()) != 1 || key.GroupID == nil {
			return service.ErrTeamForbidden
		}
		// This compare-and-set shares the Ent transaction with the secret hash.
		// Any claim conflict rolls back the newly inserted key as well.
		result, err := tc.ExecContext(ctx, `UPDATE team_access_requests SET status='claimed',key_id=$1,closed_at=now()
			WHERE id=$2 AND team_id=$3 AND member_id=$4 AND group_id=$5 AND kind='key'
			AND status='approved' AND expires_at>now() AND reviewer_id<>$6`, saved.ID, claimID, *key.TeamID, memberID, *key.GroupID, key.UserID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return service.ErrTeamAccessUnavailable
		}
	}
	action := "key_created"
	if claimID != 0 {
		action = "key_claimed"
	}
	if err := writeTeamActivity(ctx, tc, *key.TeamID, key.UserID, action, key.UserID, key.ID, service.TeamEventDetails{GroupIDs: &key.GroupIDs}); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *teamRepository) TeamBalance(ctx context.Context, id int64) (float64, error) {
	return r.GetTeamEffectiveBalance(ctx, id)
}
func (r *teamRepository) BeginRequest(ctx context.Context, id, user, key int64, lease string) error {
	// Include pool waits and backoff in one budget. Middleware forwards the
	// request context unchanged, so reserve response time for shorter callers.
	now := time.Now()
	budget := 23 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		remaining := deadline.Sub(now)
		budget = min(budget, remaining-min(100*time.Millisecond, remaining/10))
	}
	ctx, cancel := context.WithDeadline(ctx, now.Add(budget))
	defer cancel()
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := r.beginRequestAttempt(ctx, id, user, key, lease)
		// Only PostgreSQL-confirmed lock failures permit replay of the same lease.
		var state interface{ SQLState() string }
		if err == nil || attempt >= 12 || !errors.As(err, &state) || (state.SQLState() != "55P03" && state.SQLState() != "40P01") {
			return err
		}
		delay := 25 * time.Millisecond << min(attempt, 3)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay + rand.N(delay/2)):
		}
	}
}

func (r *teamRepository) beginRequestAttempt(ctx context.Context, id, user, key int64, lease string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '1500ms'`); err != nil {
		return err
	}
	var balance, used, limit, daily, dailyLimit, monthly, monthlyLimit float64
	err = tx.QueryRowContext(ctx, `SELECT t.balance,team_quota_used(m.quota_period,m.quota_month_start,m.quota_used),m.quota_limit,
 CASE WHEN t.daily_window_start>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.daily_usage_usd ELSE 0 END,COALESCE(t.daily_limit_usd,0),
 CASE WHEN t.monthly_window_start>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.monthly_usage_usd ELSE 0 END,COALESCE(t.monthly_limit_usd,0)
 FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL JOIN api_keys k ON k.team_id=t.id AND k.user_id=m.user_id AND k.id=$3 AND k.status='active' AND k.deleted_at IS NULL
 WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL `+teamAllowedKeySQL+` FOR UPDATE OF t,m`, id, user, key).Scan(&balance, &used, &limit, &daily, &dailyLimit, &monthly, &monthlyLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamForbidden
	}
	if err != nil {
		return err
	}
	if balance <= 0 {
		return service.ErrTeamInsufficientBalance
	}
	if limit > 0 && used >= limit || dailyLimit > 0 && daily >= dailyLimit || monthlyLimit > 0 && monthly >= monthlyLimit {
		return service.ErrAPIKeyQuotaExhausted
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO team_request_leases(id,team_id,user_id,api_key_id) VALUES($1,$2,$3,$4)", lease, id, user, key)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r *teamRepository) EndRequest(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM team_request_leases WHERE id=$1", id)
	return err
}

func applyTeamBilling(ctx context.Context, tx *sql.Tx, c *service.UsageBillingCommand, result *service.UsageBillingApplyResult) error {
	if c.TeamID == nil {
		return nil
	}
	var team int64
	// Scope is persisted and immutable; stale member status cannot redirect a completed debit.
	if err := tx.QueryRowContext(ctx, "SELECT team_id FROM api_keys WHERE id=$1 AND user_id=$2", c.APIKeyID, c.UserID).Scan(&team); err != nil {
		return err
	}
	if team != *c.TeamID || c.SubscriptionCost != 0 {
		return service.ErrUsageBillingRequestConflict
	}
	amount := c.BalanceCost
	var balance float64
	err := tx.QueryRowContext(ctx, `UPDATE teams SET balance=balance-$2,
 daily_usage_usd=(CASE WHEN daily_window_start>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN daily_usage_usd ELSE 0 END)+$2,
 monthly_usage_usd=(CASE WHEN monthly_window_start>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN monthly_usage_usd ELSE 0 END)+$2,
 daily_window_start=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC', monthly_window_start=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC',updated_at=now()
 WHERE id=$1 RETURNING balance`, team, amount).Scan(&balance)
	if err != nil {
		return err
	}
	result.NewBalance = &balance
	result.BalanceOverdrafted = balance < 0
	_, err = tx.ExecContext(ctx, "UPDATE team_members SET quota_used=team_quota_used(quota_period,quota_month_start,quota_used)+$3,quota_month_start=team_current_month(),updated_at=now() WHERE team_id=$1 AND user_id=$2 AND deleted_at IS NULL", team, c.UserID, amount)
	if err != nil {
		return err
	}
	at := c.PlatformUsageAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_usage_daily(team_id,user_id,bucket_date,requests,input_tokens,output_tokens,cache_tokens,total_cost,actual_cost) VALUES($1,$2,$3,1,$4,$5,$6,$7,$7)
 ON CONFLICT(team_id,user_id,bucket_date) DO UPDATE SET requests=team_usage_daily.requests+1,input_tokens=team_usage_daily.input_tokens+excluded.input_tokens,output_tokens=team_usage_daily.output_tokens+excluded.output_tokens,cache_tokens=team_usage_daily.cache_tokens+excluded.cache_tokens,total_cost=team_usage_daily.total_cost+excluded.total_cost,actual_cost=team_usage_daily.actual_cost+excluded.actual_cost,updated_at=now()`, team, c.UserID, at.UTC().Format("2006-01-02"), c.InputTokens, c.OutputTokens, c.CacheCreationTokens+c.CacheReadTokens, amount)
	return err
}

// Team batches retain per-command effects, so a later command could otherwise
// take its funding lock after an earlier key. Match team transfers (team,
// member, wallet) and regional funding (wallet, subscription, key).
func lockBatchFunding(ctx context.Context, tx *sql.Tx, user int64, cmds []*service.UsageBillingCommand, applied []bool) error {
	mixed := hasTeamBilling(cmds)
	var teams, subs, keys []int64
	var wallet bool
	for i, c := range cmds {
		if !applied[i] {
			continue
		}
		if c.TeamID != nil {
			teams = append(teams, *c.TeamID)
		} else if c.BalanceCost > 0 {
			wallet = true
		}
		if c.SubscriptionID != nil && c.SubscriptionCost > 0 {
			subs = append(subs, *c.SubscriptionID)
		}
		if mixed && (c.APIKeyQuotaCost > 0 || c.APIKeyRateLimitCost > 0) {
			keys = append(keys, c.APIKeyID)
		}
	}
	if len(teams) > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM teams WHERE id=ANY($1) ORDER BY id FOR NO KEY UPDATE`, pq.Array(teams)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT id FROM team_members WHERE team_id=ANY($1) AND user_id=$2 AND deleted_at IS NULL ORDER BY team_id FOR NO KEY UPDATE`, pq.Array(teams), user); err != nil {
			return err
		}
	}
	if wallet && (mixed || len(subs) > 0) {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, user); err != nil {
			return err
		}
	}
	if !mixed {
		return nil
	}
	if len(subs) > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM user_subscriptions WHERE id=ANY($1) ORDER BY id FOR NO KEY UPDATE`, pq.Array(subs)); err != nil {
			return err
		}
	}
	if len(keys) > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM api_keys WHERE id=ANY($1) ORDER BY id FOR NO KEY UPDATE`, pq.Array(keys)); err != nil {
			return err
		}
	}
	return nil
}

func hasTeamBilling(cmds []*service.UsageBillingCommand) bool {
	for _, c := range cmds {
		if c != nil && c.TeamID != nil {
			return true
		}
	}
	return false
}

func (r *apiKeyRepository) RotateTeamCredential(ctx context.Context, teamID, actor, keyID int64, stored string) error {
	return r.withTeamKeyMutation(ctx, teamID, actor, keyID, "key_rotated", nil, func(ctx context.Context, tc *dbent.Client) error {
		result, err := tc.ExecContext(ctx, `UPDATE api_keys SET key=$2,updated_at=now() WHERE id=$1 AND deleted_at IS NULL`, keyID, stored)
		return subsiteAffected(result, err)
	})
}

// Check the current membership and self-service switch under the same locks as
// the key change. A failed edit, deletion or rotation must not leave an event.
func (r *apiKeyRepository) withTeamKeyMutation(ctx context.Context, team, actor, key int64, action string, bindings []int64, mutate func(context.Context, *dbent.Client) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tc := tx.Client()
	rows, err := tc.QueryContext(ctx, `SELECT k.user_id,holder.allowed_group_ids,holder.status
		FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2
		JOIN api_keys k ON k.team_id=t.id AND k.id=$3 AND k.deleted_at IS NULL
		LEFT JOIN team_members holder ON holder.team_id=t.id AND holder.user_id=k.user_id AND holder.deleted_at IS NULL
		WHERE t.id=$1 AND t.deleted_at IS NULL AND t.status='active' AND m.deleted_at IS NULL AND m.status='active'
		AND (m.role IN ('owner','admin') OR (k.user_id=$2 AND t.allow_member_key_creation)) FOR UPDATE OF t,m,k`, team, actor, key)
	if err != nil {
		return err
	}
	if !rows.Next() {
		_ = rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		return service.ErrTeamForbidden
	}
	var user int64
	var groups []int64
	var status sql.NullString
	err = rows.Scan(&user, pq.Array(&groups), &status)
	_ = rows.Close()
	if err != nil {
		return err
	}
	if action != "key_deleted" && (status.String != service.TeamMemberStatusActive || bindings != nil && !service.TeamGroupsAllowed(groups, bindings)) {
		return service.ErrTeamForbidden
	}
	if err = mutate(dbent.NewTxContext(ctx, tx), tc); err != nil {
		return err
	}
	details := service.TeamEventDetails{}
	if bindings != nil {
		details.GroupIDs = &bindings
	}
	if err = writeTeamActivity(ctx, tc, team, actor, action, user, key, details); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *teamRepository) ReserveRequest(ctx context.Context, lease string, amount float64) error {
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return service.ErrTeamInvalidAmount
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var team, user, key int64
	// Lock the wallet first. The following statement sees the latest policy,
	// holds and reservations even when we waited for another writer to commit.
	err = tx.QueryRowContext(ctx, `SELECT l.team_id,l.user_id,l.api_key_id
		FROM team_request_leases l JOIN teams t ON t.id=l.team_id
		WHERE l.id=$1 FOR UPDATE OF t`, lease).Scan(&team, &user, &key)
	if err != nil {
		return err
	}
	if err = checkTeamReservation(ctx, tx, team, user, key, lease, amount, ""); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE team_request_leases SET reserved_amount=$2
		WHERE id=$1 AND team_id=$3 AND user_id=$4 AND api_key_id=$5`, lease, amount, team, user, key)
	if err = subsiteAffected(result, err); err != nil {
		return err
	}
	if err = checkLeaseQuota(ctx, tx, lease, true); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *teamRepository) BeginPersonalTransferLease(ctx context.Context, user int64, id string, origin service.PersonalLeaseOrigin) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var balance float64
	err = tx.QueryRowContext(ctx, `SELECT balance FROM users u WHERE u.id=$1 AND u.deleted_at IS NULL AND u.status='active'
 AND EXISTS(SELECT 1 FROM team_members m WHERE m.user_id=u.id AND m.status='active' AND m.deleted_at IS NULL)
 AND EXISTS(SELECT 1 FROM settings WHERE key='teams_enabled' AND value='true') FOR NO KEY UPDATE`, user).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO personal_transfer_leases
		(id,user_id,funding_state,origin_api_key_id,origin_client_request_id,origin_turn)
		VALUES ($1,$2,'active',NULLIF($3::bigint,0),$4,NULLIF($5::integer,0))`,
		id, user, origin.APIKeyID, origin.ClientRequestID, origin.Turn)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
func (r *teamRepository) EndPersonalTransferLease(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM personal_transfer_leases WHERE id=$1", id)
	return err
}
