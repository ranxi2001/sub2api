package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Error status excludes the account from dispatch. Keep the independent switch
// as scheduling intent, just as recoverable OpenAI OAuth errors do. In particular,
// an in-flight 403 can never turn a manual pause back on.
func (r *accountRepository) SetUpstreamBalanceError(ctx context.Context, a *service.Account) error {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.SetUpstreamBalanceError(ctx, a)
	}
	credentials, err := json.Marshal(a.Credentials)
	if err != nil {
		return err
	}
	_, err = r.sql.ExecContext(ctx, `
  WITH changed AS (
   UPDATE accounts SET status = 'error', error_message = $2, updated_at = clock_timestamp()
   WHERE id = $1 AND deleted_at IS NULL AND type = 'apikey' AND platform = $3
    AND credentials = $4::jsonb AND schedulable = TRUE
    AND (status = 'active' OR (status = 'error' AND error_message = $2))
   RETURNING id
  )
  INSERT INTO scheduler_outbox (event_type, account_id)
  SELECT $5, id FROM changed
 `, a.ID, service.UpstreamBalanceExhaustedError, a.Platform, string(credentials), service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshot(ctx, a.ID)
	return nil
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
