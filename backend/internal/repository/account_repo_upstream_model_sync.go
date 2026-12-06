package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	dbaccountgroup "github.com/Wei-Shaw/sub2api/ent/accountgroup"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.UpstreamModelMappingSyncRepository = (*accountRepository)(nil)

// ClaimAutomaticUpstreamModelSync is one SQL compare-and-set, shared by all
// application instances. It records failed attempts too and does not change
// scheduling, quotas, credentials, or the account revision.
func (r *accountRepository) ClaimAutomaticUpstreamModelSync(ctx context.Context, accountID int64, now, next time.Time) (bool, error) {
	if r == nil || r.sql == nil {
		return false, errors.New("account repository SQL executor is not configured")
	}
	result, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET extra = jsonb_set(COALESCE(extra, '{}'::jsonb), '{upstream_model_sync}',
			jsonb_build_object('last_attempt_unix', $2::bigint, 'next_attempt_unix', $3::bigint), true)
		WHERE id = $1 AND deleted_at IS NULL AND status = 'active' AND schedulable = TRUE
			AND (NOT (COALESCE(extra, '{}'::jsonb) ? 'model_whitelist_auto_sync') OR extra->'model_whitelist_auto_sync'->'enabled' = 'true'::jsonb)
			AND CASE WHEN jsonb_typeof(extra->'upstream_model_sync'->'next_attempt_unix') = 'number'
				THEN (extra->'upstream_model_sync'->>'next_attempt_unix')::numeric
				ELSE 0 END <= $2::bigint
	`, accountID, now.Unix(), next.Unix())
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

// UpdateUpstreamModelMappingIfUnchanged updates only model_mapping and commits
// its scheduler invalidation atomically. Credential, proxy or availability
// changes after discovery cause a harmless skip.
func (r *accountRepository) UpdateUpstreamModelMappingIfUnchanged(ctx context.Context, expected *service.Account, mapping map[string]string) (bool, error) {
	if r == nil || r.sql == nil || expected == nil {
		return false, errors.New("account repository or expected account is not configured")
	}
	if len(mapping) == 0 {
		return false, errors.New("an empty upstream model mapping cannot be applied")
	}
	expectedJSON, err := json.Marshal(normalizeJSONMap(expected.Credentials))
	if err != nil {
		return false, err
	}
	mappingJSON, err := json.Marshal(mapping)
	if err != nil {
		return false, err
	}
	syncConfig, err := json.Marshal(expected.Extra[service.ModelWhitelistAutoSyncExtraKey])
	if err != nil {
		return false, err
	}
	var config any
	if _, present := expected.Extra[service.ModelWhitelistAutoSyncExtraKey]; present {
		config = string(syncConfig)
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
		UPDATE accounts AS a
		SET credentials = jsonb_set(COALESCE(a.credentials, '{}'::jsonb), '{model_mapping}', $2::jsonb, true),
			updated_at = clock_timestamp()
		WHERE a.id = $1 AND a.deleted_at IS NULL
			AND a.platform = $3 AND a.type = $4
			AND a.credentials = $5::jsonb
			AND a.proxy_id IS NOT DISTINCT FROM $6
			AND a.status = $7 AND a.schedulable = $8
			AND a.updated_at = $10
			AND a.extra->'model_whitelist_auto_sync' IS NOT DISTINCT FROM $11::jsonb
		RETURNING a.id
		)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $9, updated.id, NULL, NULL FROM updated
	`, expected.ID, string(mappingJSON), expected.Platform, expected.Type,
		string(expectedJSON), expected.ProxyID, expected.Status, expected.Schedulable, service.SchedulerOutboxEventAccountChanged, expected.UpdatedAt, config)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, expected.ID)
	return true, nil
}

// Metadata discovery must not publish a late response after a newer discovery
// or an administrator changes the provider, credentials or synchronization policy.
func (r *accountRepository) UpdateUpstreamModelMetadataIfUnchanged(ctx context.Context, expected *service.Account, snapshot service.UpstreamModelMetadataSnapshot) (bool, error) {
	credentials, err := json.Marshal(normalizeJSONMap(expected.Credentials))
	if err != nil {
		return false, err
	}
	metadata, err := json.Marshal(snapshot)
	if err != nil {
		return false, err
	}
	expectedExtra := make(map[string]any, len(expected.Extra))
	for key, value := range expected.Extra {
		if key != "grok_observed_models" && key != service.UpstreamModelSyncExtraKey {
			expectedExtra[key] = value
		}
	}
	extraJSON, err := json.Marshal(expectedExtra)
	if err != nil {
		return false, err
	}
	rows, err := r.sql.QueryContext(ctx, `WITH updated AS (UPDATE accounts SET extra = jsonb_set(COALESCE(extra, '{}'::jsonb), '{upstream_model_metadata}', $2::jsonb, true), updated_at = clock_timestamp()
 WHERE id = $1 AND deleted_at IS NULL AND credentials = $3::jsonb AND (COALESCE(extra, '{}'::jsonb) - 'grok_observed_models' - 'upstream_model_sync') = $4::jsonb AND platform = $5 AND type = $6
 AND proxy_id IS NOT DISTINCT FROM $7 AND status = $8 AND schedulable = $9
 RETURNING id, updated_at), invalidated AS (
 INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
 SELECT 'account_changed', id, NULL, NULL FROM updated
 ) SELECT updated_at FROM updated`, expected.ID, string(metadata), string(credentials), string(extraJSON), expected.Platform, expected.Type, expected.ProxyID, expected.Status, expected.Schedulable)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return false, rows.Err()
	}
	if err := rows.Scan(&expected.UpdatedAt); err != nil {
		return false, err
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, expected.ID)
	return true, nil
}

// ListSchedulableModelCatalogByGroupIDs bounds SQL parameters and hydrates
// shared accounts once per batch, rather than issuing a full query per group.
func (r *accountRepository) ListSchedulableModelCatalogByGroupIDs(ctx context.Context, ids []int64) (map[int64][]service.Account, error) {
	result := make(map[int64][]service.Account, len(ids))
	ids = uniquePositiveInt64s(ids)
	for _, id := range ids {
		result[id] = nil
	}
	for start := 0; start < len(ids); start += 200 {
		end := min(start+200, len(ids))
		batch := ids[start:end]
		rows, err := r.schedulableAccountsQuery(time.Now()).Where(dbaccount.HasAccountGroupsWith(dbaccountgroup.GroupIDIn(batch...))).All(ctx)
		if err != nil {
			return nil, err
		}
		accounts, err := r.accountsToService(ctx, rows)
		if err != nil {
			return nil, err
		}
		selected := make(map[int64]bool, len(batch))
		for _, id := range batch {
			selected[id] = true
		}
		for _, account := range accounts {
			if !account.IsSchedulable() {
				continue
			}
			for _, id := range account.GroupIDs {
				if selected[id] {
					result[id] = append(result[id], account)
				}
			}
		}
	}
	return result, nil
}
