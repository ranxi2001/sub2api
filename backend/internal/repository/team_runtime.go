package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *apiKeyRepository) createTeamAPIKey(ctx context.Context, key *service.APIKey) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tc := tx.Client()
	rows, err := tc.QueryContext(ctx, `SELECT t.max_api_keys,t.allow_member_key_creation,m.role FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL AND u.status='active' WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL AND t.subsite_id IS NOT DISTINCT FROM u.subsite_id FOR UPDATE OF t,m`, *key.TeamID, key.UserID)
	if err != nil {
		return err
	}
	var limit int
	var allow bool
	var role string
	if !rows.Next() {
		_ = rows.Close()
		return service.ErrTeamForbidden
	}
	err = rows.Scan(&limit, &allow, &role)
	_ = rows.Close()
	if err != nil {
		return err
	}
	if role == service.TeamRoleMember && !allow {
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
	return tx.Commit()
}
func (r *teamRepository) ListAPIKeys(ctx context.Context, id int64, user *int64) ([]service.APIKey, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,user_id,name,status,group_id,quota,quota_used,expires_at,created_at,rate_limit_5h,rate_limit_1d,rate_limit_7d,concurrency_limit FROM api_keys WHERE team_id=$1 AND ($2::bigint IS NULL OR user_id=$2) AND deleted_at IS NULL ORDER BY id DESC LIMIT 500`, id, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.APIKey{}
	for rows.Next() {
		k := service.APIKey{TeamID: &id}
		if err = rows.Scan(&k.ID, &k.UserID, &k.Name, &k.Status, &k.GroupID, &k.Quota, &k.QuotaUsed, &k.ExpiresAt, &k.CreatedAt, &k.RateLimit5h, &k.RateLimit1d, &k.RateLimit7d, &k.ConcurrencyLimit); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func (r *teamRepository) TeamBalance(ctx context.Context, id int64) (float64, error) {
	return r.GetTeamEffectiveBalance(ctx, id)
}
func (r *teamRepository) BeginRequest(ctx context.Context, id, user, key int64, lease string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var balance, used, limit, daily, dailyLimit, monthly, monthlyLimit float64
	err = tx.QueryRowContext(ctx, `SELECT t.balance,m.quota_used,m.quota_limit,
 CASE WHEN t.daily_window_start>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.daily_usage_usd ELSE 0 END,COALESCE(t.daily_limit_usd,0),
 CASE WHEN t.monthly_window_start>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.monthly_usage_usd ELSE 0 END,COALESCE(t.monthly_limit_usd,0)
 FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL JOIN api_keys k ON k.team_id=t.id AND k.user_id=m.user_id AND k.id=$3 AND k.status='active' AND k.deleted_at IS NULL
 WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL FOR UPDATE OF t,m`, id, user, key).Scan(&balance, &used, &limit, &daily, &dailyLimit, &monthly, &monthlyLimit)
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
	_, err = tx.ExecContext(ctx, "UPDATE team_members SET quota_used=quota_used+$3,updated_at=now() WHERE team_id=$1 AND user_id=$2 AND deleted_at IS NULL", team, c.UserID, amount)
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

func hasTeamBilling(cmds []*service.UsageBillingCommand) bool {
	for _, c := range cmds {
		if c != nil && c.TeamID != nil {
			return true
		}
	}
	return false
}

func (r *apiKeyRepository) RotateTeamCredential(ctx context.Context, teamID, actor, keyID int64, stored string) error {
	result, err := r.sql.ExecContext(ctx, `UPDATE api_keys k SET key=$4,updated_at=now() FROM team_members m,teams t WHERE k.id=$3 AND k.team_id=$1 AND k.deleted_at IS NULL AND t.id=k.team_id AND t.status='active' AND t.deleted_at IS NULL AND m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL AND (m.role IN ('owner','admin') OR (k.user_id=$2 AND t.allow_member_key_creation))`, teamID, actor, keyID, stored)
	return subsiteAffected(result, err)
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
	var team, user int64
	if err = tx.QueryRowContext(ctx, "SELECT team_id,user_id FROM team_request_leases WHERE id=$1", lease).Scan(&team, &user); err != nil {
		return err
	}
	var balance, frozen, quota, used, daily, dailyLimit, monthly, monthlyLimit float64
	err = tx.QueryRowContext(ctx, `SELECT t.balance,t.frozen_balance,m.quota_limit,m.quota_used,
 CASE WHEN t.daily_window_start>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.daily_usage_usd ELSE 0 END,COALESCE(t.daily_limit_usd,0),
 CASE WHEN t.monthly_window_start>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' THEN t.monthly_usage_usd ELSE 0 END,COALESCE(t.monthly_limit_usd,0)
 FROM teams t JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL FOR UPDATE OF t,m`, team, user).Scan(&balance, &frozen, &quota, &used, &daily, &dailyLimit, &monthly, &monthlyLimit)
	if err != nil {
		return err
	}
	var pending, memberPending, memberFrozen float64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(reserved_amount),0),COALESCE(sum(reserved_amount) FILTER(WHERE user_id=$2),0),
 (SELECT COALESCE(sum(hold_amount),0) FROM batch_image_money_holds WHERE team_id=$1 AND user_id=$2 AND state='held') FROM team_request_leases WHERE team_id=$1 AND id<>$3`, team, user, lease).Scan(&pending, &memberPending, &memberFrozen); err != nil {
		return err
	}
	if balance < pending+amount {
		return service.ErrTeamInsufficientBalance
	}
	if quota > 0 && used+memberPending+memberFrozen+amount > quota || dailyLimit > 0 && daily+pending+frozen+amount > dailyLimit || monthlyLimit > 0 && monthly+pending+frozen+amount > monthlyLimit {
		return service.ErrAPIKeyQuotaExhausted
	}
	result, err := tx.ExecContext(ctx, "UPDATE team_request_leases SET reserved_amount=$2 WHERE id=$1", lease, amount)
	if err = subsiteAffected(result, err); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *teamRepository) BeginPersonalTransferLease(ctx context.Context, user int64, id string) (bool, error) {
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
	if _, err = tx.ExecContext(ctx, "INSERT INTO personal_transfer_leases(id,user_id) VALUES($1,$2)", id, user); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
func (r *teamRepository) EndPersonalTransferLease(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM personal_transfer_leases WHERE id=$1", id)
	return err
}
