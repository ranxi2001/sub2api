package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *affiliateRepository) ListAgentProfiles(ctx context.Context, search string) ([]service.AgentProfile, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT u.id,u.email,u.username,COALESCE(a.is_agent,false),COALESCE(a.aff_code,'')
 FROM users u LEFT JOIN user_affiliates a ON a.user_id=u.id
 WHERE u.deleted_at IS NULL AND
 (($1='' AND a.is_agent) OR ($1<>'' AND (u.email ILIKE '%'||$1||'%' OR u.username ILIKE '%'||$1||'%')))
 ORDER BY u.id DESC LIMIT 100`, search)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.AgentProfile, 0)
	for rows.Next() {
		var v service.AgentProfile
		if err := rows.Scan(&v.UserID, &v.Email, &v.Username, &v.IsAgent, &v.AffCode); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *affiliateRepository) AgentLedgerTotals(ctx context.Context, id int64) (*service.AgentLedgerTotals, error) {
	var v service.AgentLedgerTotals
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(sum(commission_amount),0),
 COALESCE(sum(commission_amount) FILTER(WHERE settlement_status='pending'),0),
 COALESCE(sum(commission_amount) FILTER(WHERE settlement_status='settled'),0)
 FROM agent_usage_settlements WHERE NOT wallet_managed AND agent_user_id=$1`, id).Scan(&v.Commission, &v.Pending, &v.Settled)
	return &v, err
}
func (r *affiliateRepository) SetAgentGroupEnabled(ctx context.Context, agentID, groupID int64, enabled bool) error {
	result, err := r.db.ExecContext(ctx, `UPDATE agent_group_rates SET enabled=$3,updated_at=NOW() WHERE agent_user_id=$1 AND group_id=$2`, agentID, groupID, enabled)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrGroupNotFound
	}
	return nil
}
func (r *affiliateRepository) SettleAgentLedger(ctx context.Context, agentID, actorID int64, operation string, start, end time.Time) (*service.AgentSettlementBatch, error) {
	return r.settleAgentLedgerScope(ctx, agentID, actorID, operation, start, end, nil)
}
func (r *affiliateRepository) settleAgentLedgerScope(ctx context.Context, agentID, actorID int64, operation string, start, end time.Time, subsiteID *int64) (*service.AgentSettlementBatch, error) {
	start, end = start.Truncate(time.Microsecond), end.Truncate(time.Microsecond)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serializes settlement and reversals for this agent; unrelated agents do not wait.
	var lock any
	if err = tx.QueryRowContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('agent-settlement:'||$1::text,0))", agentID).Scan(&lock); err != nil {
		return nil, err
	}
	var v service.AgentSettlementBatch
	var savedSite *int64
	err = tx.QueryRowContext(ctx, `SELECT id,agent_user_id,amount,entry_count,period_start,period_end,subsite_id
 FROM agent_settlement_batches WHERE operation_id=$1`, operation).Scan(&v.ID, &v.AgentUserID, &v.Amount, &v.EntryCount, &v.PeriodStart, &v.PeriodEnd, &savedSite)
	if err == nil {
		if !int64PtrEqual(savedSite, subsiteID) || v.AgentUserID != agentID || !v.PeriodStart.Equal(start) || !v.PeriodEnd.Equal(end) {
			return nil, service.ErrUsageBillingRequestConflict
		}
		v.Replayed = true
		return &v, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	v.AgentUserID, v.PeriodStart, v.PeriodEnd = agentID, start, end
	// Materialize the exact locked set; concurrent new consumption belongs to the next batch.
	rows, err := tx.QueryContext(ctx, `SELECT id FROM agent_usage_settlements WHERE agent_user_id=$1 AND
 NOT wallet_managed AND settlement_status='pending' AND created_at >= $2 AND created_at < $3 AND subsite_id IS NOT DISTINCT FROM $4 ORDER BY id LIMIT 50001 FOR UPDATE`, agentID, start, end, subsiteID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if e := rows.Scan(&id); e != nil {
			_ = rows.Close()
			return nil, e
		}
		ids = append(ids, id)
	}
	rowErr := rows.Err()
	closeErr := rows.Close()
	if rowErr != nil {
		return nil, rowErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(ids) > 50000 {
		return nil, infraerrors.BadRequest("AGENT_SETTLEMENT_TOO_LARGE", "narrow the settlement period to at most 50000 entries")
	}
	if len(ids) == 0 {
		return nil, infraerrors.BadRequest("AGENT_NO_PENDING_ENTRIES", "no pending entries in the selected period")
	}
	// Use locked row IDs so inserts arriving during this transaction cannot be marked paid.
	if err = tx.QueryRowContext(ctx, `INSERT INTO agent_settlement_batches(agent_user_id,operation_id,amount,entry_count,actor_user_id,period_start,period_end,subsite_id)
 SELECT $1,$2,COALESCE(sum(commission_amount),0),count(*),$3,$4,$5,$7
 FROM agent_usage_settlements WHERE id=ANY($6)
 RETURNING id,amount,entry_count`, agentID, operation, actorID, start, end, pq.Array(ids), subsiteID).Scan(&v.ID, &v.Amount, &v.EntryCount); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_usage_settlements SET settlement_status='settled',settled_at=NOW(),settlement_batch_id=$1
 WHERE id=ANY($2)`, v.ID, pq.Array(ids)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &v, nil
}

// Reversal is a commission-accounting correction, not a customer wallet refund.
// A paid accrual produces a pending negative adjustment for the next settlement.
func (r *affiliateRepository) RefundAgentUsage(ctx context.Context, agentID, entryID int64, operation string) (int64, float64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var lock any
	if err = tx.QueryRowContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('agent-settlement:'||$1::text,0))", agentID).Scan(&lock); err != nil {
		return 0, 0, err
	}
	var userID int64
	var amount float64
	var original int64
	err = tx.QueryRowContext(ctx, `SELECT user_id,commission_amount,original_id FROM agent_usage_settlements WHERE operation_id=$1 AND kind='refund'`, operation).Scan(&userID, &amount, &original)
	if err == nil {
		if original != entryID {
			return 0, 0, service.ErrUsageBillingRequestConflict
		}
		var owner int64
		if err = tx.QueryRowContext(ctx, "SELECT agent_user_id FROM agent_usage_settlements WHERE id=$1", original).Scan(&owner); err != nil || owner != agentID {
			return 0, 0, service.ErrUsageBillingRequestConflict
		}
		return userID, amount, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO agent_usage_settlements(request_id,api_key_id,user_id,agent_user_id,group_id,
 actual_cost,purchase_multiplier,sell_multiplier,base_cost,purchase_amount,commission_amount,kind,original_id,operation_id,subsite_id,wallet_managed)
 SELECT request_id,api_key_id,user_id,agent_user_id,group_id,-actual_cost,purchase_multiplier,sell_multiplier,
 -base_cost,-purchase_amount,-commission_amount,'refund',id,$3,subsite_id,wallet_managed
 FROM agent_usage_settlements WHERE id=$1 AND agent_user_id=$2 AND kind='accrual'
 ON CONFLICT DO NOTHING RETURNING user_id,commission_amount`, entryID, agentID, operation).Scan(&userID, &amount)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, infraerrors.Conflict("AGENT_REVERSAL_CONFLICT", "entry unavailable or already reversed")
	}
	if err != nil {
		return 0, 0, err
	}
	if err = reverseCommission(ctx, tx, entryID, operation); err != nil {
		return 0, 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	return userID, amount, nil
}
