package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.TeamDepositPreviewReader = (*teamRepository)(nil)

// Serialize with deposits before forwarding. A transfer can win the race
// between admission and pricing, so recheck the balance under the same lock.
// The estimate replaces the fallback and never accumulates across retries.
func (r *teamRepository) EstimatePersonalTransfer(ctx context.Context, userID int64, id string, amount decimal.Decimal) error {
	if !amount.IsPositive() {
		return service.ErrTeamInvalidAmount
	}
	return r.recordPersonalTransferAmount(ctx, userID, id, amount, true)
}

// Only deterministic fees and charges fully covered by a subscription may
// replace the admission fence.
func (r *teamRepository) ReservePersonalTransfer(ctx context.Context, userID int64, id string, amount decimal.Decimal) error {
	return r.recordPersonalTransferAmount(ctx, userID, id, amount, false)
}

func (r *teamRepository) recordPersonalTransferAmount(ctx context.Context, userID int64, id string, amount decimal.Decimal, estimate bool) error {
	if amount.IsNegative() || amount.Truncate(8).Cmp(amount) != 0 {
		return service.ErrTeamInvalidAmount
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var balance decimal.Decimal
	if err = tx.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active' FOR NO KEY UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	if amount.IsPositive() {
		// Mirror the personal batch/video spending rule. Auto-credit can fund
		// usage even though it must never be transferred to a team.
		var reserved decimal.Decimal
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT coalesce(sum(amount_usd),0) FROM billing_balance_pending WHERE user_id=$1) +
			(SELECT coalesce(sum(CASE
				WHEN funding_state='bounded' THEN reserved_amount
				WHEN funding_state='active' AND id<>$2 THEN estimated_amount
			END),0) FROM personal_transfer_leases WHERE user_id=$1)`, userID, id).Scan(&reserved); err != nil {
			return err
		}
		if balance.Sub(reserved).LessThan(amount) {
			return service.ErrInsufficientBalance
		}
	}
	query := `UPDATE personal_transfer_leases
       SET estimated_amount=NULL, reserved_amount=coalesce(reserved_amount,0)+$3::numeric, funding_state='bounded'
       WHERE id=$1 AND user_id=$2 AND funding_state IN ('active','bounded')`
	if estimate {
		query = `UPDATE personal_transfer_leases SET estimated_amount=greatest(estimated_amount,$3::numeric)
			WHERE id=$1 AND user_id=$2 AND funding_state='active'`
	}
	res, err := tx.ExecContext(ctx, query, id, userID, amount)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return service.ErrBillingServiceUnavailable
	}
	if err = checkLeaseQuota(ctx, tx, id, false); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *teamRepository) MarkPersonalTransferUncertain(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE personal_transfer_leases SET funding_state='review'
           WHERE id=$1 AND funding_state='active'`, id)
	return err
}

// A missing estimate must not freeze the entire wallet. Keep one dollar
// per unpriced request until reconciliation. This is a risk buffer, not a
// spending cap. Actual usage is always billed to the original user.
const unpricedPersonalRequestUSD = 1

type personalDepositFunds struct {
	estimated                          decimal.Decimal
	billingMismatch                    bool
	confirmedLegacy                    []string
	balance, frozen, pending, reserved decimal.Decimal
	active, waiting, review, legacy    int64
	frozenMismatch                     bool
}

