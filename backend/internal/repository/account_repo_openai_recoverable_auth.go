package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *accountRepository) MarkOpenAIRecoverableAuthFailure(ctx context.Context, account *service.Account, failure service.OpenAIRecoverableAuthFailure, message string) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.MarkOpenAIRecoverableAuthFailure(ctx, account, failure, message)
	}
	credentials, err := json.Marshal(normalizeJSONMap(account.Credentials))
	if err != nil {
		return false, err
	}
	state, err := json.Marshal(failure)
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
		UPDATE accounts
		SET status = 'error', error_message = $2,
			extra = COALESCE(extra, '{}'::jsonb) || jsonb_build_object('recoverable_auth_failure', $3::jsonb),
			updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL AND platform = 'openai' AND type = 'oauth'
			AND parent_account_id IS NULL AND credentials = $4::jsonb
			AND proxy_id IS NOT DISTINCT FROM $5
			AND (status = 'active' OR (status = 'error' AND error_message = $2
				AND extra #>> '{recoverable_auth_failure,category}' = 'recoverable_auth_failure'))
		RETURNING id)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $6, id, NULL, NULL FROM updated`, account.ID, message, string(state), string(credentials), account.ProxyID, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	return true, nil
}

func (r *accountRepository) ClearOpenAIRecoverableAuthFailure(ctx context.Context, account *service.Account, failure service.OpenAIRecoverableAuthFailure) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.ClearOpenAIRecoverableAuthFailure(ctx, account, failure)
	}
	credentials, err := json.Marshal(normalizeJSONMap(account.Credentials))
	if err != nil {
		return false, err
	}
	state, err := json.Marshal(failure)
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
		UPDATE accounts
		SET status = 'active', error_message = NULL,
			extra = extra - 'recoverable_auth_failure', updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL AND platform = 'openai' AND type = 'oauth'
			AND parent_account_id IS NULL AND status = 'error' AND error_message = $2
			AND extra->'recoverable_auth_failure' = $3::jsonb
			AND credentials = $4::jsonb AND proxy_id IS NOT DISTINCT FROM $5
		RETURNING id)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $6, id, NULL, NULL FROM updated`, account.ID, account.ErrorMessage, string(state), string(credentials), account.ProxyID, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	return true, nil
}

// RevokeOpenAIRecoverableAuthFailure retires only the exact failed validation
// event/credential/proxy snapshot. A late C1 response cannot overwrite C2/E2.
func (r *accountRepository) RevokeOpenAIRecoverableAuthFailure(ctx context.Context, account *service.Account, failure service.OpenAIRecoverableAuthFailure, message string) (bool, error) {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.RevokeOpenAIRecoverableAuthFailure(ctx, account, failure, message)
	}
	credentials, err := json.Marshal(normalizeJSONMap(account.Credentials))
	if err != nil {
		return false, err
	}
	state, err := json.Marshal(failure)
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
		UPDATE accounts
		SET error_message = $6, extra = extra - 'recoverable_auth_failure', updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL AND platform = 'openai' AND type = 'oauth'
			AND parent_account_id IS NULL AND status = 'error' AND error_message = $2
			AND extra->'recoverable_auth_failure' = $3::jsonb
			AND credentials = $4::jsonb AND proxy_id IS NOT DISTINCT FROM $5
		RETURNING id)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $7, id, NULL, NULL FROM updated`, account.ID, account.ErrorMessage, string(state), string(credentials), account.ProxyID, message, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	return true, nil
}
