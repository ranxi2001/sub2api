package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Error status excludes the account from dispatch. Keep the independent switch
// as scheduling intent, just as recoverable OpenAI OAuth errors do. In particular,
// an in-flight 403 can never turn a manual pause back on.
// The result is false for stale identities or ineligible account state. A true
// result includes an atomic outbox write and, for an owned transaction, commit.
// Callers supplying a transaction must defer runtime notifications until commit.
func (r *accountRepository) SetUpstreamBalanceError(ctx context.Context, a *service.Account) (bool, error) {
	if a == nil {
		return false, service.ErrAccountNilInput
	}
	if a.Type != service.AccountTypeAPIKey {
		return false, nil
	}
	if dbent.TxFromContext(ctx) != nil {
		return r.setUpstreamBalanceErrorInTx(ctx, a)
	}
	tx, err := r.client.Tx(ctx)
	if errors.Is(err, dbent.ErrTxStarted) {
		return r.setUpstreamBalanceErrorInTx(ctx, a)
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	applied, err := r.setUpstreamBalanceErrorInTx(dbent.NewTxContext(ctx, tx), a)
	if err != nil || !applied {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	r.syncSchedulerAccountSnapshot(ctx, a.ID)
	return true, nil
}

func (r *accountRepository) setUpstreamBalanceErrorInTx(ctx context.Context, a *service.Account) (bool, error) {
	credentials, err := json.Marshal(a.Credentials)
	if err != nil {
		return false, err
	}
	client := clientFromContext(ctx, r.client)
	// Hold the captured proxy configuration stable through the account CAS and
	// outbox write, including edits that retain the same proxy ID.
	proxyMatches, err := lockAndMatchProbeProxyIdentity(ctx, client, a)
	if err != nil || !proxyMatches {
		return false, err
	}
	var proxyID any
	if a.ProxyID != nil {
		proxyID = *a.ProxyID
	}
	result, err := client.ExecContext(ctx, `
  WITH changed AS (
   UPDATE accounts SET status = 'error', error_message = $2, updated_at = clock_timestamp()
   WHERE id = $1 AND deleted_at IS NULL AND type = 'apikey' AND platform = $3
    AND credentials = $4::jsonb AND proxy_id IS NOT DISTINCT FROM $5 AND schedulable = TRUE
    AND (status = 'active' OR (status = 'error' AND error_message = $2))
   RETURNING id
  )
  INSERT INTO scheduler_outbox (event_type, account_id)
  SELECT $6, id FROM changed
 `, a.ID, service.UpstreamBalanceExhaustedError, a.Platform, string(credentials), proxyID, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// Called inside the snapshot writer's transaction, before its own updated_at
// change. The snapshot, recovery and outbox either all commit or all roll back.
// A newer failure, manual edit, disable or key change invalidates the observation.
func recoverUpstreamBalanceInTx(ctx context.Context, q sqlExecutor, a *service.Account, s *service.UpstreamBillingProbeSnapshot) error {
	if !service.IsUpstreamBalanceRecoveryPending(a) || !service.UpstreamBalanceAllowsRecovery(s, time.Now()) {
		return nil
	}
	_, err := q.ExecContext(ctx, `
  UPDATE accounts SET status = 'active', error_message = '', updated_at = clock_timestamp()
  WHERE id = $1 AND deleted_at IS NULL AND type = 'apikey' AND platform = $2
   AND status = 'error' AND error_message = $3 AND schedulable = TRUE
   AND updated_at = $4
   AND (auto_pause_on_expired = FALSE OR expires_at IS NULL OR expires_at > NOW())
 `, a.ID, a.Platform, service.UpstreamBalanceExhaustedError, a.UpdatedAt)
	return err
}