// The caller either holds the user row lock (mutation) or uses a single
// repeatable-read snapshot (preview). A staged debit replaces the covered
// portion of its reservation. Keep estimates separate from firm reservations.
func readPersonalDepositFunds(ctx context.Context, tx *sql.Tx, userID int64) (personalDepositFunds, error) {
	var f personalDepositFunds
	var legacyEvents []string
	err := tx.QueryRowContext(ctx, `
        WITH staged AS (
            SELECT e.payload->'command'->>'funding_lease_id' AS lease_id,
                   sum(CASE WHEN jsonb_typeof(e.payload->'command'->'BalanceCost')='number'
                            THEN greatest((e.payload->'command'->>'BalanceCost')::numeric,0) ELSE 0 END) AS amount,
                   bool_and(CASE WHEN jsonb_typeof(e.payload->'command'->'BalanceCost')='number'
                            THEN (e.payload->'command'->>'BalanceCost')::numeric>=0 ELSE false END) AS valid
              FROM usage_billing_events e
             WHERE e.state='pending'
               AND (e.payload->'command'->>'UserID')::bigint=$1
               AND e.payload->'command'->>'team_id' IS NULL
               AND NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.id=e.api_key_id AND k.team_id IS NOT NULL)
             GROUP BY 1
        ), leases AS (
            SELECT l.id, l.reserved_amount, l.estimated_amount, s.amount, l.funding_state,
                   EXISTS (SELECT 1 FROM usage_billing_events e
                       WHERE e.payload->'command'->>'funding_lease_id'=l.id AND e.state='blocked') AS blocked_bill,
                   CASE WHEN l.funding_state='legacy' THEN NOT (`+noTransferEventSQL+`) ELSE false END AS legacy_event,
                   l.funding_state='active' AND l.created_at > now()-interval '15 minutes' AS recent
              FROM personal_transfer_leases l
              LEFT JOIN staged s ON s.lease_id=l.id
             WHERE l.user_id=$1
               AND NOT (`+reviewedPersonalLeaseSQL+`)
        ), exposure AS (
            SELECT count(*) AS active, coalesce(bool_or(blocked_bill),false) AS blocked_bill,
                   coalesce(sum(greatest(reserved_amount-coalesce(amount,0),0)),0) AS reserved,
                   coalesce(sum(coalesce(estimated_amount,$2::numeric))
                       FILTER (WHERE reserved_amount IS NULL AND amount IS NULL AND NOT legacy_event),0) AS estimated,
                   coalesce(array_agg(id) FILTER (WHERE legacy_event),'{}'::text[]) AS legacy_events,
                   count(*) FILTER (WHERE reserved_amount IS NULL AND recent) AS waiting,
                   count(*) FILTER (WHERE reserved_amount IS NULL AND NOT recent) AS review,
                   count(*) FILTER (WHERE funding_state='legacy') AS legacy
              FROM leases
        )
        SELECT u.balance, u.frozen_balance,
            coalesce((SELECT sum(amount) FROM staged),0)
            + coalesce((SELECT sum(amount) FROM auto_credit_ledger WHERE user_id=u.id AND status='pending'),0)
            + coalesce((SELECT sum(amount_usd) FROM billing_balance_pending WHERE user_id=u.id),0),
            x.reserved, x.estimated, x.active, x.waiting, x.review, x.legacy, x.legacy_events,
            x.blocked_bill OR EXISTS (SELECT 1 FROM staged WHERE NOT valid),
			u.frozen_balance <> coalesce((SELECT sum(hold_amount) FROM batch_image_money_holds
				WHERE user_id=u.id AND team_id IS NULL AND state='held'),0)
			+ coalesce((SELECT sum(amount) FROM custom_api_task_holds
				WHERE user_id=u.id AND team_id IS NULL AND subscription_id IS NULL AND state='held'),0)
          FROM users u CROSS JOIN exposure x
         WHERE u.id=$1 AND u.deleted_at IS NULL AND u.status='active'`, userID, unpricedPersonalRequestUSD).
		Scan(&f.balance, &f.frozen, &f.pending, &f.reserved, &f.estimated, &f.active, &f.waiting, &f.review, &f.legacy, pq.Array(&legacyEvents), &f.billingMismatch, &f.frozenMismatch)
	if errors.Is(err, sql.ErrNoRows) {
		return f, service.ErrTeamForbidden
	}
	if err != nil {
		return f, fmt.Errorf("read personal team deposit funds: %w", err)
	}
	// In READ COMMITTED a receipt may arrive between statements. Only subtract
	// confirmations for leases actually counted in the exposure snapshot.
	if len(legacyEvents) > 0 {
		if err := findSettledPersonalLeases(ctx, tx, userID, legacyEvents, &f.confirmedLegacy); err != nil {
			return f, err
		}
		f.review -= int64(len(f.confirmedLegacy))
		f.legacy -= int64(len(f.confirmedLegacy))
		f.active -= int64(len(f.confirmedLegacy))
	}
	// A legacy bill with conflicting evidence must still be reconciled.
	if len(legacyEvents) > len(f.confirmedLegacy) {
		f.billingMismatch = true
	}
	return f, nil
}

