package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.TeamDepositPreviewReader = (*teamRepository)(nil)

// Only deterministic fees and charges fully covered by a subscription may
// replace the admission fence. Lock the same user as DepositToTeamAtomic.
func (r *teamRepository) ReservePersonalTransfer(ctx context.Context, userID int64, id string, amount decimal.Decimal) error {
	if amount.IsNegative() || amount.Truncate(8).Cmp(amount) != 0 {
		return service.ErrTeamInvalidAmount
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var balance decimal.Decimal
	if err = tx.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active' FOR UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	if amount.IsPositive() {
		// Mirror the personal batch/video spending rule. Auto-credit can fund
		// usage even though it must never be transferred to a team.
		var reserved decimal.Decimal
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT coalesce(sum(amount_usd),0) FROM billing_balance_pending WHERE user_id=$1) +
			(SELECT coalesce(sum(reserved_amount),0) FROM personal_transfer_leases WHERE user_id=$1)`, userID).Scan(&reserved); err != nil {
			return err
		}
		if balance.Sub(reserved).LessThan(amount) {
			return service.ErrInsufficientBalance
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE personal_transfer_leases
       SET reserved_amount=coalesce(reserved_amount,0)+$3::numeric, funding_state='bounded'
       WHERE id=$1 AND user_id=$2 AND funding_state IN ('active','bounded')`, id, userID, amount)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return service.ErrBillingServiceUnavailable
	}
	return tx.Commit()
}

