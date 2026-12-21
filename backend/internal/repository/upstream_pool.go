package repository

import (
	"context"
	"encoding/json"
	"strconv"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// UpstreamPoolTransaction reuses the same ent transaction for account creation,
// group bindings, the pool document, and the scheduler outbox.
func (r *accountRepository) UpstreamPoolTransaction(ctx context.Context, fn func(context.Context) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txctx := dbent.NewTxContext(ctx, tx)
	if err = fn(txctx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *accountRepository) SetUpstreamPoolFields(ctx context.Context, id, poolID int64, fields map[string]any) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return service.ErrUpstreamPoolConflict
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	res, err := tx.Client().ExecContext(ctx, `UPDATE accounts SET
 extra=(COALESCE(extra,'{}'::jsonb) - 'upstream_pool_id' - 'upstream_pool_concurrency'
 - 'upstream_cost_first' - 'upstream_model_costs' - 'upstream_capability_hold' - 'upstream_pool_quote' - 'upstream_pool_scheduling' - 'upstream_model_routes') || $1::jsonb,
 updated_at=NOW() WHERE id=$2 AND (deleted_at IS NULL OR $1::jsonb = '{}'::jsonb) AND
 (extra->>'upstream_pool_id' IS NULL OR extra->>'upstream_pool_id'=$3)`, string(body), id, strconv.FormatInt(poolID, 10))
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return service.ErrUpstreamPoolConflict
	}
	if err = enqueueSchedulerOutbox(ctx, tx.Client(), service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return err
	}
	service.AfterAccountCommit(ctx, func(c context.Context) { r.syncSchedulerAccountSnapshot(c, id) })
	return nil
}

// Quote refreshes may not move an account, alter a quality hold or undo a
// settings edit. They only replace the derived quote in the same transaction.
func (r *accountRepository) SetUpstreamPoolQuote(ctx context.Context, id, poolID int64, quote map[string]any) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return service.ErrUpstreamPoolConflict
	}
	raw, err := json.Marshal(quote)
	if err != nil {
		return err
	}
	res, err := tx.Client().ExecContext(ctx, `UPDATE accounts SET
        extra = jsonb_set(extra, '{upstream_pool_quote}', $1::jsonb), updated_at=NOW()
        WHERE id=$2 AND extra->>'upstream_pool_id'=$3 AND deleted_at IS NULL`, string(raw), id, strconv.FormatInt(poolID, 10))
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return service.ErrUpstreamPoolConflict
	}
	if err = enqueueSchedulerOutbox(ctx, tx.Client(), service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return err
	}
	service.AfterAccountCommit(ctx, func(c context.Context) { r.syncSchedulerAccountSnapshot(c, id) })
	return nil
}
