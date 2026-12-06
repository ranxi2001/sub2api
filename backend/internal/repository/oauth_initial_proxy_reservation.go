package repository

import (
	"context"
	"fmt"

	dbproxy "github.com/Wei-Shaw/sub2api/ent/proxy"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *proxyRepository) ReserveInitialOAuthProxy(ctx context.Context, ids []int64) (*service.Proxy, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if _, err = client.ExecContext(ctx, `SET LOCAL lock_timeout = '10s'`); err != nil {
		return nil, err
	}
	if _, err = client.ExecContext(ctx, `SELECT pg_advisory_xact_lock(742319830125)`); err != nil {
		return nil, err
	}
	if _, err = client.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_reservations WHERE expires_at<=NOW()`); err != nil {
		return nil, err
	}
	rows, err := client.QueryContext(ctx, `SELECT id FROM proxies WHERE id=ANY($1) AND deleted_at IS NULL ORDER BY id FOR UPDATE`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	var locked []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		locked = append(locked, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if len(locked) == 0 {
		return nil, fmt.Errorf("OAuth initial proxy pool is unavailable; direct fallback is disabled")
	}
	proxies, err := client.Proxy.Query().Where(dbproxy.IDIn(locked...)).All(ctx)
	if err != nil {
		return nil, err
	}
	id, err := selectAndRecordInitialOAuthProxy(ctx, client, proxies)
	if err != nil {
		return nil, err
	}
	if _, err = client.ExecContext(ctx, `INSERT INTO oauth_initial_proxy_reservations(proxy_id,expires_at) VALUES($1,clock_timestamp()+INTERVAL '15 minutes')`, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	for _, p := range proxies {
		if p.ID == id {
			return proxyEntityToService(p), nil
		}
	}
	return nil, fmt.Errorf("OAuth initial proxy reservation target missing")
}