func (r *teamRepository) MarkPersonalTransferUncertain(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE personal_transfer_leases SET funding_state='review'
           WHERE id=$1 AND funding_state='active'`, id)
	return err
}

type personalDepositFunds struct {
	confirmedLegacy                    []string
	balance, frozen, pending, reserved decimal.Decimal
	active, waiting, review, legacy    int64
	frozenMismatch                     bool
}

// The caller either holds the user row lock (mutation) or uses a single
// repeatable-read snapshot (preview). A staged debit replaces the covered
// portion of its reservation. A reservation is never a Redis price estimate.
func readPersonalDepositFunds(ctx context.Context, tx *sql.Tx, userID int64) (personalDepositFunds, error) {
	var f personalDepositFunds
	var legacyIDs []string
	err := tx.QueryRowContext(ctx, `
        WITH staged AS (
            SELECT e.payload->'command'->>'funding_lease_id' AS lease_id,
                   sum(greatest((e.payload->'command'->>'BalanceCost')::numeric,0)) AS amount,
                   bool_and(coalesce(jsonb_typeof(e.payload->'command'->'BalanceCost')='number'
                           AND (e.payload->'command'->>'BalanceCost')::numeric>=0,false)) AS valid
              FROM usage_billing_events e
             WHERE e.state='pending'
               AND (e.payload->'command'->>'UserID')::bigint=$1
               AND e.payload->'command'->>'team_id' IS NULL
               AND NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.id=e.api_key_id AND k.team_id IS NOT NULL)
             GROUP BY 1
        ), leases AS (
            SELECT l.id, l.reserved_amount, s.amount, l.funding_state,
                   l.funding_state='active' AND l.created_at > now()-interval '15 minutes' AS recent
              FROM personal_transfer_leases l
              LEFT JOIN staged s ON s.lease_id=l.id
             WHERE l.user_id=$1
               AND NOT (`+reviewedPersonalLeaseSQL+`)
        ), exposure AS (
            SELECT count(*) AS active,
                   coalesce(sum(greatest(reserved_amount-coalesce(amount,0),0)),0) AS reserved,
                   count(*) FILTER (WHERE reserved_amount IS NULL AND recent) AS waiting,
                   count(*) FILTER (WHERE reserved_amount IS NULL AND NOT recent) AS review,
                   array_agg(id) FILTER (WHERE funding_state='legacy') AS legacy
              FROM leases
        )
        SELECT u.balance, u.frozen_balance,
            coalesce((SELECT sum(amount) FROM staged),0)
            + coalesce((SELECT sum(amount) FROM auto_credit_ledger WHERE user_id=u.id AND status='pending'),0)
            + coalesce((SELECT sum(amount_usd) FROM billing_balance_pending WHERE user_id=u.id),0),
            x.reserved, x.active, x.waiting, x.review + (SELECT count(*) FROM staged WHERE NOT valid), x.legacy,
            u.frozen_balance <> coalesce((SELECT sum(hold_amount) FROM batch_image_money_holds
               WHERE user_id=u.id AND team_id IS NULL AND state='held'),0)
          FROM users u CROSS JOIN exposure x
         WHERE u.id=$1 AND u.deleted_at IS NULL AND u.status='active'`, userID).
		Scan(&f.balance, &f.frozen, &f.pending, &f.reserved, &f.active, &f.waiting, &f.review, pq.Array(&legacyIDs), &f.frozenMismatch)
	if errors.Is(err, sql.ErrNoRows) {
		return f, service.ErrTeamForbidden
	}
	if err != nil {
		return f, fmt.Errorf("read personal team deposit funds: %w", err)
	}
	// In READ COMMITTED a receipt may arrive between statements. Only subtract
	// confirmations for leases actually counted in the exposure snapshot.
	f.legacy = int64(len(legacyIDs))
	if f.legacy > 0 {
		if err := findSettledPersonalLeases(ctx, tx, userID, legacyIDs, &f.confirmedLegacy); err != nil {
			return f, err
		}
		f.review -= int64(len(f.confirmedLegacy))
		f.legacy -= int64(len(f.confirmedLegacy))
		f.active -= int64(len(f.confirmedLegacy))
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
	return f.frozenMismatch || f.review > 0 || f.waiting > 0
}

func (f personalDepositFunds) remaining() decimal.Decimal {
	// users.balance already excludes money moved into frozen_balance.
	return teamTrunc8(f.balance.Sub(f.pending).Sub(f.reserved))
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
		Balance: f.balance.InexactFloat64(), Frozen: f.frozen.InexactFloat64(),
		Pending: f.pending.InexactFloat64(), Reserved: f.reserved.InexactFloat64(),
		Active: f.active, Waiting: f.waiting, Review: f.review, LegacyReview: f.legacy, FrozenMismatch: f.frozenMismatch,
	}
	ceiling := decimal.Max(decimal.Zero, decimal.Min(limit, f.remaining())).InexactFloat64()
	if !f.blocked() {
		preview.Available = ceiling
	} else if !f.frozenMismatch && f.review == 0 {
		preview.WaitingLimit = ceiling
	}
	return preview, nil
}

// WaitForPersonalCharges protects a short gap for a single user even under
// continuous traffic. No database transaction or connection spans a sleep.
func (r *teamRepository) WaitForPersonalCharges(ctx context.Context, userID int64) (func(), error) {
	token := uuid.NewString()
	wait, cancel := context.WithTimeout(ctx, service.TeamDepositWindow)
	defer cancel()
	res, err := r.db.ExecContext(wait, `INSERT INTO team_deposit_windows(user_id,token,expires_at)
		VALUES ($1,$2,clock_timestamp()+$3 * interval '1 millisecond')
		ON CONFLICT (user_id) DO UPDATE SET token=excluded.token, expires_at=excluded.expires_at
		WHERE team_deposit_windows.expires_at <= clock_timestamp()`, userID, token, service.TeamDepositWindow.Milliseconds())
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, service.ErrTeamUnsettledPersonalBilling
	}
	release := func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_, _ = r.db.ExecContext(cleanup, "DELETE FROM team_deposit_windows WHERE user_id=$1 AND token=$2", userID, token)
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		var pending bool
		err = r.db.QueryRowContext(wait, `SELECT EXISTS (SELECT 1 FROM personal_transfer_leases
			WHERE user_id=$1 AND funding_state='active' AND created_at>now()-interval '15 minutes')`, userID).Scan(&pending)
		if err != nil || !pending {
			if err == nil && wait.Err() == nil {
				return release, nil
			}
			break
		}
		select {
		case <-wait.Done():
		case <-tick.C:
			continue
		}
		break
	}
	release()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if wait.Err() != nil {
		return nil, service.ErrTeamUnsettledPersonalBilling
	}
	return nil, err
}
