package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const discountStatusQuery = `SELECT enabled,revision,coalesce((rules->>'revision')::bigint,0),starts_at,ends_at,grants_count FROM usage_discount_policy WHERE singleton`

func readDiscountStatus(row *sql.Row) (service.DiscountStatus, error) {
	var s service.DiscountStatus
	err := row.Scan(&s.Enabled, &s.Revision, &s.DraftRevision, &s.StartsAt, &s.EndsAt, &s.Count)
	return s, err
}
func (r *usageLogRepository) DiscountStatus(ctx context.Context) (service.DiscountStatus, error) {
	return readDiscountStatus(r.db.QueryRowContext(ctx, discountStatusQuery))
}

// A nil action is a scheduled refresh. The policy row serializes all publishers
// across replicas. Readers see either the complete prior batch or the new one.
func (r *usageLogRepository) PublishDiscount(ctx context.Context, action *service.DiscountAction) (service.DiscountStatus, error) {
	var status service.DiscountStatus
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return status, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='25s'; SET LOCAL lock_timeout='2s'; SET LOCAL work_mem='8MB'; SET LOCAL max_parallel_workers_per_gather=0`); err != nil {
		return status, err
	}
	status, err = readDiscountStatus(tx.QueryRowContext(ctx, discountStatusQuery+` FOR UPDATE`))
	if err != nil {
		return status, err
	}
	now := time.Now()
	day := timezone.StartOfDayInUserLocation(now, "Asia/Shanghai")
	end := day.AddDate(0, 0, 1)
	enabled := true
	if action == nil {
		if !status.Enabled || (status.EndsAt != nil && status.EndsAt.After(now)) {
			return status, nil
		}
	} else {
		if action.Enabled == nil || action.Revision != status.Revision {
			return status, service.ErrDiscountRevision
		}
		enabled = *action.Enabled
	}
	var rules, report []byte
	if enabled {
		if action == nil {
			err = tx.QueryRowContext(ctx, `SELECT rules FROM usage_discount_policy WHERE singleton`).Scan(&rules)
		} else {
			err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1 FOR SHARE`, discountDraftKey).Scan(&rules)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return status, service.ErrDiscountRevision
		}
		if err != nil {
			return status, err
		}
		var draft service.DiscountDraft
		if json.Unmarshal(rules, &draft) != nil || !draft.Valid() || draft.Revision < 1 || (action != nil && action.DraftRevision != draft.Revision) {
			return status, service.ErrDiscountRevision
		}
		overrides, e := json.Marshal(draft.GroupMarginBPS)
		if e != nil {
			return status, e
		}
		err = tx.QueryRowContext(ctx, usageDiscountPreviewSQL, day.AddDate(0, 0, -1), day, draft.MinSpend, draft.TopN, draft.MarginReductionBPS, draft.Algorithm, string(overrides)).Scan(&report)
		if err != nil {
			return status, err
		}
	}
	var start time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&start); err != nil {
		return status, err
	}
	if !start.Before(end) {
		return status, service.ErrDiscountRevision
	}
	if _, err = tx.ExecContext(ctx, `UPDATE usage_discount_grants SET ends_at=$1 WHERE ends_at>$1`, start); err != nil {
		return status, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM usage_discount_grants WHERE ends_at<$1`, day.AddDate(0, 0, -2)); err != nil {
		return status, err
	}
	if enabled {
		result, e := tx.ExecContext(ctx, `INSERT INTO usage_discount_grants(user_id,group_id,starts_at,ends_at,base_rate,rate)
    SELECT u.user_id,g.group_id,$2,$3,g.group_rate,g.estimated_rate
    FROM jsonb_to_recordset($1::jsonb->'rows') u(user_id bigint,groups jsonb)
    CROSS JOIN LATERAL jsonb_to_recordset(u.groups) g(group_id bigint,group_rate numeric,estimated_rate numeric)
    WHERE g.estimated_rate>0 AND g.estimated_rate<g.group_rate`, string(report), start, end)
		if e != nil {
			return status, e
		}
		count, e := result.RowsAffected()
		if e != nil {
			return status, e
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_discount_policy SET enabled=true,revision=revision+1,rules=$1,starts_at=$2,ends_at=$3,grants_count=$4 WHERE singleton`, string(rules), start, end, count)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE usage_discount_policy SET enabled=false,revision=revision+1,rules=NULL,starts_at=NULL,ends_at=NULL,grants_count=0 WHERE singleton`)
	}
	if err != nil {
		return status, err
	}
	status, err = readDiscountStatus(tx.QueryRowContext(ctx, discountStatusQuery))
	if err != nil {
		return status, err
	}
	return status, tx.Commit()
}

func (r *usageLogRepository) UsageDiscountRate(ctx context.Context, userID, groupID int64, at time.Time, base float64) (float64, error) {
	var rate float64
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	err := r.db.QueryRowContext(ctx, `SELECT d.rate FROM usage_discount_grants d
 JOIN groups g ON g.id=d.group_id AND g.rate_multiplier=d.base_rate AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard'
 LEFT JOIN user_group_rate_multipliers m ON m.user_id=d.user_id AND m.group_id=d.group_id
 WHERE d.user_id=$1 AND d.group_id=$2 AND d.starts_at<=$3 AND d.ends_at>$3 AND d.base_rate=$4 AND d.rate<coalesce(m.rate_multiplier,d.base_rate)
 ORDER BY d.starts_at DESC LIMIT 1`, userID, groupID, at, base).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return rate, err
}

// ActiveUsageDiscount returns only the grant owned by userID for this group.
func (r *apiKeyRepository) ActiveUsageDiscount(ctx context.Context, userID, groupID int64) (*service.UsageDiscountGrant, error) {
	var grant service.UsageDiscountGrant
	rows, err := r.sql.QueryContext(ctx, `SELECT rate, ends_at FROM usage_discount_grants WHERE user_id=$1 AND group_id=$2 AND starts_at<=now() AND ends_at>now() ORDER BY starts_at DESC LIMIT 1`, userID, groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err := rows.Scan(&grant.Rate, &grant.EndsAt); err != nil {
		return nil, err
	}
	return &grant, rows.Err()
}
