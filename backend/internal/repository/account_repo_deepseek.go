package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var deepseekToolsBaseKeys = [...]string{"base_url", "api_base_urls", "api_protocol", "account_mode"}

// These credential fields select the tools and Files base URLs. Compare the
// old and new row inside the write so bulk edits preserve unchanged markers.
func deepseekToolsBaseChangedSQL(newCredentials string) string {
	changed := make([]string, 0, len(deepseekToolsBaseKeys))
	for _, key := range deepseekToolsBaseKeys {
		field := " -> '" + key + "'"
		changed = append(changed, "credentials"+field+" IS DISTINCT FROM "+newCredentials+field)
	}
	return strings.Join(changed, " OR ")
}

// UpdateDeepseekToolsSupport discards a late probe if the account was edited
// during its HTTP request. The scheduler outbox and marker share one commit.
func (r *accountRepository) UpdateDeepseekToolsSupport(ctx context.Context, account *service.Account, supported *bool) error {
	updates := map[string]any{"deepseek_tools_supported": nil}
	if supported != nil {
		updates["deepseek_tools_supported"] = *supported
	}
	return r.updateExtra(ctx, account.ID, updates, account)
}

func (r *accountRepository) updateExtra(ctx context.Context, id int64, updates map[string]any, probed *service.Account) error {
	if scoped := r.accountTransactionScope(ctx); scoped != r {
		return scoped.updateExtra(ctx, id, updates, probed)
	}
	if hasCodexWindowUpdates(updates) {
		_, err := r.UpdateCodexUsageSnapshot(ctx, id, updates)
		return err
	}
	updates = stripCodexFingerprintSeedFromExtraUpdate(updates)
	if len(updates) == 0 {
		return nil
	}

	// 使用 JSONB 合并操作实现原子更新，避免读-改-写的并发丢失更新问题
	payload, err := json.Marshal(updates)
	if err != nil {
		return err
	}

	clearProbeSnapshot := upstreamBillingProbeExplicitlyDisabled(updates) || upstreamBillingProbeSnapshotClearRequested(updates)
	durableSchedulerChange := shouldEnqueueSchedulerOutboxForExtraUpdates(updates) || clearProbeSnapshot
	baseCtx := ctx
	contextTx := dbent.TxFromContext(ctx)
	client := clientFromContext(ctx, r.client)
	var tx *dbent.Tx
	if durableSchedulerChange && contextTx == nil {
		var txErr error
		tx, txErr = r.client.Tx(ctx)
		if txErr != nil && !errors.Is(txErr, dbent.ErrTxStarted) {
			return txErr
		}
		if tx != nil {
			defer func() { _ = tx.Rollback() }()
			ctx = dbent.NewTxContext(ctx, tx)
			client = tx.Client()
		}
	}
	extraExpression := "COALESCE(extra, '{}'::jsonb) || $1::jsonb"
	if clearProbeSnapshot {
		extraExpression = "(" + extraExpression + ") - 'upstream_billing_probe'"
	}
	if service.ShouldEnsureCodexFingerprintSeedForExtraUpdates(updates) {
		extraExpression = ensureCodexFingerprintSeedSQL(extraExpression)
	}
	where := " WHERE id = $2 AND deleted_at IS NULL"
	args := []any{string(payload), id}
	if probed != nil {
		credentials, err := json.Marshal(normalizeJSONMap(probed.Credentials))
		if err != nil {
			return err
		}
		args = append(args, string(credentials), probed.ProxyID)
		if _, video := updates[service.CodexVideoReadProbeKey]; video {
			previous, err := json.Marshal(probed.Extra[service.CodexVideoReadProbeKey])
			if err != nil {
				return err
			}
			args = append(args, string(previous))
			where += " AND platform = 'openai' AND extra->>'codex_video_read_bridge' = 'auto' AND COALESCE(extra->'codex_video_read_probe','null'::jsonb) = $5::jsonb"
		} else {
			where += " AND platform = 'deepseek'"
		}
		where += " AND type = 'apikey' AND credentials = $3::jsonb AND proxy_id IS NOT DISTINCT FROM $4"
		if value, deepseek := updates["deepseek_tools_supported"]; deepseek && value == nil {
			extraExpression = "(" + extraExpression + ") - 'deepseek_tools_supported'"
			where += " AND extra ? 'deepseek_tools_supported'"
		}
	}
	result, err := client.ExecContext(ctx, "UPDATE accounts SET extra = "+extraExpression+", updated_at = NOW()"+where, args...)

	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		if probed != nil {
			return nil
		}
		return service.ErrAccountNotFound
	}
	if durableSchedulerChange {
		if err := enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
			return err
		}
		if tx != nil {
			if err := tx.Commit(); err != nil {
				return err
			}
		}
		if contextTx == nil {
			r.syncSchedulerAccountSnapshot(baseCtx, id)
		}
	} else {
		// 观测型 extra 字段不需要触发 bucket 重建，但仍同步单账号快照，
		// 让 sticky session / GetAccount 命中缓存时也能读到最新数据，
		// 同时避免缓存局部 patch 覆盖掉并发写入的其它账号字段。
		if dbent.TxFromContext(ctx) == nil {
			r.syncSchedulerAccountSnapshot(ctx, id)
		}
	}
	return nil
}
