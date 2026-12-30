package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

var _ service.CustomTaskHoldRepository = (*customAPITaskRepository)(nil)

const customHoldColumns = `id,user_id,api_key_id,group_id,team_id,subscription_id,amount,cache_version`

type customTaskHoldRow struct {
	service.CustomTaskHold
	amount decimal.Decimal
	taskID *int64
	state  string
	starts [3]*time.Time
}

func (h *customTaskHoldRow) scan(row interface{ Scan(...any) error }, extra ...any) error {
	err := row.Scan(append([]any{&h.ID, &h.UserID, &h.APIKeyID, &h.GroupID, &h.TeamID,
		&h.SubscriptionID, &h.amount, &h.CacheVersion}, extra...)...)
	h.Amount = h.amount.InexactFloat64()
	return err
}

func readCustomTaskHold(ctx context.Context, tx *sql.Tx, id string) (*customTaskHoldRow, error) {
	h := &customTaskHoldRow{}
	err := h.scan(tx.QueryRowContext(ctx, `SELECT `+customHoldColumns+`,task_id,state,daily_window_start,weekly_window_start,monthly_window_start
		FROM custom_api_task_holds WHERE id=$1 FOR UPDATE`, id), &h.taskID, &h.state, &h.starts[0], &h.starts[1], &h.starts[2])
	return h, err
}

func sameTaskHoldID(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (r *customAPITaskRepository) ReserveTaskHold(ctx context.Context, hold *service.CustomTaskHold) error {
	if hold == nil || hold.ID == "" || hold.UserID <= 0 || hold.APIKeyID <= 0 || !validTaskHoldCharge(hold.Amount) ||
		hold.SubscriptionID != nil && (hold.GroupID == nil || hold.TeamID != nil) {
		return service.ErrUsageBillingRequestConflict
	}
	h := &customTaskHoldRow{CustomTaskHold: *hold, amount: decimal.NewFromFloat(hold.Amount).Round(service.UsageBillingMonetaryScale)}
	h.Amount = h.amount.InexactFloat64()
	if !validTaskHoldCharge(h.Amount) {
		return service.ErrUsageBillingRequestConflict
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	err = tx.QueryRowContext(ctx, `INSERT INTO custom_api_task_holds (id,user_id,api_key_id,group_id,team_id,subscription_id,amount)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (id) DO NOTHING RETURNING cache_version`,
		h.ID, h.UserID, h.APIKeyID, h.GroupID, h.TeamID, h.SubscriptionID, h.amount).Scan(&h.CacheVersion)
	if errors.Is(err, sql.ErrNoRows) {
		// A second reserve with the same ID can observe a lost COMMIT reply.
		// It cannot extend an old lease or introduce a different charge.
		err = tx.QueryRowContext(ctx, `SELECT cache_version FROM custom_api_task_holds
			WHERE id=$1 AND user_id=$2 AND api_key_id=$3 AND group_id IS NOT DISTINCT FROM $4
			AND team_id IS NOT DISTINCT FROM $5 AND subscription_id IS NOT DISTINCT FROM $6 AND amount=$7
			AND task_id IS NULL AND state='held' AND expires_at>clock_timestamp() FOR UPDATE`,
			h.ID, h.UserID, h.APIKeyID, h.GroupID, h.TeamID, h.SubscriptionID, h.amount).Scan(&h.CacheVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrUsageBillingRequestConflict
		}
	} else if err == nil {
		if err = reserveCustomTaskFunding(ctx, tx, h); err != nil {
			return err
		}
		// Admission may have waited on a wallet or subscription. Start the
		// upstream handoff window after the funds have been reserved.
		_, err = tx.ExecContext(ctx, `UPDATE custom_api_task_holds SET expires_at=clock_timestamp()+interval '5 minutes',
			cache_updated_at=clock_timestamp() WHERE id=$1`, h.ID)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	hold.Amount, hold.CacheVersion = h.Amount, h.CacheVersion
	return nil
}

func validTaskHoldCharge(amount float64) bool {
	return amount >= 0 && amount < 1e12
}

func (r *customAPITaskRepository) ReleaseTaskHold(ctx context.Context, id string) (*service.CustomTaskHold, error) {
	return r.releaseUnboundTaskHold(ctx, id, false)
}

func (r *customAPITaskRepository) releaseUnboundTaskHold(ctx context.Context, id string, expiredOnly bool) (*service.CustomTaskHold, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	query := `SELECT ` + customHoldColumns + `,daily_window_start,weekly_window_start,monthly_window_start FROM custom_api_task_holds
		WHERE id=$1 AND state='held' AND task_id IS NULL`
	if expiredOnly {
		query += ` AND expires_at<=clock_timestamp() FOR UPDATE SKIP LOCKED`
	} else {
		query += ` FOR UPDATE`
	}
	h := &customTaskHoldRow{}
	err = h.scan(tx.QueryRowContext(ctx, query, id), &h.starts[0], &h.starts[1], &h.starts[2])
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := finishCustomTaskHold(ctx, tx, h, "released"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &h.CustomTaskHold, nil
}

func (r *customAPITaskRepository) ReapTaskHolds(ctx context.Context, limit int) ([]service.CustomTaskHold, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM custom_api_task_holds
		WHERE state='held' AND task_id IS NULL AND expires_at<=clock_timestamp() ORDER BY expires_at,id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var released []service.CustomTaskHold
	for _, id := range ids {
		// A transaction per hold avoids taking multiple wallet locks in order
		// of expiration, which differs across independently running workers.
		hold, releaseErr := r.releaseUnboundTaskHold(ctx, id, true)
		err = errors.Join(err, releaseErr)
		if hold != nil {
			released = append(released, *hold)
		}
	}
	return released, err
}

func (r *customAPITaskRepository) PendingTaskHoldCache(ctx context.Context, limit int) ([]service.CustomTaskHold, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+customHoldColumns+`
		FROM custom_api_task_holds WHERE cache_dirty ORDER BY cache_updated_at,id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []service.CustomTaskHold
	for rows.Next() {
		var h customTaskHoldRow
		if err := h.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, h.CustomTaskHold)
	}
	return out, rows.Err()
}

func (r *customAPITaskRepository) AckTaskHoldCache(ctx context.Context, id string, version int64) error {
	_, err := r.db.ExecContext(ctx, `UPDATE custom_api_task_holds SET cache_dirty=false WHERE id=$1 AND cache_version=$2 AND cache_dirty`, id, version)
	return err
}

func finishCustomTaskHold(ctx context.Context, tx *sql.Tx, h *customTaskHoldRow, state string) error {
	if err := releaseCustomTaskFunding(ctx, tx, h, state == "captured"); err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `UPDATE custom_api_task_holds SET state=$2,cache_dirty=true,
		cache_updated_at=clock_timestamp(),cache_version=cache_version+1 WHERE id=$1 RETURNING cache_version`, h.ID, state).Scan(&h.CacheVersion)
}
