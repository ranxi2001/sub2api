package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func reserveCustomTaskFunding(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	var err error
	switch {
	case h.TeamID != nil:
		err = reserveCustomTaskTeam(ctx, tx, h)
	case h.SubscriptionID != nil:
		err = reserveCustomTaskSubscription(ctx, tx, h)
	default:
		err = reserveCustomTaskBalance(ctx, tx, h)
	}
	if err != nil {
		return err
	}
	return checkCustomTaskKeyFunding(ctx, tx, h)
}

func reserveCustomTaskBalance(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	var id int64
	// Lock before reading pending debits. The balance worker and team
	// transfer use the same wallet row to serialize their effects.
	err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active' FOR UPDATE`, h.UserID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUserNotFound
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `UPDATE users SET balance=balance-$2,frozen_balance=frozen_balance+$2,updated_at=now()
		WHERE id=$1 AND ($2::numeric=0 OR balance >= $2
		+ (SELECT coalesce(sum(amount_usd),0) FROM billing_balance_pending WHERE user_id=$1)
		+ (SELECT coalesce(sum(coalesce(reserved_amount,estimated_amount)),0) FROM personal_transfer_leases WHERE user_id=$1
		   AND NOT (id=$3 AND origin_api_key_id IS NOT DISTINCT FROM $4::bigint))) RETURNING id`,
		h.UserID, h.amount, h.FundingLeaseID, h.APIKeyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrInsufficientBalance
	}
	if err != nil {
		return err
	}
	return endCustomTaskPersonalLease(ctx, tx, h)
}

func endCustomTaskPersonalLease(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	if h.FundingLeaseID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM personal_transfer_leases WHERE id=$1 AND user_id=$2 AND origin_api_key_id=$3`,
		h.FundingLeaseID, h.UserID, h.APIKeyID)
	return err
}

func reserveCustomTaskTeam(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	var team int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM teams WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, *h.TeamID).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamForbidden
	}
	if err != nil {
		return err
	}
	if err := checkTeamReservation(ctx, tx, team, h.UserID, h.APIKeyID, h.FundingLeaseID, h.Amount, h.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE teams SET balance=balance-$2,frozen_balance=frozen_balance+$2,updated_at=now() WHERE id=$1`, team, h.amount); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM team_request_leases WHERE id=$1 AND team_id=$2 AND user_id=$3 AND api_key_id=$4`,
		h.FundingLeaseID, team, h.UserID, h.APIKeyID)
	return err
}

func checkCustomTaskKeyFunding(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	var key int64
	// Always acquire the funding row first, as the usage writer does. A
	// fresh statement after this lock observes competing committed holds.
	err := tx.QueryRowContext(ctx, `SELECT k.id FROM api_keys k
		WHERE k.id=$1 AND k.user_id=$2 AND k.team_id IS NOT DISTINCT FROM $3 AND k.status='active' AND k.deleted_at IS NULL
		AND (k.group_id IS NOT DISTINCT FROM $4 OR EXISTS(SELECT 1 FROM api_key_groups b WHERE b.api_key_id=k.id AND b.group_id=$4))
		FOR NO KEY UPDATE OF k`, h.APIKeyID, h.UserID, h.TeamID, h.GroupID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrAPIKeyNotFound
	}
	if err != nil {
		return err
	}

	var quotaOK, rate5hOK, rate1dOK, rate7dOK bool
	err = tx.QueryRowContext(ctx, `WITH held AS (
		SELECT coalesce(sum(amount),0) AS total FROM custom_api_task_holds WHERE api_key_id=$1 AND state='held'
	)
	SELECT (k.quota<=0 OR k.quota_used + h.total + coalesce((SELECT sum(delta) FROM api_key_quota_delta_ledger WHERE api_key_id=k.id AND NOT applied),0) <= k.quota),
		(k.rate_limit_5h<=0 OR CASE WHEN k.window_5h_start>now()-interval '5 hours' THEN k.usage_5h ELSE 0 END + h.total <= k.rate_limit_5h),
		(k.rate_limit_1d<=0 OR CASE WHEN k.window_1d_start>=$2 THEN k.usage_1d ELSE 0 END + h.total <= k.rate_limit_1d),
		(k.rate_limit_7d<=0 OR CASE WHEN k.window_7d_start>now()-interval '168 hours' THEN k.usage_7d ELSE 0 END + h.total <= k.rate_limit_7d)
	FROM api_keys k CROSS JOIN held h WHERE k.id=$1`, key, service.APIKeyDayStart(time.Now())).Scan(&quotaOK, &rate5hOK, &rate1dOK, &rate7dOK)
	if err != nil {
		return err
	}
	switch {
	case !quotaOK:
		return service.ErrAPIKeyQuotaExhausted
	case !rate5hOK:
		return service.ErrAPIKeyRateLimit5hExceeded
	case !rate1dOK:
		return service.ErrAPIKeyRateLimit1dExceeded
	case !rate7dOK:
		return service.ErrAPIKeyRateLimit7dExceeded
	}
	return nil
}

func reserveCustomTaskSubscription(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow) error {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT s.id FROM user_subscriptions s JOIN groups g ON g.id=s.group_id
		WHERE s.id=$1 AND s.user_id=$2 AND g.id=$3 AND s.status='active' AND s.expires_at>now()
		AND s.deleted_at IS NULL AND g.deleted_at IS NULL AND g.subscription_type=$4 FOR NO KEY UPDATE OF s`,
		*h.SubscriptionID, h.UserID, *h.GroupID, service.SubscriptionTypeSubscription).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrSubscriptionNotFound
	}
	if err != nil {
		return err
	}
	if err := regionalSubscriptionWindows(ctx, tx, id, time.Now()); err != nil {
		return err
	}
	var daily, weekly, monthly bool
	err = tx.QueryRowContext(ctx, `SELECT
		(coalesce(g.daily_limit_usd,0)<=0 OR s.daily_usage_usd+$2 <= g.daily_limit_usd),
		(coalesce(g.weekly_limit_usd,0)<=0 OR s.weekly_usage_usd+$2 <= g.weekly_limit_usd),
		(coalesce(g.monthly_limit_usd,0)<=0 OR s.monthly_usage_usd+$2 <= g.monthly_limit_usd)
		FROM user_subscriptions s JOIN groups g ON g.id=s.group_id WHERE s.id=$1`, id, h.amount).Scan(&daily, &weekly, &monthly)
	if err != nil {
		return err
	}
	switch {
	case !daily:
		return service.ErrDailyLimitExceeded
	case !weekly:
		return service.ErrWeeklyLimitExceeded
	case !monthly:
		return service.ErrMonthlyLimitExceeded
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_subscriptions SET daily_usage_usd=daily_usage_usd+$2,
		weekly_usage_usd=weekly_usage_usd+$2,monthly_usage_usd=monthly_usage_usd+$2,updated_at=now() WHERE id=$1`, id, h.amount); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE custom_api_task_holds h SET daily_window_start=s.daily_window_start,
		weekly_window_start=s.weekly_window_start,monthly_window_start=s.monthly_window_start FROM user_subscriptions s
		WHERE h.id=$1 AND s.id=$2`, h.ID, id)
	if err != nil {
		return err
	}
	return endCustomTaskPersonalLease(ctx, tx, h)
}

