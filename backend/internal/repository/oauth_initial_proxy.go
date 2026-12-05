package repository

import (
	"context"
	"fmt"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbproxy "github.com/Wei-Shaw/sub2api/ent/proxy"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Called only inside the account creation transaction, before any account,
// background plan or outbox insert. The advisory lock is shared with existing
// least-used allocation, so independent application instances observe commits.
func allocateInitialStaticProxy(ctx context.Context, client *dbent.Client, account *service.Account) error {
	if _, err := client.ExecContext(ctx, `SELECT pg_advisory_xact_lock(742319830125)`); err != nil {
		return err
	}
	// Lock selected rows in deterministic order before reading counts. Proxy edits
	// and deletion cannot invalidate the selected member before account commit.
	rows, err := client.QueryContext(ctx, `SELECT id FROM proxies WHERE id=ANY($1) AND deleted_at IS NULL ORDER BY id FOR UPDATE`, pq.Array(account.InitialProxyIDs))
	if err != nil {
		return err
	}
	var locked []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		locked = append(locked, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if len(locked) == 0 {
		return fmt.Errorf("OAuth initial static proxy pool is empty; direct fallback is disabled")
	}
	proxies, err := client.Proxy.Query().Where(dbproxy.IDIn(locked...)).All(ctx)
	if err != nil {
		return err
	}
	eligible := make([]int64, 0, len(proxies))
	for _, p := range proxies {
		if service.IsInitialStaticProxy(proxyEntityToService(p), time.Now()) {
			eligible = append(eligible, p.ID)
		}
	}
	if len(eligible) == 0 {
		return fmt.Errorf("OAuth initial static proxy pool has no valid active member; account was not created and direct fallback is disabled")
	}
	rows, err = client.QueryContext(ctx, `SELECT p.id FROM proxies p
 LEFT JOIN (SELECT proxy_id,COUNT(*) AS n FROM accounts WHERE deleted_at IS NULL AND proxy_id=ANY($1) GROUP BY proxy_id) c ON c.proxy_id=p.id
 WHERE p.id=ANY($1) ORDER BY COALESCE(c.n,0),random() LIMIT 1`, pq.Array(eligible))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var id int64
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return err
		}
		return fmt.Errorf("OAuth initial static proxy allocation failed; direct fallback is disabled")
	}
	if err = rows.Scan(&id); err != nil {
		return err
	}
	account.ProxyID = &id
	for _, p := range proxies {
		if p.ID == id {
			account.Proxy = proxyEntityToService(p)
			break
		}
	}
	account.Extra = copyJSONMap(account.Extra)
	if account.Extra == nil {
		account.Extra = map[string]any{}
	}
	account.Extra[service.OAuthInitialProxyRequiredExtraKey] = true
	account.GuardInitialProxy()
	return rows.Err()
}

// ValidateInitialStaticProxyPool validates configuration without network probes.
// Eligibility is checked again under row locks when an account is created.
func (r *accountRepository) ValidateInitialStaticProxyPool(ctx context.Context, ids []int64) error {
	proxies, err := r.client.Proxy.Query().Where(dbproxy.IDIn(ids...), dbproxy.DeletedAtIsNil()).All(ctx)
	if err != nil {
		return err
	}
	if len(proxies) != len(ids) {
		return fmt.Errorf("selected static proxy is missing")
	}
	for _, p := range proxies {
		if !service.IsInitialStaticProxy(proxyEntityToService(p), time.Now()) {
			return fmt.Errorf("selected proxy #%d must be an active unexpired static public IP with fallback disabled", p.ID)
		}
	}
	return nil
}