// Old personal batch writers could commit both the debit and usage while
// leaving a lease. Only a single matching immutable event, canonical usage
// and hot/archive claim authorize that handoff. No timestamp alone does.
func findSettledPersonalLeases(ctx context.Context, tx *sql.Tx, userID int64, candidates []string, ids *[]string) error {
	return tx.QueryRowContext(ctx, `SELECT coalesce(array_agg(l.id),'{}'::text[])
		FROM personal_transfer_leases l
		JOIN usage_billing_events e ON e.payload->'command'->>'funding_lease_id'=l.id
		JOIN api_keys k ON k.id=e.api_key_id AND k.user_id=l.user_id AND k.team_id IS NULL
		WHERE l.user_id=$1 AND l.funding_state='legacy' AND l.id=ANY($2::text[])
		  AND e.state IN ('applied','complete') AND e.schema_version=1 AND e.applied_at>=l.created_at
		  AND e.result @> '{"Applied":true}' AND NOT e.result @> '{"BalanceQueued":true}'
		  AND e.payload->'command'->>'UserID'=l.user_id::text
		  AND e.payload->'command'->>'team_id' IS NULL
		  AND e.payload->'command'->>'APIKeyID'=e.api_key_id::text
		  AND e.payload->'command'->>'RequestID'=e.request_id
		  AND e.payload->'command'->>'RequestFingerprint'=e.request_fingerprint
		  AND NOT EXISTS (SELECT 1 FROM usage_billing_events other
		      WHERE other.payload->'command'->>'funding_lease_id'=l.id
		        AND (other.request_id,other.api_key_id)<>(e.request_id,e.api_key_id))
		  AND EXISTS (SELECT 1 FROM usage_logs u WHERE u.request_id=e.request_id
		      AND u.api_key_id=e.api_key_id AND u.user_id=l.user_id
		      AND u.account_id::text=e.payload->'command'->>'AccountID')
		  AND (EXISTS (SELECT 1 FROM usage_billing_dedup d WHERE d.request_id=e.request_id
		      AND d.api_key_id=e.api_key_id AND d.request_fingerprint=e.request_fingerprint)
		    OR EXISTS (SELECT 1 FROM usage_billing_dedup_archive d WHERE d.request_id=e.request_id
		      AND d.api_key_id=e.api_key_id AND d.request_fingerprint=e.request_fingerprint))`, userID, pq.Array(candidates)).Scan(pq.Array(ids))
}

func (f personalDepositFunds) blocked() bool {
	return f.frozenMismatch || f.billingMismatch
}

func (f personalDepositFunds) remaining() decimal.Decimal {
	// users.balance already excludes money moved into frozen_balance.
	return teamTrunc8(f.balance.Sub(f.pending).Sub(f.reserved).Sub(f.estimated))
}

func (r *teamRepository) PreviewTeamDeposit(ctx context.Context, teamID, userID int64) (*service.TeamDepositPreview, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var status, role string
	var teamBalance decimal.Decimal
	err = tx.QueryRowContext(ctx, `SELECT t.status,t.balance,m.role
        FROM teams t JOIN team_members m ON m.team_id=t.id
        WHERE t.id=$1 AND t.deleted_at IS NULL AND m.user_id=$2 AND m.deleted_at IS NULL
          AND m.status='active' AND m.role IN ('owner','admin')`, teamID, userID).Scan(&status, &teamBalance, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamForbidden
	}
	if err != nil {
		return nil, err
	}
	limit := decimal.NewFromInt(service.TeamMaxMonetaryAmount)
	if status != service.TeamStatusActive {
		if status != service.TeamStatusDisabled || role != service.TeamRoleOwner || !teamBalance.IsNegative() {
			return nil, service.ErrTeamDisabled
		}
		limit = decimal.Min(limit, teamBalance.Abs())
	}
	f, err := readPersonalDepositFunds(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	preview := &service.TeamDepositPreview{
		Estimated: f.estimated.InexactFloat64(), BillingMismatch: f.billingMismatch,
		Balance: f.balance.InexactFloat64(), Frozen: f.frozen.InexactFloat64(),
		Pending: f.pending.InexactFloat64(), Reserved: f.reserved.InexactFloat64(),
		Active: f.active, Waiting: f.waiting, Review: f.review, LegacyReview: f.legacy, FrozenMismatch: f.frozenMismatch,
	}
	ceiling := decimal.Max(decimal.Zero, decimal.Min(limit, f.remaining())).InexactFloat64()
	if !f.blocked() {
		preview.Available = ceiling
	}
	return preview, nil
}
