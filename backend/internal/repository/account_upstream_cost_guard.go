package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Adapted from kiss-kedaya/sub2api@0a0fd0568d1d0f0f17deba3e605ea1e015b3b257,
// account_rate_guard.go: transaction scope, mandatory updated_at CAS, atomic
// outbox and credential-free keyset scan. Our hold is additive in extra; never
// change schedulable, expiry, authentication, quality or other policy state.
func (r *accountRepository) SaveUpstreamCostGuard(ctx context.Context, id int64, c service.UpstreamCostGuardConfig, revision time.Time) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.SaveUpstreamCostGuard(ctx, id, c, revision)
	}
	if err := service.ValidateUpstreamCostGuardConfig(c); err != nil {
		return false, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return false, err
	}
	return r.writeUpstreamCostGuard(ctx, id, string(raw), revision, true)
}
func (r *accountRepository) ApplyUpstreamCostGuard(ctx context.Context, id int64, v service.UpstreamCostGuardVerdict, revision time.Time) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.ApplyUpstreamCostGuard(ctx, id, v, revision)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	return r.writeUpstreamCostGuard(ctx, id, string(raw), revision, false)
}
func (r *accountRepository) writeUpstreamCostGuard(ctx context.Context, id int64, raw string, revision time.Time, config bool) (bool, error) {
	if r.sql == nil {
		return false, errors.New("account repository SQL executor not configured")
	}
	if id <= 0 || revision.IsZero() {
		return false, nil
	}
	const query = `WITH changed AS (
 UPDATE accounts SET extra=CASE WHEN $4::boolean THEN
  jsonb_set(CASE WHEN ($2::jsonb->>'enabled')::boolean THEN COALESCE(extra,'{}'::jsonb)
   ELSE COALESCE(extra,'{}'::jsonb)-'upstream_cost_guard_state' END,'{upstream_cost_guard}',$2::jsonb,true)
 ELSE jsonb_set(COALESCE(extra,'{}'::jsonb),'{upstream_cost_guard_state}',$2::jsonb,true) END,
 updated_at=clock_timestamp()
 WHERE id=$1 AND deleted_at IS NULL AND updated_at=$3
 AND ($4::boolean OR (status='active' AND
  (COALESCE(extra->'upstream_cost_guard_state','{}'::jsonb)-'checked_at') IS DISTINCT FROM ($2::jsonb-'checked_at')))
 RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id,group_id,payload)
 SELECT $5,id,NULL,NULL FROM changed`
	result, err := r.sql.ExecContext(ctx, query, id, raw, revision, config, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 && dbent.TxFromContext(ctx) == nil {
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		r.syncSchedulerAccountSnapshot(refreshCtx, id)
	}
	return n > 0, nil
}
func (r *accountRepository) ListUpstreamCostGuardAccounts(ctx context.Context, afterID int64, limit int) ([]service.Account, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.ListUpstreamCostGuardAccounts(ctx, afterID, limit)
	}
	if r.sql == nil {
		return nil, errors.New("account repository SQL executor not configured")
	}
	if limit <= 0 {
		return []service.Account{}, nil
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT id,platform,type,extra,updated_at FROM accounts
 WHERE id>$1 AND deleted_at IS NULL AND status='active'
 AND (extra#>>'{upstream_cost_guard,enabled}'='true' OR extra#>>'{upstream_cost_guard_state,held}'='true')
 ORDER BY id LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accounts := make([]service.Account, 0, limit)
	for rows.Next() {
		var a service.Account
		var raw []byte
		if err = rows.Scan(&a.ID, &a.Platform, &a.Type, &raw, &a.UpdatedAt); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &a.Extra); err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}
