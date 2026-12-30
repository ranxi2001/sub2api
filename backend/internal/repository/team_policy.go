package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Restrictions narrow the caller's normal routing permission. Resolving the
// user's actual site/group eligibility remains the API key service's job.
func validateTeamGroupList(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id=ANY($1::bigint[])
		AND deleted_at IS NULL AND status='active' AND subscription_type<>$2`, pq.Array(ids), service.SubscriptionTypeSubscription).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return service.ErrTeamInvalidInput
	}
	return nil
}

// Validate all bindings when admitting a request, even if a restriction was
// tightened between authentication and reservation. Held jobs can still settle.
const teamAllowedKeySQL = ` AND (cardinality(m.allowed_group_ids)=0 OR
	(k.group_id=ANY(m.allowed_group_ids) AND NOT EXISTS(
	 SELECT 1 FROM api_key_groups b WHERE b.api_key_id=k.id AND NOT (b.group_id=ANY(m.allowed_group_ids))
	))) `

// Call after locking the team row, and only when admitting new spend. Existing
// holds must still settle after a policy change. Keep the comparisons in
// NUMERIC so a charge exactly at the limit is not lost to floating-point sums.
func checkTeamReservation(ctx context.Context, tx *sql.Tx, team, user, key int64, lease string, amount float64, taskHold string) error {
	var funded, withinLimits bool
	err := tx.QueryRowContext(ctx, `WITH pending AS (
		SELECT COALESCE(sum(reserved_amount),0) AS total,
			COALESCE(sum(reserved_amount) FILTER (WHERE user_id=$2),0) AS personal
		FROM team_request_leases WHERE team_id=$1 AND NOT (id=$4 AND user_id=$2 AND api_key_id=$3)
	), held AS (
		SELECT COALESCE((SELECT sum(hold_amount) FROM batch_image_money_holds WHERE team_id=$1 AND user_id=$2 AND state='held'),0)
			+ COALESCE((SELECT sum(amount) FROM custom_api_task_holds WHERE team_id=$1 AND user_id=$2 AND state='held' AND id<>$6),0) AS personal
	)
	SELECT t.balance >= pending.total + $5::numeric(20,8),
		(m.quota_limit=0 OR team_quota_used(m.quota_period,m.quota_month_start,m.quota_used)
			+ pending.personal + held.personal + $5::numeric(20,8) <= m.quota_limit)
		AND (COALESCE(t.daily_limit_usd,0)=0 OR
			CASE WHEN t.daily_window_start >= date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'
				THEN t.daily_usage_usd ELSE 0 END
			+ pending.total + t.frozen_balance + $5::numeric(20,8) <= t.daily_limit_usd)
		AND (COALESCE(t.monthly_limit_usd,0)=0 OR
			CASE WHEN t.monthly_window_start >= team_current_month() THEN t.monthly_usage_usd ELSE 0 END
			+ pending.total + t.frozen_balance + $5::numeric(20,8) <= t.monthly_limit_usd)
	FROM teams t
	JOIN team_members m ON m.team_id=t.id AND m.user_id=$2 AND m.status='active' AND m.deleted_at IS NULL
	JOIN api_keys k ON k.team_id=t.id AND k.user_id=m.user_id AND k.id=$3 AND k.status='active' AND k.deleted_at IS NULL
	CROSS JOIN pending CROSS JOIN held
	WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL `+teamAllowedKeySQL+` FOR UPDATE OF m`,
		team, user, key, lease, amount, taskHold).Scan(&funded, &withinLimits)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamForbidden
	}
	if err != nil {
		return err
	}
	if !funded {
		return service.ErrTeamInsufficientBalance
	}
	if !withinLimits {
		return service.ErrAPIKeyQuotaExhausted
	}
	return nil
}
