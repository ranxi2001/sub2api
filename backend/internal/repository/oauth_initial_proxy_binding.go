package repository

import (
	"context"
	"time"

	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// BindInitialOAuthProxy persists an existing account's initial static binding.
// The same global allocation lock as imports prevents daily IP reuse across
// workers. Concurrent claims for one account reuse its committed binding.
func (r *accountRepository) BindInitialOAuthProxy(ctx context.Context, id int64, pool []int64) (*service.Account, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if _, err = client.ExecContext(ctx, `SELECT pg_advisory_xact_lock(742319830125)`); err != nil {
		return nil, err
	}
	rows, err := client.QueryContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	exists := rows.Next()
	readErr := rows.Err()
	_ = rows.Close()
	if readErr != nil {
		return nil, readErr
	}
	if !exists {
		return nil, service.ErrAccountNotFound
	}
	entity, err := client.Account.Query().Where(dbaccount.IDEQ(id), dbaccount.DeletedAtIsNil()).WithProxy().Only(ctx)
	if err != nil {
		return nil, err
	}
	account := accountEntityToService(entity)
	if entity.Edges.Proxy != nil {
		account.Proxy = proxyEntityToService(entity.Edges.Proxy)
	}
	if account.Platform != service.PlatformOpenAI || account.Type != service.AccountTypeOAuth {
		return nil, service.ErrOAuthInitialProxyUnavailable
	}
	// Use the entity ID: hydration substitutes a blocked ID for protected corrupt
	// rows. Such corruption cannot be silently repaired by an automatic login.
	if entity.ProxyID != nil {
		if account.Proxy == nil || !service.IsInitialStaticProxy(account.Proxy, time.Now()) {
			return nil, service.ErrOAuthInitialProxyUnavailable
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return account, nil
	}
	if account.RequireInitialProxy() {
		return nil, service.ErrOAuthInitialProxyUnavailable
	}
	account.InitialProxyIDs = pool
	if err = allocateInitialStaticProxy(ctx, client, account); err != nil {
		return nil, err
	}
	if _, err = client.Account.UpdateOneID(id).SetProxyID(*account.ProxyID).SetExtra(account.Extra).Save(ctx); err != nil {
		return nil, err
	}
	if err = enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
	return account, nil
}