func releaseCustomTaskFunding(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow, captured bool) error {
	if h.SubscriptionID != nil {
		if captured {
			if err := regionalSubscriptionWindows(ctx, tx, *h.SubscriptionID, time.Now()); err != nil {
				return err
			}
		}
		// Resets retire only the affected window's original hold. Never
		// subtract its estimate from a new window's unrelated usage.
		_, err := tx.ExecContext(ctx, `UPDATE user_subscriptions SET
			daily_usage_usd=CASE WHEN daily_window_start=$3 THEN greatest(0,daily_usage_usd-$2) ELSE daily_usage_usd END,
			weekly_usage_usd=CASE WHEN weekly_window_start=$4 THEN greatest(0,weekly_usage_usd-$2) ELSE weekly_usage_usd END,
			monthly_usage_usd=CASE WHEN monthly_window_start=$5 THEN greatest(0,monthly_usage_usd-$2) ELSE monthly_usage_usd END,
			updated_at=now() WHERE id=$1`, *h.SubscriptionID, h.amount, h.starts[0], h.starts[1], h.starts[2])
		return err
	}

	if h.amount.Equal(decimal.Zero) {
		return nil
	}
	table, payer := "users", h.UserID
	if h.TeamID != nil {
		table, payer = "teams", *h.TeamID
	}
	var id int64
	err := tx.QueryRowContext(ctx, `UPDATE `+table+` SET balance=balance+$2,frozen_balance=frozen_balance-$2,updated_at=now()
		WHERE id=$1 AND frozen_balance >= $2 RETURNING id`, payer, h.amount).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUsageBillingRequestConflict
	}
	return err
}

func deductUsageBillingPayableBalance(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) (float64, bool, error) {
	if cmd.CustomTaskHoldID == "" {
		return deductUsageBillingBalance(ctx, tx, cmd.UserID, cmd.BalanceCost)
	}
	// The row was authorized at admission. Soft deletion cannot undo an
	// accepted task or move its charge to a new account using the same email.
	var balance float64
	var sufficient bool
	err := tx.QueryRowContext(ctx, `WITH payer AS (
		SELECT id,balance >= $2::numeric AS sufficient FROM users WHERE id=$1 FOR NO KEY UPDATE
	) UPDATE users u SET balance=u.balance-$2,updated_at=now() FROM payer p WHERE u.id=p.id
		RETURNING u.balance,p.sufficient`, cmd.UserID, cmd.BalanceCost).Scan(&balance, &sufficient)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, service.ErrUserNotFound
	}
	return balance, sufficient, err
}
