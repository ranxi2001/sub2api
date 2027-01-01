package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/regional"
	"github.com/Wei-Shaw/sub2api/internal/regional/ledger"
)

// NewRegionalFundsAuthorities installs mandatory authoritative scope checks.
// Guard is shared with the deployment cutover fence; absent evidence refuses
// grants, never silently runs a partially migrated financial authority.
func NewRegionalFundsAuthorities(db *sql.DB, guard func(context.Context, *sql.Tx) error) (*ledger.Primary, *ledger.PrimaryRequests, ledger.VerifyEvent) {
	scope := RegionalBudgetScope{}
	primary := &ledger.Primary{DB: db}
	primary.Funding = regionalBalanceFunding
	primary.ReserveScope = func(ctx context.Context, tx *sql.Tx, l regional.Lease) error {
		if guard == nil {
			return errors.New("funds cutover evidence required")
		}
		if err := guard(ctx, tx); err != nil {
			return err
		}
		return scope.Reserve(ctx, tx, "grant:"+l.LeaseID, l.UserID, l.APIKeyID, l.AccountID, l.Granted, l.IssuedAt)
	}
	primary.CloseScope = func(ctx context.Context, tx *sql.Tx, l regional.Lease, spent regional.Amount) error {
		return scope.Close(ctx, tx, "grant:"+l.LeaseID, spent)
	}
	verify := regionalScopedPricingVerifier("grant:", func(ctx context.Context, tx *sql.Tx, e ledger.Event) error {
		return scope.Charge(ctx, tx, "grant:"+e.Usage.LeaseID, e)
	})
	holds := &ledger.PrimaryRequests{DB: db}
	holds.Funding = regionalBalanceFunding
	holds.Authorize = func(ctx context.Context, tx *sql.Tx, r ledger.Reservation) error {
		if guard == nil {
			return errors.New("funds cutover evidence required")
		}
		if err := guard(ctx, tx); err != nil {
			return err
		}
		return scope.Reserve(ctx, tx, "request:"+r.RequestID, r.UserID, r.APIKeyID, r.AccountID, r.Maximum, r.AdmittedAt)
	}
	holds.SettleScope = regionalScopedPricingVerifier("request:", func(ctx context.Context, tx *sql.Tx, e ledger.Event) error {
		id := "request:" + e.Usage.EventID
		if err := scope.Charge(ctx, tx, id, e); err != nil {
			return err
		}
		return scope.Close(ctx, tx, id, e.Usage.Charge)
	})
	holds.CancelScope = func(ctx context.Context, tx *sql.Tx, r ledger.Reservation) error {
		return scope.Close(ctx, tx, "request:"+r.RequestID, 0)
	}
	return primary, holds, verify
}

func regionalBalanceFunding(ctx context.Context, tx *sql.Tx, user, key int64) (bool, error) {
	var locked int64
	// Balance changes never modify a referenced key. NO KEY UPDATE serializes
	// spendable funds while permitting canonical usage's FK KEY SHARE check.
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR NO KEY UPDATE", user).Scan(&locked); err != nil {
		return false, err
	}
	_, subscription, err := lockRegionalFunding(ctx, tx, user, key)
	return subscription == 0, err
}

// Read the binding without locking the key, then pin the subscription
// before the key. A concurrent rebind invalidates the funding decision.
func lockRegionalFunding(ctx context.Context, tx *sql.Tx, user, key int64) (int64, int64, error) {
	var group, subscription, locked int64
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT g.id,g.subscription_type FROM api_keys k JOIN groups g ON g.id=k.group_id
 WHERE k.id=$1 AND k.user_id=$2 AND k.deleted_at IS NULL AND g.deleted_at IS NULL FOR SHARE OF k,g`, key, user).Scan(&group, &kind)
	if err != nil {
		return 0, 0, err
	}
	if kind == "subscription" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM user_subscriptions WHERE user_id=$1 AND group_id=$2 AND status='active'
 AND deleted_at IS NULL AND starts_at<=clock_timestamp() AND expires_at>clock_timestamp() FOR UPDATE`, user, group).Scan(&subscription)
		if err != nil {
			return 0, 0, err
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM api_keys WHERE id=$1 AND user_id=$2 AND group_id=$3 AND deleted_at IS NULL FOR NO KEY UPDATE`, key, user, group).Scan(&locked)
	return group, subscription, err
}

// Platform and billing metadata come from the durable allocation, never from a key's group
// after an administrator moved it or a subscription expired during the request.
func regionalScopedPricingVerifier(prefix string, scope ledger.VerifyEvent) ledger.VerifyEvent {
	verify := ledger.PricingVerifier(scope)
	return func(ctx context.Context, tx *sql.Tx, event ledger.Event) error {
		if err := verify(ctx, tx, event); err != nil {
			return err
		}
		id := prefix + event.Usage.EventID
		if prefix == "grant:" {
			id = prefix + event.Usage.LeaseID
		}
		result, err := tx.ExecContext(ctx, "UPDATE usage_logs u SET platform=NULLIF(a.platform,''),group_id=a.group_id,subscription_id=NULLIF(a.subscription_id,0),billing_type=CASE WHEN a.subscription_id=0 THEN 0 ELSE 1 END,billing_mode='token',rate_multiplier=1,account_rate_multiplier=1 FROM regional_budget_allocations a WHERE a.allocation_id=$1 AND u.request_id=$2 AND u.api_key_id=a.api_key_id", id, event.Usage.EventID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ledger.ErrConflict
		}
		return nil
	}
}
